package types

import (
	"fmt"
	"strings"
)

// VolumeMountMode represents a closed set of modes for attaching and mounting block storage volumes.
type VolumeMountMode string

const (
	// VolumeMountAuto formats the volume if empty, mounts it, and persists it in /etc/fstab.
	VolumeMountAuto VolumeMountMode = "auto"
	// VolumeMountManual attaches the raw device so the user formats and mounts it manually.
	VolumeMountManual VolumeMountMode = "manual"
)

// String returns the string representation of VolumeMountMode.
//
// Example:
//
//	mode := types.VolumeMountAuto.String()
func (m VolumeMountMode) String() string {
	return string(m)
}

// IsValid reports whether the volume mount mode is supported.
//
// Example:
//
//	if !mode.IsValid() {
//	    return fmt.Errorf("unsupported volume mount mode")
//	}
func (m VolumeMountMode) IsValid() bool {
	switch m {
	case VolumeMountAuto, VolumeMountManual:
		return true
	default:
		return false
	}
}

// ParseVolumeMountMode validates and returns a VolumeMountMode from a raw input string.
// Matching is case-insensitive and returns the canonical lowercase enum value.
//
// Input args:
//   - raw: string representation of the mount mode (e.g. "auto", "MANUAL").
//
// Returns:
//   - VolumeMountMode: the parsed enum value.
//   - error: non-nil if the mount mode is unknown.
//
// Example:
//
//	mode, err := types.ParseVolumeMountMode("AUTO")
func ParseVolumeMountMode(raw string) (VolumeMountMode, error) {
	mode := VolumeMountMode(strings.ToLower(raw))
	if !mode.IsValid() {
		return "", fmt.Errorf("unknown volume mount mode: %q", raw)
	}
	return mode, nil
}
