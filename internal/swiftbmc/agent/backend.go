// Package agent is the per-guest SwiftBMC agent: the Redfish backend that
// reads one SwiftGuest and acts on it through internal/actions.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/stmcginnis/gofish/schemas"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/controller-runtime/pkg/client"

	bmcv1alpha1 "github.com/kubeswift-io/kubeswift/api/bmc/v1alpha1"
	swiftv1alpha1 "github.com/kubeswift-io/kubeswift/api/swift/v1alpha1"
	"github.com/kubeswift-io/kubeswift/internal/actions"
	"github.com/kubeswift-io/kubeswift/internal/runtimeintent"
	"github.com/kubeswift-io/kubeswift/internal/swiftbmc/redfish"
)

// defaultInterfaceName names a guest's NIC when it declares no interfaces.
const defaultInterfaceName = "eth0"

// Backend is the redfish.Backend of one SwiftGuest. It reads through the
// manager's cache and writes through the shared actions.
type Backend struct {
	Reader    client.Reader
	Dyn       dynamic.Interface
	Namespace string
	GuestName string
}

var _ redfish.Backend = (*Backend)(nil)

func (b *Backend) guest(ctx context.Context) (*swiftv1alpha1.SwiftGuest, error) {
	var g swiftv1alpha1.SwiftGuest
	if err := b.Reader.Get(ctx, client.ObjectKey{Namespace: b.Namespace, Name: b.GuestName}, &g); err != nil {
		return nil, fmt.Errorf("get SwiftGuest %s/%s: %w", b.Namespace, b.GuestName, err)
	}
	return &g, nil
}

func (b *Backend) launcherPods(ctx context.Context) ([]corev1.Pod, error) {
	var pods corev1.PodList
	if err := b.Reader.List(ctx, &pods, client.InNamespace(b.Namespace),
		client.MatchingLabels{actions.GuestLabel: b.GuestName}); err != nil {
		return nil, fmt.Errorf("list launcher pods: %w", err)
	}
	return pods.Items, nil
}

// System reports the guest as a Redfish system.
func (b *Backend) System(ctx context.Context) (*redfish.System, error) {
	g, err := b.guest(ctx)
	if err != nil {
		return nil, err
	}
	pods, err := b.launcherPods(ctx)
	if err != nil {
		return nil, err
	}
	return &redfish.System{
		ID:           g.Name,
		UUID:         string(g.UID),
		PowerState:   powerState(g, pods),
		BootOverride: bootOverride(g),
		Interfaces:   interfaces(g),
	}, nil
}

// Reset maps a Redfish reset to a SwiftGuest action.
func (b *Backend) Reset(ctx context.Context, resetType schemas.ResetType) error {
	switch resetType {
	case schemas.OnResetType, schemas.ForceOnResetType:
		return b.do(ctx, actions.Start)
	case schemas.GracefulShutdownResetType:
		return b.do(ctx, actions.Stop)
	case schemas.ForceOffResetType:
		return b.do(ctx, actions.ForceStop)
	case schemas.GracefulRestartResetType:
		return b.restartOrStart(ctx, actions.Restart)
	case schemas.ForceRestartResetType, schemas.PowerCycleResetType:
		return b.restartOrStart(ctx, actions.ForceRestart)
	case schemas.PushPowerButtonResetType:
		return b.pushPowerButton(ctx)
	}
	return fmt.Errorf("%w: %s", redfish.ErrUnsupportedReset, resetType)
}

// guestAction is the shape of the start/stop/restart actions.
type guestAction func(context.Context, dynamic.Interface, string, string) (*unstructured.Unstructured, error)

func (b *Backend) do(ctx context.Context, action guestAction) error {
	_, err := action(ctx, b.Dyn, b.Namespace, b.GuestName)
	return err
}

// restartOrStart restarts the guest, or starts it when it is powered off
// (runPolicy Stopped), as a reset of an off machine powers it on.
func (b *Backend) restartOrStart(ctx context.Context, restart guestAction) error {
	err := b.do(ctx, restart)
	if errors.Is(err, actions.ErrGuestStopped) {
		return b.do(ctx, actions.Start)
	}
	return err
}

func (b *Backend) pushPowerButton(ctx context.Context) error {
	sys, err := b.System(ctx)
	if err != nil {
		return err
	}
	if sys.PowerState == schemas.OnPowerState || sys.PowerState == schemas.PoweringOnPowerState {
		return b.do(ctx, actions.Stop)
	}
	return b.do(ctx, actions.Start)
}

// SetBootOverride maps a Redfish boot override to spec.boot.device. A Once
// override is recorded on the guest so the OnceReconciler can end it.
func (b *Backend) SetBootOverride(ctx context.Context, o redfish.BootOverride) error {
	network := o.Target == schemas.PxeBootSource && o.Enabled != schemas.DisabledBootSourceOverrideEnabled
	if network && o.Enabled == schemas.OnceBootSourceOverrideEnabled {
		g, err := b.guest(ctx)
		if err != nil {
			return err
		}
		if err := b.setOnceMarker(ctx, ptrTo(currentLauncherUID(g))); err != nil {
			return err
		}
		return b.setBootDevice(ctx, swiftv1alpha1.BootDeviceNetwork)
	}
	device := swiftv1alpha1.BootDeviceDisk
	if network {
		device = swiftv1alpha1.BootDeviceNetwork
	}
	if err := b.setBootDevice(ctx, device); err != nil {
		return err
	}
	return b.setOnceMarker(ctx, nil)
}

func (b *Backend) setBootDevice(ctx context.Context, device swiftv1alpha1.BootDevice) error {
	_, err := actions.SetBootDevice(ctx, b.Dyn, actions.SetBootDeviceParams{
		Namespace: b.Namespace, GuestName: b.GuestName, Device: device,
	})
	return err
}

// annotationPatch is a merge patch of one annotation; a nil value removes it.
type annotationPatch struct {
	Metadata annotationPatchMeta `json:"metadata"`
}

type annotationPatchMeta struct {
	Annotations map[string]*string `json:"annotations"`
}

// setOnceMarker sets AnnotationBootOnceAfterPod to value, or removes it when nil.
func (b *Backend) setOnceMarker(ctx context.Context, value *string) error {
	patch, err := json.Marshal(annotationPatch{Metadata: annotationPatchMeta{
		Annotations: map[string]*string{bmcv1alpha1.AnnotationBootOnceAfterPod: value},
	}})
	if err != nil {
		return err
	}
	_, err = b.Dyn.Resource(actions.SwiftGuestGVR).Namespace(b.Namespace).
		Patch(ctx, b.GuestName, types.MergePatchType, patch, metav1.PatchOptions{})
	return err
}

// currentLauncherUID is the UID of the guest's current launcher, or
// BootOnceNoPod without one.
func currentLauncherUID(g *swiftv1alpha1.SwiftGuest) string {
	if g.Status.PodRef == nil || g.Status.PodRef.UID == "" {
		return bmcv1alpha1.BootOnceNoPod
	}
	return string(g.Status.PodRef.UID)
}

func ptrTo(s string) *string { return &s }

// powerState derives the Redfish power state from the guest and its launchers.
func powerState(g *swiftv1alpha1.SwiftGuest, pods []corev1.Pod) schemas.PowerState {
	terminating := false
	for i := range pods {
		if pods[i].DeletionTimestamp != nil {
			terminating = true
		}
	}
	running := g.Status.Phase == swiftv1alpha1.SwiftGuestPhaseRunning
	if g.Spec.RunPolicy == swiftv1alpha1.RunPolicyStopped {
		if running || terminating {
			return schemas.PoweringOffPowerState
		}
		return schemas.OffPowerState
	}
	switch {
	case terminating:
		return schemas.PoweringOffPowerState
	case running:
		return schemas.OnPowerState
	case g.Status.Phase == swiftv1alpha1.SwiftGuestPhaseStopped || g.Status.Phase == swiftv1alpha1.SwiftGuestPhaseFailed:
		return schemas.OffPowerState
	}
	return schemas.PoweringOnPowerState
}

// bootOverride derives the Redfish boot override from spec.boot.device and the
// Once marker.
func bootOverride(g *swiftv1alpha1.SwiftGuest) redfish.BootOverride {
	if g.EffectiveBootDevice() != swiftv1alpha1.BootDeviceNetwork {
		return redfish.BootOverride{Target: schemas.NoneBootSource, Enabled: schemas.DisabledBootSourceOverrideEnabled}
	}
	enabled := schemas.ContinuousBootSourceOverrideEnabled
	if _, once := g.Annotations[bmcv1alpha1.AnnotationBootOnceAfterPod]; once {
		enabled = schemas.OnceBootSourceOverrideEnabled
	}
	return redfish.BootOverride{Target: schemas.PxeBootSource, Enabled: enabled}
}

// interfaces lists the guest's bridge NICs with their MACs, as the launcher
// sets them, and the addresses the guest reported.
func interfaces(g *swiftv1alpha1.SwiftGuest) []redfish.Interface {
	ips := map[string]string{}
	primaryIP := ""
	if n := g.Status.Network; n != nil {
		primaryIP = n.PrimaryIP
		for _, s := range n.Interfaces {
			ips[s.Name] = s.IP
		}
	}
	if len(g.Spec.Interfaces) == 0 {
		return []redfish.Interface{{ID: defaultInterfaceName, IPv4: primaryIP}}
	}
	var out []redfish.Interface
	for _, iface := range g.Spec.Interfaces {
		if iface.Type != "" && iface.Type != swiftv1alpha1.InterfaceTypeBridge {
			continue
		}
		mac := iface.MAC
		if mac == "" {
			mac = runtimeintent.GenerateMAC(runtimeintent.InterfaceMACSeed(g.Namespace, g.Name, iface.Name))
		}
		out = append(out, redfish.Interface{ID: iface.Name, MAC: mac, IPv4: ips[iface.Name]})
	}
	return out
}
