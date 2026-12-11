package swiftguest

import (
	"context"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	swiftv1alpha1 "github.com/kubeswift-io/kubeswift/api/swift/v1alpha1"
)

const (
	// LauncherRebootedMessage is the launcher container's termination message
	// when it ended because the guest rebooted (rebootPolicy: Terminate).
	// swiftletd writes the same string.
	LauncherRebootedMessage = "guest-rebooted"

	reasonRebooted = "Rebooted"
)

// launcherRebooted reports whether pod is a launcher that exited because its
// guest rebooted, not because it shut down or failed.
func launcherRebooted(pod *corev1.Pod) bool {
	if pod.Status.Phase != corev1.PodSucceeded {
		return false
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name != LauncherContainerName || cs.State.Terminated == nil {
			continue
		}
		return strings.TrimSpace(cs.State.Terminated.Message) == LauncherRebootedMessage
	}
	return false
}

// restartRebootedLauncher replaces a launcher that ended on a guest reboot, so
// the reboot completes in a new launcher built from the current spec (e.g. a
// changed boot.device). It is a reboot, not a restart: no backoff and no
// restartCount. handled is true when it deleted the launcher.
func (r *SwiftGuestReconciler) restartRebootedLauncher(
	ctx context.Context,
	guest *swiftv1alpha1.SwiftGuest,
	status *swiftv1alpha1.SwiftGuestStatus,
) (bool, error) {
	var pod corev1.Pod
	err := r.Get(ctx, client.ObjectKey{Namespace: guest.Namespace, Name: canonicalPodName(guest)}, &pod)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if pod.DeletionTimestamp != nil || !metav1.IsControlledBy(&pod, guest) ||
		launcherHandedOff(&pod) || !launcherRebooted(&pod) {
		return false, nil
	}

	if err := r.Delete(ctx, &pod); err != nil && !apierrors.IsNotFound(err) {
		return false, err
	}
	r.event(guest, corev1.EventTypeNormal, reasonRebooted,
		"guest rebooted; starting a new launcher with boot device %s", guest.EffectiveBootDevice())
	status.Phase = swiftv1alpha1.SwiftGuestPhaseScheduling
	return true, r.patchStatus(ctx, guest, status)
}
