package swiftguest

import (
	"context"
	"errors"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	swiftv1alpha1 "github.com/kubeswift-io/kubeswift/api/swift/v1alpha1"
	"github.com/kubeswift-io/kubeswift/internal/resolved"
	"github.com/kubeswift-io/kubeswift/internal/rootdisk"
)

const blankTestGuest = "pxe"

func newBlankGuest() *swiftv1alpha1.SwiftGuest {
	return &swiftv1alpha1.SwiftGuest{
		ObjectMeta: metav1.ObjectMeta{Name: blankTestGuest, Namespace: "default", UID: "guest-uid"},
		Spec: swiftv1alpha1.SwiftGuestSpec{
			BlankRootDisk: &swiftv1alpha1.BlankRootDiskSource{},
			GuestClassRef: corev1.LocalObjectReference{Name: "default"},
		},
	}
}

func blankResolved(volumeMode, storageClass string, size string) *resolved.ResolvedGuest {
	rg := &resolved.ResolvedGuest{
		RootDisk: resolved.RootDisk{Blank: true, Format: "raw"},
		Storage: resolved.Storage{
			AccessMode:       string(corev1.ReadWriteOnce),
			VolumeMode:       volumeMode,
			StorageClassName: storageClass,
		},
	}
	if size != "" {
		rg.RootDisk.Size = resource.MustParse(size)
	}
	return rg
}

func getBlankPVC(t *testing.T, r *SwiftGuestReconciler) *corev1.PersistentVolumeClaim {
	t.Helper()
	var pvc corev1.PersistentVolumeClaim
	key := client.ObjectKey{Name: RootDiskCloneName(blankTestGuest), Namespace: "default"}
	if err := r.Get(context.Background(), key, &pvc); err != nil {
		t.Fatalf("get blank root PVC: %v", err)
	}
	return &pvc
}

func envValue(c corev1.Container, name string) string {
	for _, e := range c.Env {
		if e.Name == name {
			return e.Value
		}
	}
	return ""
}

func TestEnsureBlankRootDisk_CreatesSeedPendingPVC(t *testing.T) {
	cases := []struct {
		name      string
		rg        *resolved.ResolvedGuest
		wantClass *string
		wantSize  string
		wantMode  corev1.PersistentVolumeMode
	}{
		{
			name:     "cluster default class and class size",
			rg:       blankResolved("Filesystem", "", "20Gi"),
			wantSize: "20Gi",
			wantMode: corev1.PersistentVolumeFilesystem,
		},
		{
			name:      "explicit class, Block, default size",
			rg:        blankResolved("Block", "fast", ""),
			wantClass: ptr.To("fast"),
			wantSize:  defaultRootDiskSize.String(),
			wantMode:  corev1.PersistentVolumeBlock,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			guest := newBlankGuest()
			r := newReconcilerWithGuest(t, guest)

			res, err := r.EnsureRootDiskClone(context.Background(), guest, tc.rg)
			if err == nil || res != nil {
				t.Fatalf("first pass must wait for the new PVC, got res=%v err=%v", res, err)
			}

			pvc := getBlankPVC(t, r)
			if got := pvc.Annotations[AnnotationDiskSeed]; got != DiskSeedPending {
				t.Errorf("%s = %q, want %q", AnnotationDiskSeed, got, DiskSeedPending)
			}
			if pvc.Labels[rootdisk.LabelRole] != rootdisk.RoleRootDisk || pvc.Labels[rootdisk.LabelGuest] != blankTestGuest {
				t.Errorf("labels = %v, want root-disk labels for %s", pvc.Labels, blankTestGuest)
			}
			if !metav1.IsControlledBy(pvc, guest) {
				t.Error("PVC must be controlled by the guest")
			}
			if !equalStringPtr(pvc.Spec.StorageClassName, tc.wantClass) {
				t.Errorf("storageClassName = %v, want %v", ptr.Deref(pvc.Spec.StorageClassName, "<nil>"), ptr.Deref(tc.wantClass, "<nil>"))
			}
			if got := pvc.Spec.Resources.Requests[corev1.ResourceStorage]; got.String() != tc.wantSize {
				t.Errorf("size = %s, want %s", got.String(), tc.wantSize)
			}
			if pvc.Spec.VolumeMode == nil || *pvc.Spec.VolumeMode != tc.wantMode {
				t.Errorf("volumeMode = %v, want %s", pvc.Spec.VolumeMode, tc.wantMode)
			}
		})
	}
}

func TestEnsureBlankRootDisk_JobPerVolumeMode(t *testing.T) {
	cases := []struct {
		name       string
		volumeMode string
		wantTarget string
		wantDevice bool
	}{
		{name: "Filesystem", volumeMode: "Filesystem", wantTarget: "/dst/image.raw"},
		{name: "Block", volumeMode: "Block", wantTarget: CloneJobBlockDevicePath, wantDevice: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			guest := newBlankGuest()
			r := newReconcilerWithGuest(t, guest)
			rg := blankResolved(tc.volumeMode, "", "10Gi")
			ctx := context.Background()

			_, _ = r.EnsureRootDiskClone(ctx, guest, rg)
			if _, err := r.EnsureRootDiskClone(ctx, guest, rg); err == nil {
				t.Fatal("second pass must wait for the Job")
			}

			pvc := getBlankPVC(t, r)
			job := getCreatedJob(t, r, BlankRootJobName(blankTestGuest))
			if got := job.Annotations[AnnotationSeedTargetUID]; got != string(pvc.UID) {
				t.Errorf("%s = %q, want the PVC UID %q", AnnotationSeedTargetUID, got, pvc.UID)
			}
			c := job.Spec.Template.Spec.Containers[0]
			if got := envValue(c, envBlankTarget); got != tc.wantTarget {
				t.Errorf("%s = %q, want %q", envBlankTarget, got, tc.wantTarget)
			}
			if got := envValue(c, envBlankSizeBytes); got != "10737418240" {
				t.Errorf("%s = %q, want 10737418240", envBlankSizeBytes, got)
			}
			if gotDevice := len(c.VolumeDevices) == 1; gotDevice != tc.wantDevice {
				t.Errorf("VolumeDevices = %v, want device=%v", c.VolumeDevices, tc.wantDevice)
			}
			if gotMount := len(c.VolumeMounts) == 1; gotMount == tc.wantDevice {
				t.Errorf("VolumeMounts = %v, want mount=%v", c.VolumeMounts, !tc.wantDevice)
			}
		})
	}
}

func TestEnsureBlankRootDisk_ReadyAfterJobAndBind(t *testing.T) {
	guest := newBlankGuest()
	r := newReconcilerWithGuest(t, guest)
	rg := blankResolved("Filesystem", "", "10Gi")
	ctx := context.Background()

	_, _ = r.EnsureRootDiskClone(ctx, guest, rg)
	_, _ = r.EnsureRootDiskClone(ctx, guest, rg)

	job := getCreatedJob(t, r, BlankRootJobName(blankTestGuest))
	job.Status.Succeeded = 1
	if err := r.Status().Update(ctx, job); err != nil {
		t.Fatalf("complete Job: %v", err)
	}
	pvc := getBlankPVC(t, r)
	pvc.Status.Phase = corev1.ClaimBound
	if err := r.Status().Update(ctx, pvc); err != nil {
		t.Fatalf("bind PVC: %v", err)
	}

	// The first pass after the Job records the seed; the next one returns the disk.
	_, _ = r.EnsureRootDiskClone(ctx, guest, rg)
	res, err := r.EnsureRootDiskClone(ctx, guest, rg)
	if err != nil {
		t.Fatalf("EnsureRootDiskClone: %v", err)
	}
	if res.PVCName != RootDiskCloneName(blankTestGuest) || res.NeedsGrowInit {
		t.Errorf("result = %+v, want the root PVC with no grow-init", res)
	}
	if got := getBlankPVC(t, r).Annotations[AnnotationDiskSeed]; got != DiskSeedDone {
		t.Errorf("%s = %q, want %q", AnnotationDiskSeed, got, DiskSeedDone)
	}

	// A seeded disk is never prepared again, even if its Job is gone.
	if err := r.Delete(ctx, job); err != nil {
		t.Fatalf("delete Job: %v", err)
	}
	if _, err := r.EnsureRootDiskClone(ctx, guest, rg); err != nil {
		t.Fatalf("seeded disk must stay ready without its Job: %v", err)
	}
	var jobs batchv1.JobList
	if err := r.List(ctx, &jobs, client.InNamespace("default")); err != nil {
		t.Fatalf("list Jobs: %v", err)
	}
	if len(jobs.Items) != 0 {
		t.Errorf("Jobs = %d, want none recreated for a seeded disk", len(jobs.Items))
	}
}

func TestEnsureBlankRootDisk_ForeignPVCIsAConflict(t *testing.T) {
	guest := newBlankGuest()
	r := newReconcilerWithGuest(t, guest)
	foreign := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: RootDiskCloneName(blankTestGuest), Namespace: "default"},
	}
	if err := r.Create(context.Background(), foreign); err != nil {
		t.Fatalf("create foreign PVC: %v", err)
	}

	_, err := r.EnsureRootDiskClone(context.Background(), guest, blankResolved("Filesystem", "", "10Gi"))
	var failure *rootDiskFailure
	if !errors.As(err, &failure) || failure.reason != reasonRootDiskConflict {
		t.Fatalf("err = %v, want a %s failure", err, reasonRootDiskConflict)
	}
}

func equalStringPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
