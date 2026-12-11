package redfish

import "net/http"

func ethernetPath(systemID string) string { return systemPath(systemID) + "/" + segmentEthernet }

func (s *Server) handleEthernetInterfaces(w http.ResponseWriter, r *http.Request) {
	sys, ok := s.system(w, r)
	if !ok {
		return
	}
	members := make([]odataLink, 0, len(sys.Interfaces))
	for _, nic := range sys.Interfaces {
		members = append(members, odataLink{ID: ethernetPath(sys.ID) + "/" + nic.ID})
	}
	writeJSON(w, http.StatusOK, collection{
		ODataType: typeEthernetCollection,
		ODataID:   ethernetPath(sys.ID),
		Name:      ethernetCollectionName,
		Members:   members,
		Count:     len(members),
	})
}

func (s *Server) handleEthernetInterface(w http.ResponseWriter, r *http.Request) {
	sys, ok := s.system(w, r)
	if !ok {
		return
	}
	for _, nic := range sys.Interfaces {
		if nic.ID != r.PathValue("nic") {
			continue
		}
		addrs := []ipv4Address{}
		if nic.IPv4 != "" {
			addrs = append(addrs, ipv4Address{Address: nic.IPv4, AddressOrigin: dhcpAddressOrigin})
		}
		writeJSON(w, http.StatusOK, ethernetInterface{
			ODataType:           typeEthernetInterface,
			ODataID:             ethernetPath(sys.ID) + "/" + nic.ID,
			ID:                  nic.ID,
			Name:                nic.ID,
			MACAddress:          nic.MAC,
			PermanentMACAddress: nic.MAC,
			InterfaceEnabled:    true,
			IPv4Addresses:       addrs,
			Status:              statusEnabledOK,
		})
		return
	}
	writeError(w, http.StatusNotFound, errorCodeNotFound, "no such interface: "+r.PathValue("nic"))
}
