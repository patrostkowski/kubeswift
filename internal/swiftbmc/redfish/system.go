package redfish

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/stmcginnis/gofish/schemas"
)

// supportedResetTypes are the ComputerSystem.Reset types the service takes.
var supportedResetTypes = []schemas.ResetType{
	schemas.OnResetType,
	schemas.ForceOnResetType,
	schemas.ForceOffResetType,
	schemas.GracefulShutdownResetType,
	schemas.GracefulRestartResetType,
	schemas.ForceRestartResetType,
	schemas.PowerCycleResetType,
	schemas.PushPowerButtonResetType,
}

// bootTargets are the boot source override targets the service takes.
var bootTargets = []schemas.BootSource{schemas.NoneBootSource, schemas.PxeBootSource, schemas.HddBootSource}

var bootEnabledValues = []schemas.BootSourceOverrideEnabled{
	schemas.DisabledBootSourceOverrideEnabled,
	schemas.OnceBootSourceOverrideEnabled,
	schemas.ContinuousBootSourceOverrideEnabled,
}

func systemPath(id string) string { return pathSystems + "/" + id }

func (s *Server) handleSystems(w http.ResponseWriter, r *http.Request) {
	sys, err := s.Backend.System(r.Context())
	if err != nil {
		s.Log.Error(err, "reading the guest")
		writeError(w, http.StatusInternalServerError, errorCodeGeneral, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, collection{
		ODataType: typeSystemCollection,
		ODataID:   pathSystems,
		Name:      systemCollectionName,
		Members:   []odataLink{{ID: systemPath(sys.ID)}},
		Count:     1,
	})
}

func (s *Server) handleSystem(w http.ResponseWriter, r *http.Request) {
	sys, ok := s.system(w, r)
	if !ok {
		return
	}
	path := systemPath(sys.ID)
	writeJSON(w, http.StatusOK, computerSystem{
		ODataType:    typeComputerSystem,
		ODataID:      path,
		ID:           sys.ID,
		Name:         sys.ID,
		UUID:         sys.UUID,
		Manufacturer: systemManufacturer,
		Model:        systemModel,
		SerialNumber: sys.UUID,
		SystemType:   schemas.VirtualSystemType,
		PowerState:   sys.PowerState,
		Status:       statusEnabledOK,
		Boot: schemas.Boot{
			BootSourceOverrideTarget:                sys.BootOverride.Target,
			BootSourceOverrideEnabled:               sys.BootOverride.Enabled,
			BootSourceOverrideMode:                  schemas.UEFIBootSourceOverrideMode,
			AllowableBootSourceOverrideTargetValues: bootTargets,
		},
		EthernetInterfaces: odataLink{ID: path + "/" + segmentEthernet},
		Actions: systemActions{Reset: resetAction{
			Target:          path + "/" + segmentResetAction,
			AllowableValues: supportedResetTypes,
		}},
		Links: systemLinks{ManagedBy: []odataLink{{ID: pathManagers + "/" + managerID}}},
	})
}

func (s *Server) handleReset(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.system(w, r); !ok {
		return
	}
	var req resetRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if !slices.Contains(supportedResetTypes, req.ResetType) {
		writeError(w, http.StatusBadRequest, errorCodeUnsupported,
			fmt.Sprintf("ResetType %q is not supported; supported: %v", req.ResetType, supportedResetTypes))
		return
	}
	if err := s.Backend.Reset(r.Context(), req.ResetType); err != nil {
		s.writeBackendError(w, err)
		return
	}
	s.Log.Info("reset", "type", req.ResetType)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePatchSystem(w http.ResponseWriter, r *http.Request) {
	sys, ok := s.system(w, r)
	if !ok {
		return
	}
	var req systemPatch
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Boot == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	override, msg := mergeBootOverride(sys.BootOverride, req.Boot)
	if msg != "" {
		writeError(w, http.StatusBadRequest, errorCodeBadValue, msg)
		return
	}
	if err := s.Backend.SetBootOverride(r.Context(), override); err != nil {
		s.writeBackendError(w, err)
		return
	}
	s.Log.Info("boot override", "target", override.Target, "enabled", override.Enabled)
	w.WriteHeader(http.StatusNoContent)
}

// mergeBootOverride applies the set fields of a PATCH to the current override.
// It returns a message when a value is not one the service takes.
func mergeBootOverride(current BootOverride, patch *schemas.Boot) (BootOverride, string) {
	next := current
	if patch.BootSourceOverrideTarget != "" {
		if !slices.Contains(bootTargets, patch.BootSourceOverrideTarget) {
			return next, fmt.Sprintf("BootSourceOverrideTarget %q is not supported; supported: %v",
				patch.BootSourceOverrideTarget, bootTargets)
		}
		next.Target = patch.BootSourceOverrideTarget
		// A target set alone is a one-shot override, as most BMCs treat it.
		if patch.BootSourceOverrideEnabled == "" && current.Enabled == schemas.DisabledBootSourceOverrideEnabled {
			next.Enabled = schemas.OnceBootSourceOverrideEnabled
		}
	}
	if patch.BootSourceOverrideEnabled != "" {
		if !slices.Contains(bootEnabledValues, patch.BootSourceOverrideEnabled) {
			return next, fmt.Sprintf("BootSourceOverrideEnabled %q is not supported; supported: %v",
				patch.BootSourceOverrideEnabled, bootEnabledValues)
		}
		next.Enabled = patch.BootSourceOverrideEnabled
	}
	if patch.BootSourceOverrideMode != "" && patch.BootSourceOverrideMode != schemas.UEFIBootSourceOverrideMode {
		return next, fmt.Sprintf("BootSourceOverrideMode %q is not supported; the guest boots UEFI", patch.BootSourceOverrideMode)
	}
	if next.Enabled == schemas.DisabledBootSourceOverrideEnabled || next.Target == schemas.NoneBootSource {
		next = BootOverride{Target: schemas.NoneBootSource, Enabled: schemas.DisabledBootSourceOverrideEnabled}
	}
	return next, ""
}
