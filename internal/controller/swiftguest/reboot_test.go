package swiftguest

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/record"
	"sigs.k8s.io/controller-runtime/pkg/client"

	swiftv1alpha1 "github.com/kubeswift-io/kubeswift/api/swift/v1alpha1"
	"github.com/kubeswift-io/kubeswift/internal/scheme"
)

func rebootGuest() *swiftv1alpha1.SwiftGuest {
	return &swiftv1alpha1.SwiftGuest{
		ObjectMeta: metav1.ObjectMeta{Name: "pxe", Namespace: "ns", UID: "guest-uid"},
		Spec: swiftv1alpha1.SwiftGuestSpec{
			BlankRootDisk: &swiftv1alpha1.BlankRootDiskSource{},
			GuestClassRef: corev1.LocalObjectReference{Name: "gc"},
			Boot:          &swiftv1alpha1.GuestBootSpec{Device: swiftv1alpha1.BootDeviceNetwork, RebootPolicy: swiftv1alpha1.RebootPolicyTerminate},
		},
	}
}

func rebootLauncherPod(guest *swiftv1alpha1.SwiftGuest, phase corev1.PodPhase, message string) *corev1.Pod {
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: canonicalPodName(guest), Namespace: guest.Namespace},
		Status: corev1.PodStatus{
			Phase: phase,
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:  LauncherContainerName,
				State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Message: message}},
			}},
		},
	}
	pod.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(guest, swiftGuestGVK)}
	return pod
}

func TestLauncherRebooted(t *testing.T) {
	guest := rebootGuest()
	cases := []struct {
		name string
		pod  *corev1.Pod
		want bool
	}{
		{"reboot message", rebootLauncherPod(guest, corev1.PodSucceeded, LauncherRebootedMessage+"\n"), true},
		{"plain poweroff", rebootLauncherPod(guest, corev1.PodSucceeded, ""), false},
		{"failed launcher", rebootLauncherPod(guest, corev1.PodFailed, LauncherRebootedMessage), false},
		{"still running", rebootLauncherPod(guest, corev1.PodRunning, LauncherRebootedMessage), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := launcherRebooted(tc.pod); got != tc.want {
				t.Errorf("launcherRebooted = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRestartRebootedLauncher(t *testing.T) {
	cases := []struct {
		name        string
		pod         func(*swiftv1alpha1.SwiftGuest) *corev1.Pod
		wantHandled bool
	}{
		{"rebooted launcher is replaced", func(g *swiftv1alpha1.SwiftGuest) *corev1.Pod {
			return rebootLauncherPod(g, corev1.PodSucceeded, LauncherRebootedMessage)
		}, true},
		{"powered-off launcher is kept", func(g *swiftv1alpha1.SwiftGuest) *corev1.Pod {
			return rebootLauncherPod(g, corev1.PodSucceeded, "")
		}, false},
		{"foreign pod is kept", func(g *swiftv1alpha1.SwiftGuest) *corev1.Pod {
			p := rebootLauncherPod(g, corev1.PodSucceeded, LauncherRebootedMessage)
			p.OwnerReferences = nil
			return p
		}, false},
		{"no launcher", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			guest := rebootGuest()
			objs := []client.Object{guest}
			if tc.pod != nil {
				objs = append(objs, tc.pod(guest))
			}
			c := guestClientBuilder(objs...).Build()
			rec := record.NewFakeRecorder(10)
			r := &SwiftGuestReconciler{Client: c, Scheme: scheme.Scheme, Recorder: rec}
			status := guest.Status.DeepCopy()

			handled, err := r.restartRebootedLauncher(context.Background(), guest, status)
			if err != nil {
				t.Fatalf("restartRebootedLauncher: %v", err)
			}
			if handled != tc.wantHandled {
				t.Fatalf("handled = %v, want %v", handled, tc.wantHandled)
			}
			var pod corev1.Pod
			getErr := c.Get(context.Background(), client.ObjectKey{Namespace: "ns", Name: canonicalPodName(guest)}, &pod)
			if tc.wantHandled {
				if !apierrors.IsNotFound(getErr) {
					t.Errorf("launcher still present (err=%v); want it deleted", getErr)
				}
				if status.Phase != swiftv1alpha1.SwiftGuestPhaseScheduling {
					t.Errorf("phase = %q, want Scheduling", status.Phase)
				}
				if status.RestartCount != 0 {
					t.Errorf("restartCount = %d; a reboot is not a restart", status.RestartCount)
				}
				wantEvent(t, rec, "Normal Rebooted guest rebooted; starting a new launcher with boot device Network")
				return
			}
			if tc.pod != nil && getErr != nil {
				t.Errorf("launcher deleted (err=%v); want it kept", getErr)
			}
			noEvent(t, rec)
		})
	}
}

func TestPodAnnotationsAndStatusCarryBootDevice(t *testing.T) {
	guest := rebootGuest()
	ann := podAnnotations(guest)
	if ann[PodAnnotationBootDevice] != string(swiftv1alpha1.BootDeviceNetwork) {
		t.Fatalf("annotations = %v, want %s=Network", ann, PodAnnotationBootDevice)
	}

	pod := rebootLauncherPod(guest, corev1.PodRunning, "")
	pod.Annotations = ann
	status := &swiftv1alpha1.SwiftGuestStatus{}
	MapPodToStatus(guest, pod, status)
	if status.Boot == nil || status.Boot.Device != swiftv1alpha1.BootDeviceNetwork {
		t.Errorf("status.boot = %+v, want device Network", status.Boot)
	}

	guest.Spec.Boot = nil
	if ann := podAnnotations(guest); ann != nil {
		t.Errorf("annotations = %v, want none without spec.boot", ann)
	}
}
