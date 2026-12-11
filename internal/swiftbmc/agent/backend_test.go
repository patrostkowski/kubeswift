package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stmcginnis/gofish/schemas"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	bmcv1alpha1 "github.com/kubeswift-io/kubeswift/api/bmc/v1alpha1"
	swiftv1alpha1 "github.com/kubeswift-io/kubeswift/api/swift/v1alpha1"
	"github.com/kubeswift-io/kubeswift/internal/actions"
	"github.com/kubeswift-io/kubeswift/internal/runtimeintent"
	"github.com/kubeswift-io/kubeswift/internal/scheme"
	"github.com/kubeswift-io/kubeswift/internal/swiftbmc/redfish"
)

const (
	testNS        = "fake-baremetal"
	testGuestName = "fake-0"
	testPodUID    = types.UID("pod-1")
)

func testGuest(phase swiftv1alpha1.SwiftGuestPhase, policy swiftv1alpha1.RunPolicy) *swiftv1alpha1.SwiftGuest {
	return &swiftv1alpha1.SwiftGuest{
		TypeMeta:   metav1.TypeMeta{APIVersion: "swift.kubeswift.io/v1alpha1", Kind: "SwiftGuest"},
		ObjectMeta: metav1.ObjectMeta{Name: testGuestName, Namespace: testNS, UID: "guest-uid"},
		Spec: swiftv1alpha1.SwiftGuestSpec{
			BlankRootDisk: &swiftv1alpha1.BlankRootDiskSource{},
			GuestClassRef: corev1.LocalObjectReference{Name: "gc"},
			RunPolicy:     policy,
			Interfaces: []swiftv1alpha1.GuestInterface{
				{Name: "provisioning", NetworkRef: &swiftv1alpha1.NetworkReference{Name: "provisioning"}, MAC: "52:54:00:00:10:01"},
				{Name: "data", NetworkRef: &swiftv1alpha1.NetworkReference{Name: "data"}},
			},
		},
		Status: swiftv1alpha1.SwiftGuestStatus{
			Phase:  phase,
			PodRef: &corev1.ObjectReference{Name: testGuestName, UID: testPodUID},
		},
	}
}

func testPod(phase corev1.PodPhase) *corev1.Pod {
	return &corev1.Pod{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"},
		ObjectMeta: metav1.ObjectMeta{Name: testGuestName, Namespace: testNS, UID: testPodUID,
			Labels: map[string]string{actions.GuestLabel: testGuestName}},
		Status: corev1.PodStatus{Phase: phase},
	}
}

func toUnstructured(t *testing.T, obj runtime.Object) *unstructured.Unstructured {
	t.Helper()
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		t.Fatalf("to unstructured: %v", err)
	}
	return &unstructured.Unstructured{Object: m}
}

// newBackend serves reads from a cache-like fake client and writes to a fake
// dynamic client holding the same objects.
func newBackend(t *testing.T, guest *swiftv1alpha1.SwiftGuest, pods ...*corev1.Pod) (*Backend, *dynamicfake.FakeDynamicClient) {
	t.Helper()
	builder := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(guest)
	objs := []runtime.Object{toUnstructured(t, guest)}
	for _, p := range pods {
		builder = builder.WithObjects(p)
		objs = append(objs, toUnstructured(t, p))
	}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			actions.SwiftGuestGVR: "SwiftGuestList",
			actions.PodGVR:        "PodList",
		}, objs...)
	return &Backend{Reader: builder.Build(), Dyn: dyn, Namespace: testNS, GuestName: testGuestName}, dyn
}

func dynGuest(t *testing.T, dyn *dynamicfake.FakeDynamicClient) *unstructured.Unstructured {
	t.Helper()
	u, err := dyn.Resource(actions.SwiftGuestGVR).Namespace(testNS).Get(context.Background(), testGuestName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get guest: %v", err)
	}
	return u
}

func TestPowerState(t *testing.T) {
	terminating := testPod(corev1.PodRunning)
	terminating.DeletionTimestamp = &metav1.Time{}
	cases := []struct {
		name   string
		phase  swiftv1alpha1.SwiftGuestPhase
		policy swiftv1alpha1.RunPolicy
		pods   []corev1.Pod
		want   schemas.PowerState
	}{
		{"running", swiftv1alpha1.SwiftGuestPhaseRunning, swiftv1alpha1.RunPolicyRunning, nil, schemas.OnPowerState},
		{"booting", swiftv1alpha1.SwiftGuestPhaseScheduling, swiftv1alpha1.RunPolicyRunning, nil, schemas.PoweringOnPowerState},
		{"shut down from inside", swiftv1alpha1.SwiftGuestPhaseStopped, swiftv1alpha1.RunPolicyRunning, nil, schemas.OffPowerState},
		{"failed", swiftv1alpha1.SwiftGuestPhaseFailed, swiftv1alpha1.RunPolicyRunning, nil, schemas.OffPowerState},
		{"stopped", swiftv1alpha1.SwiftGuestPhaseStopped, swiftv1alpha1.RunPolicyStopped, nil, schemas.OffPowerState},
		{"stopping", swiftv1alpha1.SwiftGuestPhaseRunning, swiftv1alpha1.RunPolicyStopped, nil, schemas.PoweringOffPowerState},
		{"restarting", swiftv1alpha1.SwiftGuestPhaseRunning, swiftv1alpha1.RunPolicyRunning, []corev1.Pod{*terminating}, schemas.PoweringOffPowerState},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := powerState(testGuest(tc.phase, tc.policy), tc.pods); got != tc.want {
				t.Errorf("powerState = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestSystemReportsGuest(t *testing.T) {
	g := testGuest(swiftv1alpha1.SwiftGuestPhaseRunning, swiftv1alpha1.RunPolicyRunning)
	g.Status.Network = &swiftv1alpha1.GuestNetworkStatus{Interfaces: []swiftv1alpha1.GuestNetworkInterface{{Name: "data", IP: "10.0.0.7"}}}
	b, _ := newBackend(t, g, testPod(corev1.PodRunning))

	sys, err := b.System(context.Background())
	if err != nil {
		t.Fatalf("System: %v", err)
	}
	if sys.ID != testGuestName || sys.UUID != "guest-uid" || sys.PowerState != schemas.OnPowerState {
		t.Errorf("system = %+v", sys)
	}
	generated := runtimeintent.GenerateMAC(runtimeintent.InterfaceMACSeed(testNS, testGuestName, "data"))
	want := []redfish.Interface{
		{ID: "provisioning", MAC: "52:54:00:00:10:01"},
		{ID: "data", MAC: generated, IPv4: "10.0.0.7"},
	}
	if len(sys.Interfaces) != 2 || sys.Interfaces[0] != want[0] || sys.Interfaces[1] != want[1] {
		t.Errorf("interfaces = %+v, want %+v", sys.Interfaces, want)
	}
	if sys.BootOverride.Target != schemas.NoneBootSource || sys.BootOverride.Enabled != schemas.DisabledBootSourceOverrideEnabled {
		t.Errorf("boot override = %+v, want None/Disabled", sys.BootOverride)
	}
}

func TestResetMapsToActions(t *testing.T) {
	cases := []struct {
		name       string
		policy     swiftv1alpha1.RunPolicy
		reset      schemas.ResetType
		wantPolicy string
		wantPods   int
	}{
		{"on", swiftv1alpha1.RunPolicyStopped, schemas.OnResetType, actions.RunPolicyRunning, 1},
		{"graceful shutdown", swiftv1alpha1.RunPolicyRunning, schemas.GracefulShutdownResetType, actions.RunPolicyStopped, 0},
		{"force off", swiftv1alpha1.RunPolicyRunning, schemas.ForceOffResetType, actions.RunPolicyStopped, 0},
		{"force restart", swiftv1alpha1.RunPolicyRunning, schemas.ForceRestartResetType, actions.RunPolicyRunning, 0},
		{"force restart when off powers on", swiftv1alpha1.RunPolicyStopped, schemas.ForceRestartResetType, actions.RunPolicyRunning, 1},
		{"graceful restart", swiftv1alpha1.RunPolicyRunning, schemas.GracefulRestartResetType, actions.RunPolicyRunning, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, dyn := newBackend(t, testGuest(swiftv1alpha1.SwiftGuestPhaseRunning, tc.policy), testPod(corev1.PodRunning))
			if err := b.Reset(context.Background(), tc.reset); err != nil {
				t.Fatalf("Reset: %v", err)
			}
			if got, _, _ := unstructured.NestedString(dynGuest(t, dyn).Object, "spec", "runPolicy"); got != tc.wantPolicy {
				t.Errorf("runPolicy = %q, want %q", got, tc.wantPolicy)
			}
			pods, err := dyn.Resource(actions.PodGVR).Namespace(testNS).List(context.Background(), metav1.ListOptions{})
			if err != nil {
				t.Fatalf("list pods: %v", err)
			}
			if len(pods.Items) != tc.wantPods {
				t.Errorf("pods = %d, want %d", len(pods.Items), tc.wantPods)
			}
		})
	}

	b, _ := newBackend(t, testGuest(swiftv1alpha1.SwiftGuestPhaseRunning, swiftv1alpha1.RunPolicyRunning))
	if err := b.Reset(context.Background(), schemas.NmiResetType); err == nil {
		t.Error("Nmi must be unsupported")
	}
}

func TestSetBootOverride(t *testing.T) {
	cases := []struct {
		name       string
		override   redfish.BootOverride
		wantDevice string
		wantMarker string
	}{
		{"pxe once", redfish.BootOverride{Target: schemas.PxeBootSource, Enabled: schemas.OnceBootSourceOverrideEnabled},
			string(swiftv1alpha1.BootDeviceNetwork), string(testPodUID)},
		{"pxe continuous", redfish.BootOverride{Target: schemas.PxeBootSource, Enabled: schemas.ContinuousBootSourceOverrideEnabled},
			string(swiftv1alpha1.BootDeviceNetwork), ""},
		{"hdd", redfish.BootOverride{Target: schemas.HddBootSource, Enabled: schemas.OnceBootSourceOverrideEnabled},
			string(swiftv1alpha1.BootDeviceDisk), ""},
		{"clear", redfish.BootOverride{Target: schemas.NoneBootSource, Enabled: schemas.DisabledBootSourceOverrideEnabled},
			string(swiftv1alpha1.BootDeviceDisk), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := testGuest(swiftv1alpha1.SwiftGuestPhaseRunning, swiftv1alpha1.RunPolicyRunning)
			g.Annotations = map[string]string{bmcv1alpha1.AnnotationBootOnceAfterPod: "stale"}
			b, dyn := newBackend(t, g)
			if err := b.SetBootOverride(context.Background(), tc.override); err != nil {
				t.Fatalf("SetBootOverride: %v", err)
			}
			u := dynGuest(t, dyn)
			if got, _, _ := unstructured.NestedString(u.Object, "spec", "boot", "device"); got != tc.wantDevice {
				t.Errorf("boot.device = %q, want %q", got, tc.wantDevice)
			}
			if got := u.GetAnnotations()[bmcv1alpha1.AnnotationBootOnceAfterPod]; got != tc.wantMarker {
				t.Errorf("once marker = %q, want %q", got, tc.wantMarker)
			}
		})
	}
}

func TestBootOverrideFromGuest(t *testing.T) {
	g := testGuest(swiftv1alpha1.SwiftGuestPhaseRunning, swiftv1alpha1.RunPolicyRunning)
	g.Spec.Boot = &swiftv1alpha1.GuestBootSpec{Device: swiftv1alpha1.BootDeviceNetwork}
	if got := bootOverride(g); got.Target != schemas.PxeBootSource || got.Enabled != schemas.ContinuousBootSourceOverrideEnabled {
		t.Errorf("network = %+v, want Pxe/Continuous", got)
	}
	g.Annotations = map[string]string{bmcv1alpha1.AnnotationBootOnceAfterPod: bmcv1alpha1.BootOnceNoPod}
	if got := bootOverride(g); got.Enabled != schemas.OnceBootSourceOverrideEnabled {
		t.Errorf("network once = %+v, want Once", got)
	}
}

func TestOnceConsumed(t *testing.T) {
	network := &swiftv1alpha1.GuestBootStatus{Device: swiftv1alpha1.BootDeviceNetwork}
	cases := []struct {
		name   string
		marker *string
		boot   *swiftv1alpha1.GuestBootStatus
		phase  swiftv1alpha1.SwiftGuestPhase
		want   bool
	}{
		{"a newer launcher booted the network", ptrTo("old-pod"), network, swiftv1alpha1.SwiftGuestPhaseRunning, true},
		{"the launcher running when it was set", ptrTo(string(testPodUID)), network, swiftv1alpha1.SwiftGuestPhaseRunning, false},
		{"still starting", ptrTo("old-pod"), network, swiftv1alpha1.SwiftGuestPhaseScheduling, false},
		{"booted the disk", ptrTo("old-pod"), &swiftv1alpha1.GuestBootStatus{Device: swiftv1alpha1.BootDeviceDisk}, swiftv1alpha1.SwiftGuestPhaseRunning, false},
		{"no marker", nil, network, swiftv1alpha1.SwiftGuestPhaseRunning, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := testGuest(tc.phase, swiftv1alpha1.RunPolicyRunning)
			g.Status.Boot = tc.boot
			if tc.marker != nil {
				g.Annotations = map[string]string{bmcv1alpha1.AnnotationBootOnceAfterPod: *tc.marker}
			}
			if got := onceConsumed(g); got != tc.want {
				t.Errorf("onceConsumed = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestOnceReconcilerRestoresDisk(t *testing.T) {
	g := testGuest(swiftv1alpha1.SwiftGuestPhaseRunning, swiftv1alpha1.RunPolicyRunning)
	g.Spec.Boot = &swiftv1alpha1.GuestBootSpec{Device: swiftv1alpha1.BootDeviceNetwork, RebootPolicy: swiftv1alpha1.RebootPolicyTerminate}
	g.Status.Boot = &swiftv1alpha1.GuestBootStatus{Device: swiftv1alpha1.BootDeviceNetwork}
	g.Annotations = map[string]string{bmcv1alpha1.AnnotationBootOnceAfterPod: bmcv1alpha1.BootOnceNoPod}
	b, dyn := newBackend(t, g)

	if _, err := (&OnceReconciler{Backend: b}).Reconcile(context.Background(), reconcileRequest()); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	u := dynGuest(t, dyn)
	if got, _, _ := unstructured.NestedString(u.Object, "spec", "boot", "device"); got != string(swiftv1alpha1.BootDeviceDisk) {
		t.Errorf("boot.device = %q, want Disk", got)
	}
	if got, _, _ := unstructured.NestedString(u.Object, "spec", "boot", "rebootPolicy"); got != string(swiftv1alpha1.RebootPolicyTerminate) {
		t.Errorf("rebootPolicy = %q, want Terminate kept", got)
	}
	if _, ok := u.GetAnnotations()[bmcv1alpha1.AnnotationBootOnceAfterPod]; ok {
		t.Error("once marker must be removed")
	}
}

func TestFileAuthenticator(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, authKeyUsername), []byte("admin\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, authKeyPassword), []byte("s3cret"), 0o600); err != nil {
		t.Fatal(err)
	}
	auth := FileAuthenticator(dir)
	if !auth("admin", "s3cret") {
		t.Error("the right credentials must pass")
	}
	for _, c := range [][2]string{{"admin", "wrong"}, {"root", "s3cret"}, {"", ""}} {
		if auth(c[0], c[1]) {
			t.Errorf("%q/%q must fail", c[0], c[1])
		}
	}
	if FileAuthenticator(t.TempDir())("", "") {
		t.Error("a missing Secret must refuse everyone")
	}
}

func reconcileRequest() ctrl.Request {
	return ctrl.Request{NamespacedName: types.NamespacedName{Namespace: testNS, Name: testGuestName}}
}
