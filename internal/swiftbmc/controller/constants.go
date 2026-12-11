// Package controller reconciles SwiftGuestBMCs: one Redfish agent Deployment,
// Service, ServiceAccount and RoleBinding per BMC.
package controller

// Agent wiring.
const (
	// DefaultAgentClusterRole is the chart's ClusterRole the agent is bound to
	// in the BMC's namespace.
	DefaultAgentClusterRole = "kubeswift-swiftbmc-agent"

	nameSuffix         = "-swiftbmc"
	maxNameLength      = 63
	agentContainerName = "agent"
	agentPortName      = "redfish"
	agentPort          = 8000
	servicePort        = 80
	authVolumeName     = "auth"
	authMountPath      = "/etc/swiftbmc/auth"
	readinessPath      = "/redfish/v1"
	agentUser          = 65532
	agentReplicas      = 1
	agentCPURequest    = "10m"
	agentMemRequest    = "32Mi"
	agentMemLimit      = "128Mi"
	addressFormat      = "http://%s.%s.svc"
)

// Labels on everything the controller creates.
const (
	labelName      = "app.kubernetes.io/name"
	labelComponent = "app.kubernetes.io/component"
	labelManagedBy = "app.kubernetes.io/managed-by"
	labelBMC       = "bmc.kubeswift.io/name"
	valueName      = "kubeswift"
	valueComponent = "swiftbmc-agent"
	valueManagedBy = "swiftbmc-controller"
)

// Condition reasons.
const (
	reasonAvailable      = "Available"
	reasonProgressing    = "Progressing"
	reasonTerminate      = "RebootPolicyTerminate"
	reasonReset          = "RebootPolicyReset"
	reasonGuestNotFound  = "GuestNotFound"
	messageAvailable     = "the agent serves Redfish"
	messageProgressing   = "waiting for the agent to become available"
	messageTerminate     = "a one-shot boot override ends at the guest's next reboot"
	messageReset         = "the guest's rebootPolicy is not Terminate: a one-shot (Once) boot override also applies to its in-place reboots until its next launcher start"
	messageGuestNotFound = "the SwiftGuest named in spec.guestRef does not exist"
)
