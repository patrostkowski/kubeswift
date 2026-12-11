package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/utils/ptr"

	swiftv1alpha1 "github.com/kubeswift-io/kubeswift/api/swift/v1alpha1"
)

// ErrGuestStopped is returned by Restart and ForceRestart for a guest whose
// runPolicy is Stopped: there is no launcher to replace. Start it instead.
var ErrGuestStopped = errors.New("guest has runPolicy=Stopped")

// forceDelete deletes a pod with no grace period: SIGKILL, no ACPI power-off.
var forceDelete = metav1.DeleteOptions{GracePeriodSeconds: ptr.To[int64](0)}

// ForceStop is Stop without the graceful shutdown: the launcher pods are
// deleted with no grace period, so the VM is killed at once, like pulling the
// power cord.
func ForceStop(ctx context.Context, dyn dynamic.Interface, namespace, name string) (*unstructured.Unstructured, error) {
	u, err := SetRunPolicy(ctx, dyn, namespace, name, RunPolicyStopped)
	if err != nil {
		return nil, err
	}
	if err := deleteLauncherPods(ctx, dyn, namespace, name, forceDelete); err != nil {
		return nil, fmt.Errorf("runPolicy patched to Stopped but killing the VM (pod delete) failed: %w", err)
	}
	return u, nil
}

// Restart replaces the guest's launcher: its pods are deleted (the VM gets an
// ACPI power-off within the grace period) and the controller creates a new
// one from the current spec. A launcher that has already exited is replaced
// too, so Restart also powers on a guest that shut down from inside.
func Restart(ctx context.Context, dyn dynamic.Interface, namespace, name string) (*unstructured.Unstructured, error) {
	return restart(ctx, dyn, namespace, name, metav1.DeleteOptions{})
}

// ForceRestart is Restart with the launcher killed at once, like a reset
// button: no ACPI power-off.
func ForceRestart(ctx context.Context, dyn dynamic.Interface, namespace, name string) (*unstructured.Unstructured, error) {
	return restart(ctx, dyn, namespace, name, forceDelete)
}

func restart(ctx context.Context, dyn dynamic.Interface, namespace, name string, opts metav1.DeleteOptions) (*unstructured.Unstructured, error) {
	u, err := dyn.Resource(SwiftGuestGVR).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	if policy, _, _ := unstructured.NestedString(u.Object, "spec", "runPolicy"); policy == RunPolicyStopped {
		return nil, fmt.Errorf("restart %s/%s: %w", namespace, name, ErrGuestStopped)
	}
	if err := deleteLauncherPods(ctx, dyn, namespace, name, opts); err != nil {
		return nil, fmt.Errorf("restart %s/%s: %w", namespace, name, err)
	}
	return u, nil
}

// SetBootDeviceParams names a guest and the spec.boot.device to set on it.
type SetBootDeviceParams struct {
	Namespace string
	GuestName string
	Device    swiftv1alpha1.BootDevice
}

// bootDevicePatch is the merge patch that sets spec.boot.device.
type bootDevicePatch struct {
	Spec bootDevicePatchSpec `json:"spec"`
}

type bootDevicePatchSpec struct {
	Boot swiftv1alpha1.GuestBootSpec `json:"boot"`
}

// SetBootDevice merge-patches spec.boot.device, leaving rebootPolicy as it is.
// The guest's next launcher boots with it; a running one is not changed.
func SetBootDevice(ctx context.Context, dyn dynamic.Interface, p SetBootDeviceParams) (*unstructured.Unstructured, error) {
	switch p.Device {
	case swiftv1alpha1.BootDeviceDisk, swiftv1alpha1.BootDeviceNetwork:
	default:
		return nil, fmt.Errorf("boot device must be %s or %s, got %q",
			swiftv1alpha1.BootDeviceDisk, swiftv1alpha1.BootDeviceNetwork, p.Device)
	}
	patch, err := json.Marshal(bootDevicePatch{Spec: bootDevicePatchSpec{Boot: swiftv1alpha1.GuestBootSpec{Device: p.Device}}})
	if err != nil {
		return nil, err
	}
	return dyn.Resource(SwiftGuestGVR).Namespace(p.Namespace).
		Patch(ctx, p.GuestName, types.MergePatchType, patch, metav1.PatchOptions{})
}

// deleteLauncherPods deletes the guest's launcher pods with opts, skipping a
// source pod that handed its VM to a live migration. A pod already gone is
// success.
func deleteLauncherPods(ctx context.Context, dyn dynamic.Interface, namespace, guestName string, opts metav1.DeleteOptions) error {
	pods, err := dyn.Resource(PodGVR).Namespace(namespace).
		List(ctx, metav1.ListOptions{LabelSelector: GuestLabel + "=" + guestName})
	if err != nil {
		return err
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		if handedOff(pod) {
			continue
		}
		if err := dyn.Resource(PodGVR).Namespace(namespace).
			Delete(ctx, pod.GetName(), opts); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

// handedOff reports whether pod is a source launcher whose VM now runs in a
// live migration's destination pod.
func handedOff(pod *unstructured.Unstructured) bool {
	phase, _, _ := unstructured.NestedString(pod.Object, "status", "phase")
	exited := phase == string(corev1.PodSucceeded) || phase == string(corev1.PodFailed)
	return exited && pod.GetAnnotations()[podAnnotationMigrationStatus] == "complete"
}
