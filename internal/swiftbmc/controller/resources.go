package controller

import (
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"

	bmcv1alpha1 "github.com/kubeswift-io/kubeswift/api/bmc/v1alpha1"
	"github.com/kubeswift-io/kubeswift/internal/names"
)

// resourceName is the name of every object of a BMC.
func resourceName(bmc *bmcv1alpha1.SwiftGuestBMC) string {
	return names.Bounded(bmc.Name, nameSuffix, maxNameLength)
}

// address is the BMC's Redfish endpoint.
func address(bmc *bmcv1alpha1.SwiftGuestBMC) string {
	return fmt.Sprintf(addressFormat, resourceName(bmc), bmc.Namespace)
}

func selectorLabels(bmc *bmcv1alpha1.SwiftGuestBMC) map[string]string {
	return map[string]string{
		labelName:      valueName,
		labelComponent: valueComponent,
		labelBMC:       names.LabelValue(bmc.Name),
	}
}

func objectLabels(bmc *bmcv1alpha1.SwiftGuestBMC) map[string]string {
	l := selectorLabels(bmc)
	l[labelManagedBy] = valueManagedBy
	return l
}

// agentArgs are the agent's flags (cmd/swiftbmc --mode=agent).
func agentArgs(bmc *bmcv1alpha1.SwiftGuestBMC) []string {
	return []string{
		"--mode=agent",
		"--namespace=" + bmc.Namespace,
		"--guest=" + bmc.Spec.GuestRef.Name,
		"--auth-dir=" + authMountPath,
		fmt.Sprintf("--listen=:%d", agentPort),
	}
}

// mutateDeployment sets the agent Deployment's desired state. The selector is
// immutable, so it is only set on create.
func mutateDeployment(d *appsv1.Deployment, bmc *bmcv1alpha1.SwiftGuestBMC, image string) {
	d.Labels = objectLabels(bmc)
	if d.Spec.Selector == nil {
		d.Spec.Selector = &metav1.LabelSelector{MatchLabels: selectorLabels(bmc)}
	}
	d.Spec.Replicas = ptr.To[int32](agentReplicas)
	d.Spec.Template.Labels = objectLabels(bmc)
	d.Spec.Template.Spec = corev1.PodSpec{
		ServiceAccountName: resourceName(bmc),
		SecurityContext: &corev1.PodSecurityContext{
			RunAsNonRoot:   ptr.To(true),
			RunAsUser:      ptr.To[int64](agentUser),
			SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
		Containers: []corev1.Container{{
			Name:  agentContainerName,
			Image: image,
			Args:  agentArgs(bmc),
			Ports: []corev1.ContainerPort{{Name: agentPortName, ContainerPort: agentPort, Protocol: corev1.ProtocolTCP}},
			ReadinessProbe: &corev1.Probe{ProbeHandler: corev1.ProbeHandler{
				HTTPGet: &corev1.HTTPGetAction{Path: readinessPath, Port: intstr.FromString(agentPortName)},
			}},
			VolumeMounts: []corev1.VolumeMount{{Name: authVolumeName, MountPath: authMountPath, ReadOnly: true}},
			Resources: corev1.ResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse(agentCPURequest),
					corev1.ResourceMemory: resource.MustParse(agentMemRequest),
				},
				Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse(agentMemLimit)},
			},
			SecurityContext: &corev1.SecurityContext{
				AllowPrivilegeEscalation: ptr.To(false),
				ReadOnlyRootFilesystem:   ptr.To(true),
				Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
			},
		}},
		Volumes: []corev1.Volume{{
			Name: authVolumeName,
			VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
				SecretName: bmc.Spec.AuthSecretRef.Name,
			}},
		}},
	}
}

// mutateService sets the Redfish Service's desired state, keeping the
// ClusterIP the API server assigned.
func mutateService(s *corev1.Service, bmc *bmcv1alpha1.SwiftGuestBMC) {
	s.Labels = objectLabels(bmc)
	s.Spec.Type = corev1.ServiceTypeClusterIP
	s.Spec.Selector = selectorLabels(bmc)
	s.Spec.Ports = []corev1.ServicePort{{
		Name:       agentPortName,
		Port:       servicePort,
		TargetPort: intstr.FromString(agentPortName),
		Protocol:   corev1.ProtocolTCP,
	}}
}

func mutateServiceAccount(sa *corev1.ServiceAccount, bmc *bmcv1alpha1.SwiftGuestBMC) {
	sa.Labels = objectLabels(bmc)
}

// mutateRoleBinding binds the agent's ServiceAccount to the agent ClusterRole
// in the BMC's namespace. The roleRef is immutable, so it is only set on create.
func mutateRoleBinding(rb *rbacv1.RoleBinding, bmc *bmcv1alpha1.SwiftGuestBMC, clusterRole string) {
	rb.Labels = objectLabels(bmc)
	if rb.RoleRef.Name == "" {
		rb.RoleRef = rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: clusterRole}
	}
	rb.Subjects = []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: resourceName(bmc), Namespace: bmc.Namespace}}
}
