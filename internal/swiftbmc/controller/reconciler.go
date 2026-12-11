package controller

import (
	"context"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	bmcv1alpha1 "github.com/kubeswift-io/kubeswift/api/bmc/v1alpha1"
	swiftv1alpha1 "github.com/kubeswift-io/kubeswift/api/swift/v1alpha1"
)

// Reconciler gives each SwiftGuestBMC a Redfish agent: a Deployment running
// cmd/swiftbmc --mode=agent, its Service, ServiceAccount and RoleBinding.
type Reconciler struct {
	client.Client
	Scheme *runtime.Scheme
	// AgentImage is the swiftbmc image the agent runs.
	AgentImage string
	// AgentClusterRole is the ClusterRole bound to the agent's ServiceAccount.
	AgentClusterRole string
}

// Reconcile ensures the BMC's objects and reports its status.
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var bmc bmcv1alpha1.SwiftGuestBMC
	if err := r.Get(ctx, req.NamespacedName, &bmc); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !bmc.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}

	if err := r.ensureObjects(ctx, &bmc); err != nil {
		return ctrl.Result{}, err
	}

	var deploy appsv1.Deployment
	if err := r.Get(ctx, client.ObjectKey{Namespace: bmc.Namespace, Name: resourceName(&bmc)}, &deploy); err != nil {
		return ctrl.Result{}, err
	}
	var guest swiftv1alpha1.SwiftGuest
	guestErr := r.Get(ctx, client.ObjectKey{Namespace: bmc.Namespace, Name: bmc.Spec.GuestRef.Name}, &guest)
	if guestErr != nil && !apierrors.IsNotFound(guestErr) {
		return ctrl.Result{}, guestErr
	}
	var guestPtr *swiftv1alpha1.SwiftGuest
	if guestErr == nil {
		guestPtr = &guest
	}
	return ctrl.Result{}, r.patchStatus(ctx, &bmc, &deploy, guestPtr)
}

// ensureObjects creates or updates the agent's ServiceAccount, RoleBinding,
// Deployment and Service, all controlled by the BMC.
func (r *Reconciler) ensureObjects(ctx context.Context, bmc *bmcv1alpha1.SwiftGuestBMC) error {
	objectMeta := func() metav1.ObjectMeta {
		return metav1.ObjectMeta{Name: resourceName(bmc), Namespace: bmc.Namespace}
	}
	sa := &corev1.ServiceAccount{ObjectMeta: objectMeta()}
	rb := &rbacv1.RoleBinding{ObjectMeta: objectMeta()}
	deploy := &appsv1.Deployment{ObjectMeta: objectMeta()}
	svc := &corev1.Service{ObjectMeta: objectMeta()}

	steps := []struct {
		obj    client.Object
		mutate func()
	}{
		{sa, func() { mutateServiceAccount(sa, bmc) }},
		{rb, func() { mutateRoleBinding(rb, bmc, r.AgentClusterRole) }},
		{deploy, func() { mutateDeployment(deploy, bmc, r.AgentImage) }},
		{svc, func() { mutateService(svc, bmc) }},
	}
	for _, s := range steps {
		obj, mutate := s.obj, s.mutate
		if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, obj, func() error {
			mutate()
			return controllerutil.SetControllerReference(bmc, obj, r.Scheme)
		}); err != nil {
			return fmt.Errorf("ensure %T %s: %w", obj, obj.GetName(), err)
		}
	}
	return nil
}

func (r *Reconciler) patchStatus(
	ctx context.Context,
	bmc *bmcv1alpha1.SwiftGuestBMC,
	deploy *appsv1.Deployment,
	guest *swiftv1alpha1.SwiftGuest,
) error {
	patch := client.MergeFrom(bmc.DeepCopy())
	bmc.Status.ServiceName = resourceName(bmc)
	bmc.Status.Address = address(bmc)
	meta.SetStatusCondition(&bmc.Status.Conditions, readyCondition(deploy, bmc.Generation))
	meta.SetStatusCondition(&bmc.Status.Conditions, bootOverrideCondition(guest, bmc.Generation))
	return r.Status().Patch(ctx, bmc, patch)
}

func readyCondition(deploy *appsv1.Deployment, generation int64) metav1.Condition {
	c := metav1.Condition{
		Type:               bmcv1alpha1.ConditionReady,
		Status:             metav1.ConditionFalse,
		Reason:             reasonProgressing,
		Message:            messageProgressing,
		ObservedGeneration: generation,
	}
	if deploy.Status.AvailableReplicas > 0 {
		c.Status, c.Reason, c.Message = metav1.ConditionTrue, reasonAvailable, messageAvailable
	}
	return c
}

func bootOverrideCondition(guest *swiftv1alpha1.SwiftGuest, generation int64) metav1.Condition {
	c := metav1.Condition{Type: bmcv1alpha1.ConditionBootOverrideExact, ObservedGeneration: generation}
	switch {
	case guest == nil:
		c.Status, c.Reason, c.Message = metav1.ConditionUnknown, reasonGuestNotFound, messageGuestNotFound
	case guest.EffectiveRebootPolicy() == swiftv1alpha1.RebootPolicyTerminate:
		c.Status, c.Reason, c.Message = metav1.ConditionTrue, reasonTerminate, messageTerminate
	default:
		c.Status, c.Reason, c.Message = metav1.ConditionFalse, reasonReset, messageReset
	}
	return c
}

// SetupWithManager watches BMCs, their objects, and the guests they name.
func (r *Reconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named("swiftguestbmc").
		For(&bmcv1alpha1.SwiftGuestBMC{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Owns(&corev1.ServiceAccount{}).
		Owns(&rbacv1.RoleBinding{}).
		Watches(&swiftv1alpha1.SwiftGuest{}, handler.EnqueueRequestsFromMapFunc(r.bmcsForGuest)).
		Complete(r)
}

// bmcsForGuest enqueues the BMCs in the guest's namespace that name it.
func (r *Reconciler) bmcsForGuest(ctx context.Context, obj client.Object) []reconcile.Request {
	var list bmcv1alpha1.SwiftGuestBMCList
	if err := r.List(ctx, &list, client.InNamespace(obj.GetNamespace())); err != nil {
		return nil
	}
	var out []reconcile.Request
	for i := range list.Items {
		if list.Items[i].Spec.GuestRef.Name == obj.GetName() {
			out = append(out, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
		}
	}
	return out
}
