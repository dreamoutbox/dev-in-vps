package types

import (
	"fmt"
	"strings"
)

// VolumeFilesystem represents a closed set of supported filesystems for block storage volumes.
type VolumeFilesystem string

const (
	// VolumeFSExt4 identifies the ext4 filesystem.
	VolumeFSExt4 VolumeFilesystem = "ext4"
	// VolumeFSXFS identifies the XFS filesystem.
	VolumeFSXFS VolumeFilesystem = "xfs"
)

// String returns the string representation of VolumeFilesystem.
//
// Example:
//
//	fs := types.VolumeFSExt4.String()
func (f VolumeFilesystem) String() string {
	return string(f)
}

// IsValid reports whether the volume filesystem is supported.
//
// Example:
//
//	if !fs.IsValid() {
//	    return fmt.Errorf("unsupported filesystem")
//	}
func (f VolumeFilesystem) IsValid() bool {
	switch f {
	case VolumeFSExt4, VolumeFSXFS:
		return true
	default:
		return false
	}
}

// ParseVolumeFilesystem validates and returns a VolumeFilesystem from a raw input string.
// Matching is case-insensitive and returns the canonical lowercase enum value.
//
// Input args:
//   - raw: string representation of the filesystem type (e.g. "ext4", "XFS").
//
// Returns:
//   - VolumeFilesystem: the parsed enum value.
//   - error: non-nil if the filesystem type is unknown.
//
// Example:
//
//	fs, err := types.ParseVolumeFilesystem("EXT4")
func ParseVolumeFilesystem(raw string) (VolumeFilesystem, error) {
	fs := VolumeFilesystem(strings.ToLower(raw))
	if !fs.IsValid() {
		return "", fmt.Errorf("unknown volume filesystem: %q", raw)
	}
	return fs, nil
}
