package redfish

import "github.com/stmcginnis/gofish/schemas"

// Response bodies. Enum values and Boot come from gofish's schemas; resources
// are a local subset because gofish keeps links in unexported fields, so its
// resource types do not marshal as server responses.

type odataLink struct {
	ID string `json:"@odata.id"`
}

type resourceStatus struct {
	State  schemas.State  `json:"State"`
	Health schemas.Health `json:"Health"`
}

var statusEnabledOK = resourceStatus{State: schemas.EnabledState, Health: schemas.OKHealth}

type serviceRoot struct {
	ODataType      string    `json:"@odata.type"`
	ODataID        string    `json:"@odata.id"`
	ID             string    `json:"Id"`
	Name           string    `json:"Name"`
	RedfishVersion string    `json:"RedfishVersion"`
	UUID           string    `json:"UUID,omitempty"`
	Systems        odataLink `json:"Systems"`
	Managers       odataLink `json:"Managers"`
}

type collection struct {
	ODataType string      `json:"@odata.type"`
	ODataID   string      `json:"@odata.id"`
	Name      string      `json:"Name"`
	Members   []odataLink `json:"Members"`
	Count     int         `json:"Members@odata.count"`
}

type computerSystem struct {
	ODataType          string             `json:"@odata.type"`
	ODataID            string             `json:"@odata.id"`
	ID                 string             `json:"Id"`
	Name               string             `json:"Name"`
	UUID               string             `json:"UUID,omitempty"`
	Manufacturer       string             `json:"Manufacturer"`
	Model              string             `json:"Model"`
	SerialNumber       string             `json:"SerialNumber"`
	SystemType         schemas.SystemType `json:"SystemType"`
	PowerState         schemas.PowerState `json:"PowerState"`
	Status             resourceStatus     `json:"Status"`
	Boot               schemas.Boot       `json:"Boot"`
	EthernetInterfaces odataLink          `json:"EthernetInterfaces"`
	Actions            systemActions      `json:"Actions"`
	Links              systemLinks        `json:"Links"`
}

type systemActions struct {
	Reset resetAction `json:"#ComputerSystem.Reset"`
}

type resetAction struct {
	Target          string              `json:"target"`
	AllowableValues []schemas.ResetType `json:"ResetType@Redfish.AllowableValues"`
}

type systemLinks struct {
	ManagedBy []odataLink `json:"ManagedBy"`
}

type manager struct {
	ODataType   string              `json:"@odata.type"`
	ODataID     string              `json:"@odata.id"`
	ID          string              `json:"Id"`
	Name        string              `json:"Name"`
	Model       string              `json:"Model"`
	ManagerType schemas.ManagerType `json:"ManagerType"`
	Status      resourceStatus      `json:"Status"`
	Links       managerLinks        `json:"Links"`
}

type managerLinks struct {
	ManagerForServers []odataLink `json:"ManagerForServers"`
}

type ethernetInterface struct {
	ODataType           string         `json:"@odata.type"`
	ODataID             string         `json:"@odata.id"`
	ID                  string         `json:"Id"`
	Name                string         `json:"Name"`
	MACAddress          string         `json:"MACAddress"`
	PermanentMACAddress string         `json:"PermanentMACAddress"`
	InterfaceEnabled    bool           `json:"InterfaceEnabled"`
	IPv4Addresses       []ipv4Address  `json:"IPv4Addresses"`
	Status              resourceStatus `json:"Status"`
}

type ipv4Address struct {
	Address       string `json:"Address"`
	AddressOrigin string `json:"AddressOrigin"`
}

type redfishError struct {
	Error redfishErrorBody `json:"error"`
}

type redfishErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// resetRequest is the body of ComputerSystem.Reset.
type resetRequest struct {
	ResetType schemas.ResetType `json:"ResetType"`
}

// systemPatch is the body of a PATCH to the system; only Boot is settable.
type systemPatch struct {
	Boot *schemas.Boot `json:"Boot"`
}
