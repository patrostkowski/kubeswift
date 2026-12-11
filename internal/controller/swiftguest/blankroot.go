package swiftguest

import (
	"context"
	"fmt"
	"strconv"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	swiftv1alpha1 "github.com/kubeswift-io/kubeswift/api/swift/v1alpha1"
	"github.com/kubeswift-io/kubeswift/internal/names"
	"github.com/kubeswift-io/kubeswift/internal/resolved"
	"github.com/kubeswift-io/kubeswift/internal/rootdisk"
	"github.com/kubeswift-io/kubeswift/internal/runtimeintent"
)

const (
	// BlankRootJobPrefix names the Job that prepares an empty root disk.
	BlankRootJobPrefix = "swiftguest-rootblank-"
	roleBlankRootJob   = "root-disk-blank"

	blankRootContainer = "blank"
	blankRootVolume    = "dst"
	blankRootMountPath = "/dst"

	envBlankSizeBytes = "SIZE_BYTES"
	envBlankTarget    = "TARGET"

	// blankRootFilesystemScript creates the sparse image.raw the launcher attaches.
	blankRootFilesystemScript = `set -e
truncate -s "${SIZE_BYTES}" "${TARGET}"
sync
echo "blank root disk ready: $(stat -c %s "${TARGET}") bytes"`

	// blankRootBlockScript zeroes the first and last MiB, so no stale partition
	// table (primary or backup GPT) from a reused volume reaches the firmware.
	blankRootBlockScript = `set -e
size=$(blockdev --getsize64 "${TARGET}")
dd if=/dev/zero of="${TARGET}" bs=1M count=1 conv=fsync status=none
if [ "${size}" -gt 2097152 ]; then
  dd if=/dev/zero of="${TARGET}" bs=1M count=1 seek=$(( size / 1048576 - 1 )) conv=fsync status=none
fi
echo "blank root disk ready: ${size} bytes"`
)

// defaultRootDiskSize is the root disk size when the SwiftGuestClass sets none.
var defaultRootDiskSize = resource.MustParse("40Gi")

// BlankRootJobName returns the deterministic blank root disk Job name for a guest.
func BlankRootJobName(guestName string) string {
	return names.JobName(BlankRootJobPrefix+guestName, "")
}

// ensureBlankRootDisk provisions the empty root disk of a spec.blankRootDisk
// guest. The PVC follows the root disk rules (#1033, #1034): it is created
// seed-pending, prepared once by a Job, and never written again.
func (r *SwiftGuestReconciler) ensureBlankRootDisk(
	ctx context.Context,
	guest *swiftv1alpha1.SwiftGuest,
	rg *resolved.ResolvedGuest,
) (*RootDiskCloneResult, error) {
	pvcName := RootDiskCloneName(guest.Name)

	if res, handled, err := r.restoreSeededRootDisk(ctx, guest, pvcName); handled {
		return res, err
	}

	targetSize := rg.RootDisk.Size
	if targetSize.IsZero() {
		targetSize = defaultRootDiskSize
	}

	var pvc corev1.PersistentVolumeClaim
	err := r.Get(ctx, client.ObjectKey{Name: pvcName, Namespace: guest.Namespace}, &pvc)
	if errors.IsNotFound(err) {
		return nil, r.createBlankRootPVC(ctx, guest, rg, pvcName, targetSize)
	}
	if err != nil {
		return nil, err
	}

	if err := r.claimDisk(ctx, guest, &pvc); err != nil {
		return nil, err
	}
	jobName := BlankRootJobName(guest.Name)
	if err := r.ensureDiskSeeded(ctx, guest, &pvc, seedJob{
		name: jobName,
		what: "blank root disk Job",
		create: func(pvcUID string) error {
			return r.createBlankRootJob(ctx, guest, rg, jobName, pvcName, pvcUID, targetSize)
		},
		failed: func(job *batchv1.Job) error {
			return rootDiskFailed("blank root disk Job %s failed: %s (delete the Job to retry)", jobName, jobFailureMessage(job))
		},
	}); err != nil {
		return nil, err
	}
	if pvc.Status.Phase != corev1.ClaimBound {
		return nil, fmt.Errorf("blank root disk PVC %s not yet Bound (phase=%s)", pvcName, pvc.Status.Phase)
	}
	return &RootDiskCloneResult{PVCName: pvcName}, nil
}

// createBlankRootPVC creates the empty, seed-pending root disk PVC. With no
// source image, an unset storage class means the cluster default.
func (r *SwiftGuestReconciler) createBlankRootPVC(
	ctx context.Context,
	guest *swiftv1alpha1.SwiftGuest,
	rg *resolved.ResolvedGuest,
	pvcName string,
	size resource.Quantity,
) error {
	var storageClassName *string
	if rg.Storage.StorageClassName != "" {
		storageClassName = ptr.To(rg.Storage.StorageClassName)
	}
	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:      pvcName,
			Namespace: guest.Namespace,
			Labels: map[string]string{
				rootdisk.LabelGuest: guest.Name,
				rootdisk.LabelRole:  rootdisk.RoleRootDisk,
			},
			Annotations:     seedPendingAnnotations(),
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(guest, swiftGuestGVK)},
		},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes:      resolvedAccessModes(rg),
			VolumeMode:       resolvedVolumeMode(rg),
			StorageClassName: storageClassName,
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: size},
			},
		},
	}
	if err := r.Create(ctx, pvc); err != nil {
		if errors.IsAlreadyExists(err) {
			return fmt.Errorf("blank root disk PVC %s being created", pvcName)
		}
		return fmt.Errorf("create blank root disk PVC: %w", err)
	}
	return fmt.Errorf("blank root disk PVC %s created, waiting for its Job", pvcName)
}

// createBlankRootJob creates the Job that prepares the empty root disk: an
// image.raw of the target size on Filesystem, a wiped partition table on Block.
// It also binds WaitForFirstConsumer volumes on the launcher's node.
func (r *SwiftGuestReconciler) createBlankRootJob(
	ctx context.Context,
	guest *swiftv1alpha1.SwiftGuest,
	rg *resolved.ResolvedGuest,
	jobName, pvcName, pvcUID string,
	size resource.Quantity,
) error {
	container := corev1.Container{
		Name:            blankRootContainer,
		Image:           CloneJobImage(),
		ImagePullPolicy: corev1.PullIfNotPresent,
		Env: []corev1.EnvVar{
			{Name: envBlankSizeBytes, Value: strconv.FormatInt(size.Value(), 10)},
		},
	}
	if rg.GetRootDiskVolumeMode() == string(corev1.PersistentVolumeBlock) {
		container.Command = []string{"/bin/sh", "-c", blankRootBlockScript}
		container.Env = append(container.Env, corev1.EnvVar{Name: envBlankTarget, Value: CloneJobBlockDevicePath})
		container.VolumeDevices = []corev1.VolumeDevice{{Name: blankRootVolume, DevicePath: CloneJobBlockDevicePath}}
	} else {
		container.Command = []string{"/bin/sh", "-c", blankRootFilesystemScript}
		container.Env = append(container.Env, corev1.EnvVar{
			Name:  envBlankTarget,
			Value: blankRootMountPath + "/" + runtimeintent.RootDiskImageFile,
		})
		container.VolumeMounts = []corev1.VolumeMount{{Name: blankRootVolume, MountPath: blankRootMountPath}}
	}

	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      jobName,
			Namespace: guest.Namespace,
			Labels: map[string]string{
				rootdisk.LabelGuest: guest.Name,
				rootdisk.LabelRole:  roleBlankRootJob,
			},
			Annotations:     map[string]string{AnnotationSeedTargetUID: pvcUID},
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(guest, swiftGuestGVK)},
		},
		Spec: batchv1.JobSpec{
			BackoffLimit: ptr.To(int32(3)),
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					RestartPolicy:                corev1.RestartPolicyNever,
					AutomountServiceAccountToken: ptr.To(false),
					ImagePullSecrets:             LauncherImagePullSecrets(),
					Containers:                   []corev1.Container{container},
					Volumes: []corev1.Volume{{
						Name: blankRootVolume,
						VolumeSource: corev1.VolumeSource{
							PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: pvcName},
						},
					}},
				},
			},
		},
	}
	// Same node as the launcher, so the RWO disk does not move between nodes.
	if node := launcherTargetNode(guest); node != "" {
		job.Spec.Template.Spec.NodeSelector = map[string]string{corev1.LabelHostname: node}
	}

	if err := r.Create(ctx, job); err != nil && !errors.IsAlreadyExists(err) {
		return fmt.Errorf("create blank root disk Job: %w", err)
	}
	return nil
}
