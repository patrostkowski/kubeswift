package redfish

import (
	"context"
	"errors"

	"github.com/stmcginnis/gofish/schemas"
)

// ErrUnsupportedReset is returned by a Backend for a reset type it cannot do.
var ErrUnsupportedReset = errors.New("reset type not supported")

// System is what the Redfish service shows of the guest.
type System struct {
	// ID is the system's Redfish Id: the guest's name.
	ID           string
	UUID         string
	PowerState   schemas.PowerState
	BootOverride BootOverride
	Interfaces   []Interface
}

// BootOverride is the system's boot source override.
type BootOverride struct {
	Target  schemas.BootSource
	Enabled schemas.BootSourceOverrideEnabled
}

// Interface is one guest NIC.
type Interface struct {
	ID  string
	MAC string
	// IPv4 is the address the guest got, or "" when unknown.
	IPv4 string
}

// Backend acts on the guest behind the Redfish service.
type Backend interface {
	System(ctx context.Context) (*System, error)
	Reset(ctx context.Context, resetType schemas.ResetType) error
	SetBootOverride(ctx context.Context, override BootOverride) error
}

// Authenticator checks Basic auth credentials.
type Authenticator func(username, password string) bool
