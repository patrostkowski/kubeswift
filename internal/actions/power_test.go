package actions

import (
	"context"
	"errors"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	clienttesting "k8s.io/client-go/testing"

	swiftv1alpha1 "github.com/kubeswift-io/kubeswift/api/swift/v1alpha1"
)

// podDeleteGraces returns the grace period of every pod delete, nil for the
// pod's own default.
func podDeleteGraces(dyn dynamic.Interface) []*int64 {
	var out []*int64
	for _, a := range dyn.(*dynamicfake.FakeDynamicClient).Actions() {
		d, ok := a.(clienttesting.DeleteActionImpl)
		if !ok || d.GetResource() != PodGVR {
			continue
		}
		out = append(out, d.DeleteOptions.GracePeriodSeconds)
	}
	return out
}

func TestForceStop_KillsLauncherAtOnce(t *testing.T) {
	dyn := fakeDyn(uGuest("default", "vm-a", "Running"), withPhase(uPod("default", "vm-a", "vm-a"), "Running"))

	if _, err := ForceStop(context.Background(), dyn, "default", "vm-a"); err != nil {
		t.Fatalf("ForceStop: %v", err)
	}
	if got := runPolicyOf(t, dyn, "default", "vm-a"); got != RunPolicyStopped {
		t.Errorf("runPolicy=%q, want Stopped", got)
	}
	if got := podCount(t, dyn, "default"); got != 0 {
		t.Errorf("ForceStop left %d launcher pods, want 0", got)
	}
	graces := podDeleteGraces(dyn)
	if len(graces) != 1 || graces[0] == nil || *graces[0] != 0 {
		t.Errorf("pod delete grace = %v, want one delete with 0", graces)
	}
}

func TestRestart(t *testing.T) {
	cases := []struct {
		name      string
		restart   func(context.Context, dynamic.Interface, string, string) (*unstructured.Unstructured, error)
		wantGrace *int64
	}{
		{name: "graceful", restart: Restart},
		{name: "force", restart: ForceRestart, wantGrace: forceDelete.GracePeriodSeconds},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := withPhase(uPod("default", "vm-a", "vm-a"), "Succeeded")
			src.SetAnnotations(map[string]string{podAnnotationMigrationStatus: "complete"})
			dst := withPhase(uPod("default", "vm-a-mig-abcd", "vm-a"), "Running")
			dyn := fakeDyn(uGuest("default", "vm-a", "Running"), src, dst)

			if _, err := tc.restart(context.Background(), dyn, "default", "vm-a"); err != nil {
				t.Fatalf("restart: %v", err)
			}
			if got := runPolicyOf(t, dyn, "default", "vm-a"); got != RunPolicyRunning {
				t.Errorf("runPolicy=%q, want Running unchanged", got)
			}
			pods, err := dyn.Resource(PodGVR).Namespace("default").List(context.Background(), metav1.ListOptions{})
			if err != nil {
				t.Fatalf("list pods: %v", err)
			}
			if len(pods.Items) != 1 || pods.Items[0].GetName() != "vm-a" {
				t.Errorf("pods left = %v, want only the handed-off source vm-a", pods.Items)
			}
			graces := podDeleteGraces(dyn)
			if len(graces) != 1 {
				t.Fatalf("pod deletes = %d, want 1", len(graces))
			}
			if (graces[0] == nil) != (tc.wantGrace == nil) || (graces[0] != nil && *graces[0] != *tc.wantGrace) {
				t.Errorf("grace = %v, want %v", graces[0], tc.wantGrace)
			}
		})
	}
}

// An exited launcher is replaced too: restarting a guest that shut down from
// inside powers it on.
func TestRestart_ReplacesAnExitedLauncher(t *testing.T) {
	dyn := fakeDyn(uGuest("default", "vm-a", "Running"), withPhase(uPod("default", "vm-a", "vm-a"), "Succeeded"))
	if _, err := Restart(context.Background(), dyn, "default", "vm-a"); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	if got := podCount(t, dyn, "default"); got != 0 {
		t.Errorf("Restart left %d pods, want 0", got)
	}
}

func TestRestart_StoppedGuestIsRefused(t *testing.T) {
	dyn := fakeDyn(uGuest("default", "vm-a", "Stopped"), withPhase(uPod("default", "vm-a", "vm-a"), "Succeeded"))
	_, err := Restart(context.Background(), dyn, "default", "vm-a")
	if !errors.Is(err, ErrGuestStopped) {
		t.Fatalf("err = %v, want ErrGuestStopped", err)
	}
	if got := podCount(t, dyn, "default"); got != 1 {
		t.Errorf("a refused restart deleted pods: %d left, want 1", got)
	}
}

func TestSetBootDevice(t *testing.T) {
	guest := uGuest("default", "vm-a", "Running")
	_ = unstructured.SetNestedField(guest.Object, string(swiftv1alpha1.RebootPolicyTerminate), "spec", "boot", "rebootPolicy")
	dyn := fakeDyn(guest)

	u, err := SetBootDevice(context.Background(), dyn, SetBootDeviceParams{
		Namespace: "default", GuestName: "vm-a", Device: swiftv1alpha1.BootDeviceNetwork,
	})
	if err != nil {
		t.Fatalf("SetBootDevice: %v", err)
	}
	if got, _, _ := unstructured.NestedString(u.Object, "spec", "boot", "device"); got != string(swiftv1alpha1.BootDeviceNetwork) {
		t.Errorf("boot.device = %q, want Network", got)
	}
	if got, _, _ := unstructured.NestedString(u.Object, "spec", "boot", "rebootPolicy"); got != string(swiftv1alpha1.RebootPolicyTerminate) {
		t.Errorf("boot.rebootPolicy = %q, want Terminate kept", got)
	}

	if _, err := SetBootDevice(context.Background(), dyn, SetBootDeviceParams{
		Namespace: "default", GuestName: "vm-a", Device: "Cd",
	}); err == nil {
		t.Error("an unknown boot device must be refused")
	}
}
