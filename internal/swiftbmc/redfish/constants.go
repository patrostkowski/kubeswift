package redfish

// Paths the service serves. One system per service: the guest.
const (
	pathRedfish          = "/redfish"
	pathServiceRoot      = "/redfish/v1"
	pathSystems          = pathServiceRoot + "/Systems"
	pathManagers         = pathServiceRoot + "/Managers"
	segmentEthernet      = "EthernetInterfaces"
	segmentResetAction   = "Actions/ComputerSystem.Reset"
	managerID            = "bmc"
	serviceRootID        = "RootService"
	redfishVersion       = "1.11.0"
	headerODataVersion   = "OData-Version"
	odataVersion         = "4.0"
	headerContentType    = "Content-Type"
	contentTypeJSON      = "application/json"
	headerAuthenticate   = "WWW-Authenticate"
	authenticateRealm    = `Basic realm="swiftbmc"`
	maxRequestBodyBytes  = 64 << 10
	errorCodeGeneral     = "Base.1.0.GeneralError"
	errorCodeUnsupported = "Base.1.0.ActionNotSupported"
	errorCodeBadValue    = "Base.1.0.PropertyValueNotInList"
	errorCodeNoAuth      = "Base.1.0.NoValidSession"
	errorCodeNotFound    = "Base.1.0.ResourceMissingAtURI"
)

// OData types of the resources served.
const (
	typeServiceRoot        = "#ServiceRoot.v1_11_0.ServiceRoot"
	typeSystemCollection   = "#ComputerSystemCollection.ComputerSystemCollection"
	typeComputerSystem     = "#ComputerSystem.v1_13_0.ComputerSystem"
	typeManagerCollection  = "#ManagerCollection.ManagerCollection"
	typeManager            = "#Manager.v1_10_0.Manager"
	typeEthernetCollection = "#EthernetInterfaceCollection.EthernetInterfaceCollection"
	typeEthernetInterface  = "#EthernetInterface.v1_6_0.EthernetInterface"
	systemManufacturer     = "KubeSwift"
	systemModel            = "SwiftGuest"
	managerModel           = "SwiftBMC"
	serviceName            = "SwiftBMC Redfish Service"
	systemCollectionName   = "Computer System Collection"
	managerCollectionName  = "Manager Collection"
	ethernetCollectionName = "Ethernet Interface Collection"
	managerName            = "SwiftBMC"
	dhcpAddressOrigin      = "DHCP"
)
