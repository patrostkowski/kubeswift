package controller

import (
	"context"
	"slices"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	bmcv1alpha1 "github.com/kubeswift-io/kubeswift/api/bmc/v1alpha1"
	swiftv1alpha1 "github.com/kubeswift-io/kubeswift/api/swift/v1alpha1"
	"github.com/kubeswift-io/kubeswift/internal/scheme"
)

const (
	testNS     = "fake-baremetal"
	testBMC    = "fake-0"
	testImage  = "ghcr.io/kubeswift-io/kubeswift/swiftbmc:test"
	testSecret = "fake-0-bmc"
)

func testBMCObject() *bmcv1alpha1.SwiftGuestBMC {
	return &bmcv1alpha1.SwiftGuestBMC{
		ObjectMeta: metav1.ObjectMeta{Name: testBMC, Namespace: testNS, UID: "bmc-uid", Generation: 1},
		Spec: bmcv1alpha1.SwiftGuestBMCSpec{
			GuestRef:      corev1.LocalObjectReference{Name: "fake-0"},
			AuthSecretRef: corev1.LocalObjectReference{Name: testSecret},
		},
	}
}

func testGuest(policy swiftv1alpha1.RebootPolicy) *swiftv1alpha1.SwiftGuest {
	return &swiftv1alpha1.SwiftGuest{
		ObjectMeta: metav1.ObjectMeta{Name: "fake-0", Namespace: testNS},
		Spec: swiftv1alpha1.SwiftGuestSpec{
			BlankRootDisk: &swiftv1alpha1.BlankRootDiskSource{},
			Boot:          &swiftv1alpha1.GuestBootSpec{RebootPolicy: policy},
		},
	}
}

func newReconciler(objs ...client.Object) *Reconciler {
	c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(objs...).
		WithStatusSubresource(&bmcv1alpha1.SwiftGuestBMC{}).Build()
	return &Reconciler{Client: c, Scheme: scheme.Scheme, AgentImage: testImage, AgentClusterRole: DefaultAgentClusterRole}
}

func reconcileBMC(t *testing.T, r *Reconciler) *bmcv1alpha1.SwiftGuestBMC {
	t.Helper()
	key := types.NamespacedName{Namespace: testNS, Name: testBMC}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	var bmc bmcv1alpha1.SwiftGuestBMC
	if err := r.Get(context.Background(), key, &bmc); err != nil {
		t.Fatalf("get BMC: %v", err)
	}
	return &bmc
}

func TestReconcileCreatesAgent(t *testing.T) {
	bmc := testBMCObject()
	r := newReconciler(bmc, testGuest(swiftv1alpha1.RebootPolicyTerminate))
	got := reconcileBMC(t, r)
	ctx := context.Background()
	key := client.ObjectKey{Namespace: testNS, Name: testBMC + nameSuffix}

	var deploy appsv1.Deployment
	if err := r.Get(ctx, key, &deploy); err != nil {
		t.Fatalf("Deployment: %v", err)
	}
	if !metav1.IsControlledBy(&deploy, got) {
		t.Error("Deployment must be controlled by the BMC")
	}
	c := deploy.Spec.Template.Spec.Containers[0]
	if c.Image != testImage {
		t.Errorf("image = %q, want %q", c.Image, testImage)
	}
	for _, want := range []string{"--mode=agent", "--namespace=" + testNS, "--guest=fake-0", "--auth-dir=" + authMountPath} {
		if !slices.Contains(c.Args, want) {
			t.Errorf("args %v missing %q", c.Args, want)
		}
	}
	if v := deploy.Spec.Template.Spec.Volumes[0]; v.Secret == nil || v.Secret.SecretName != testSecret {
		t.Errorf("auth volume = %+v, want Secret %s", v, testSecret)
	}
	if sa := deploy.Spec.Template.Spec.ServiceAccountName; sa != key.Name {
		t.Errorf("serviceAccountName = %q, want %q", sa, key.Name)
	}

	var svc corev1.Service
	if err := r.Get(ctx, key, &svc); err != nil {
		t.Fatalf("Service: %v", err)
	}
	if p := svc.Spec.Ports[0]; p.Port != servicePort || p.TargetPort.StrVal != agentPortName {
		t.Errorf("service port = %+v, want %d -> %s", p, servicePort, agentPortName)
	}
	var sa corev1.ServiceAccount
	if err := r.Get(ctx, key, &sa); err != nil {
		t.Fatalf("ServiceAccount: %v", err)
	}
	var rb rbacv1.RoleBinding
	if err := r.Get(ctx, key, &rb); err != nil {
		t.Fatalf("RoleBinding: %v", err)
	}
	if rb.RoleRef.Kind != "ClusterRole" || rb.RoleRef.Name != DefaultAgentClusterRole || rb.Subjects[0].Name != key.Name {
		t.Errorf("RoleBinding = %+v / %+v", rb.RoleRef, rb.Subjects)
	}

	if got.Status.Address != "http://fake-0-swiftbmc.fake-baremetal.svc" || got.Status.ServiceName != key.Name {
		t.Errorf("status = %+v", got.Status)
	}
	if c := meta.FindStatusCondition(got.Status.Conditions, bmcv1alpha1.ConditionReady); c == nil || c.Status != metav1.ConditionFalse {
		t.Errorf("Ready = %+v, want False until the agent is available", c)
	}

	deploy.Status.AvailableReplicas = 1
	if err := r.Status().Update(ctx, &deploy); err != nil {
		t.Fatalf("update Deployment status: %v", err)
	}
	got = reconcileBMC(t, r)
	if c := meta.FindStatusCondition(got.Status.Conditions, bmcv1alpha1.ConditionReady); c == nil || c.Status != metav1.ConditionTrue {
		t.Errorf("Ready = %+v, want True", c)
	}
}

func TestBootOverrideExactCondition(t *testing.T) {
	cases := []struct {
		name  string
		guest *swiftv1alpha1.SwiftGuest
		want  metav1.ConditionStatus
	}{
		{"terminate", testGuest(swiftv1alpha1.RebootPolicyTerminate), metav1.ConditionTrue},
		{"reset", testGuest(swiftv1alpha1.RebootPolicyReset), metav1.ConditionFalse},
		{"no guest", nil, metav1.ConditionUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			objs := []client.Object{testBMCObject()}
			if tc.guest != nil {
				objs = append(objs, tc.guest)
			}
			got := reconcileBMC(t, newReconciler(objs...))
			c := meta.FindStatusCondition(got.Status.Conditions, bmcv1alpha1.ConditionBootOverrideExact)
			if c == nil || c.Status != tc.want {
				t.Errorf("BootOverrideExact = %+v, want %s", c, tc.want)
			}
		})
	}
}

func TestBMCsForGuest(t *testing.T) {
	other := testBMCObject()
	other.Name, other.Spec.GuestRef.Name = "other", "other-guest"
	r := newReconciler(testBMCObject(), other)
	reqs := r.bmcsForGuest(context.Background(), testGuest(swiftv1alpha1.RebootPolicyReset))
	if len(reqs) != 1 || reqs[0].Name != testBMC {
		t.Errorf("requests = %v, want only %s", reqs, testBMC)
	}
}

func TestResourceNameIsBounded(t *testing.T) {
	bmc := testBMCObject()
	bmc.Name = "a-very-long-bmc-name-that-goes-on-and-on-past-the-dns-label-limit"
	if n := resourceName(bmc); len(n) > maxNameLength {
		t.Errorf("name %q is %d characters, over %d", n, len(n), maxNameLength)
	}
}
