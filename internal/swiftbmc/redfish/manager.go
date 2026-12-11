package redfish

import (
	"net/http"

	"github.com/stmcginnis/gofish/schemas"
)

func managerPath() string { return pathManagers + "/" + managerID }

func (s *Server) handleManagers(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, collection{
		ODataType: typeManagerCollection,
		ODataID:   pathManagers,
		Name:      managerCollectionName,
		Members:   []odataLink{{ID: managerPath()}},
		Count:     1,
	})
}

func (s *Server) handleManager(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("id") != managerID {
		writeError(w, http.StatusNotFound, errorCodeNotFound, "no such manager: "+r.PathValue("id"))
		return
	}
	sys, err := s.Backend.System(r.Context())
	if err != nil {
		s.Log.Error(err, "reading the guest")
		writeError(w, http.StatusInternalServerError, errorCodeGeneral, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, manager{
		ODataType:   typeManager,
		ODataID:     managerPath(),
		ID:          managerID,
		Name:        managerName,
		Model:       managerModel,
		ManagerType: schemas.BMCManagerType,
		Status:      statusEnabledOK,
		Links:       managerLinks{ManagerForServers: []odataLink{{ID: systemPath(sys.ID)}}},
	})
}
