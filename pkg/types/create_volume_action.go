package types

import (
	"fmt"
	"strings"
)

// CreateVolumeAction represents the user's choice for handling block storage during server creation.
type CreateVolumeAction string

const (
	// CreateVolumeNone skips volume creation and attachment.
	CreateVolumeNone CreateVolumeAction = "none"
	// CreateVolumeNew creates a new volume and attaches it to the new server.
	CreateVolumeNew CreateVolumeAction = "new"
	// CreateVolumeExisting attaches an existing unattached volume in the same region.
	CreateVolumeExisting CreateVolumeAction = "existing"
)

// String returns the string representation of CreateVolumeAction.
//
// Example:
//
//	label := types.CreateVolumeNew.String()
func (a CreateVolumeAction) String() string {
	return string(a)
}

// IsValid reports whether the volume action is supported.
//
// Example:
//
//	if !action.IsValid() {
//	    return fmt.Errorf("unsupported volume action")
//	}
func (a CreateVolumeAction) IsValid() bool {
	switch a {
	case CreateVolumeNone, CreateVolumeNew, CreateVolumeExisting:
		return true
	default:
		return false
	}
}

// ParseCreateVolumeAction validates and returns a CreateVolumeAction from a raw input string.
// Matching is case-insensitive and returns the canonical lowercase enum value.
//
// Input args:
//   - raw: string representation of the action (e.g. "none", "NEW", "existing").
//
// Returns:
//   - CreateVolumeAction: the parsed enum value.
//   - error: non-nil if the action is unknown.
//
// Example:
//
//	action, err := types.ParseCreateVolumeAction("NEW")
func ParseCreateVolumeAction(raw string) (CreateVolumeAction, error) {
	action := CreateVolumeAction(strings.ToLower(raw))
	if !action.IsValid() {
		return "", fmt.Errorf("unknown create volume action: %q", raw)
	}
	return action, nil
}
