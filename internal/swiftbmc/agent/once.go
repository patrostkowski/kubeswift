package agent

import (
	"context"

	"k8s.io/apimachinery/pkg/api/errors"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	bmcv1alpha1 "github.com/kubeswift-io/kubeswift/api/bmc/v1alpha1"
	swiftv1alpha1 "github.com/kubeswift-io/kubeswift/api/swift/v1alpha1"
)

// OnceReconciler ends a one-shot network boot: once a launcher started after
// the override has booted from the network and runs, spec.boot.device goes
// back to Disk, so the guest's next launcher (its next reboot under
// rebootPolicy Terminate) boots the disk. Like BootNext on hardware.
type OnceReconciler struct {
	Backend *Backend
}

// Reconcile checks the guest's Once marker against its current launcher.
func (r *OnceReconciler) Reconcile(ctx context.Context, _ ctrl.Request) (ctrl.Result, error) {
	g, err := r.Backend.guest(ctx)
	if errors.IsNotFound(err) {
		return ctrl.Result{}, nil
	}
	if err != nil {
		return ctrl.Result{}, err
	}
	if !onceConsumed(g) {
		return ctrl.Result{}, nil
	}
	log.FromContext(ctx).Info("one-shot network boot done; boot device back to Disk", "launcher", currentLauncherUID(g))
	if err := r.Backend.setBootDevice(ctx, swiftv1alpha1.BootDeviceDisk); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, r.Backend.setOnceMarker(ctx, nil)
}

// onceConsumed reports whether a launcher newer than the Once marker booted
// from the network and runs (it has read its intent, so the spec can change).
func onceConsumed(g *swiftv1alpha1.SwiftGuest) bool {
	marker, ok := g.Annotations[bmcv1alpha1.AnnotationBootOnceAfterPod]
	if !ok || g.Status.Boot == nil || g.Status.Boot.Device != swiftv1alpha1.BootDeviceNetwork {
		return false
	}
	return g.Status.Phase == swiftv1alpha1.SwiftGuestPhaseRunning && currentLauncherUID(g) != marker
}

// SetupWithManager watches only the agent's guest.
func (r *OnceReconciler) SetupWithManager(mgr ctrl.Manager) error {
	isGuest := predicate.NewPredicateFuncs(func(o client.Object) bool {
		return o.GetNamespace() == r.Backend.Namespace && o.GetName() == r.Backend.GuestName
	})
	return ctrl.NewControllerManagedBy(mgr).
		Named("swiftbmc-boot-once").
		For(&swiftv1alpha1.SwiftGuest{}, builder.WithPredicates(isGuest)).
		Complete(r)
}
