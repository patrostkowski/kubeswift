package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Condition types on a SwiftGuestBMC.
const (
	// ConditionReady is True when the BMC agent serves Redfish.
	ConditionReady = "Ready"
	// ConditionBootOverrideExact is False when the guest's rebootPolicy is not
	// Terminate: a one-shot (Once) boot override then also applies to the
	// guest's in-place reboots until the next launcher start.
	ConditionBootOverrideExact = "BootOverrideExact"
)

// AnnotationBootOnceAfterPod marks a one-shot network boot override on a
// SwiftGuest: its value is the UID of the launcher pod running when the
// override was set ("none" without one). The BMC sets spec.boot.device back to
// Disk once a later launcher has booted from the network.
const AnnotationBootOnceAfterPod = "bmc.kubeswift.io/boot-once-after-pod"

// BootOnceNoPod is AnnotationBootOnceAfterPod's value when no launcher ran.
const BootOnceNoPod = "none"

// SwiftGuestBMCSpec defines a Redfish BMC for one SwiftGuest.
type SwiftGuestBMCSpec struct {
	// GuestRef is the SwiftGuest, in the same namespace, this BMC manages.
	GuestRef corev1.LocalObjectReference `json:"guestRef"`
	// AuthSecretRef is a Secret, in the same namespace, with the Redfish
	// Basic auth credentials in the keys username and password.
	AuthSecretRef corev1.LocalObjectReference `json:"authSecretRef"`
}

// SwiftGuestBMCStatus is the observed state of a SwiftGuestBMC.
type SwiftGuestBMCStatus struct {
	// Conditions: Ready, BootOverrideExact.
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
	// ServiceName is the Service that serves Redfish for the guest.
	// +optional
	ServiceName string `json:"serviceName,omitempty"`
	// Address is the Redfish endpoint, e.g. http://<service>.<namespace>.svc.
	// +optional
	Address string `json:"address,omitempty"`
}

// SwiftGuestBMC is a Redfish BMC for a SwiftGuest: a per-guest agent and
// Service that turn Redfish power and boot calls into SwiftGuest actions.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=swiftguestbmcs,scope=Namespaced,shortName=sgbmc
// +kubebuilder:printcolumn:name="Guest",type=string,JSONPath=`.spec.guestRef.name`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Address",type=string,JSONPath=`.status.address`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type SwiftGuestBMC struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   SwiftGuestBMCSpec   `json:"spec,omitempty"`
	Status SwiftGuestBMCStatus `json:"status,omitempty"`
}

// SwiftGuestBMCList is a list of SwiftGuestBMCs.
// +kubebuilder:object:root=true
type SwiftGuestBMCList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []SwiftGuestBMC `json:"items"`
}
