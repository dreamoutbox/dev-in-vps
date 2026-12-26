package provider

import (
	"errors"
	"fmt"
	"time"

	"github.com/dreamoutbox/dev-in-vps/pkg/types"
)

const (
	// MinVolumeSizeGB is the minimum allowed block storage volume size in gigabytes.
	MinVolumeSizeGB = 1
	// MaxVolumeSizeGB is the maximum allowed block storage volume size in gigabytes.
	MaxVolumeSizeGB = 16000
)

// ErrVolumeNotFound is returned when a requested block storage volume cannot be found.
var ErrVolumeNotFound = errors.New("volume not found")

// ErrVolumeAttached is returned when an operation cannot proceed because the volume
// is still attached to a server (e.g. HTTP 409 on delete).
var ErrVolumeAttached = errors.New("volume is still attached")

// VolumeInfo represents metadata for a cloud block storage volume.
type VolumeInfo struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Region         string    `json:"region"`
	SizeGB         int       `json:"size_gb"`
	DropletIDs     []string  `json:"droplet_ids,omitempty"`
	FilesystemType string    `json:"filesystem_type,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// CreateVolumeRequest holds the parameters needed to create a block storage volume.
// An empty FilesystemType creates an unformatted volume.
type CreateVolumeRequest struct {
	Name           string                 `json:"name"`
	Region         string                 `json:"region"`
	SizeGB         int                    `json:"size_gb"`
	FilesystemType types.VolumeFilesystem `json:"filesystem_type,omitempty"`
}

// ValidateVolumeSizeGB checks that sizeGB is within the allowed range [MinVolumeSizeGB, MaxVolumeSizeGB].
//
// Input args:
//   - sizeGB: requested volume size in gigabytes.
//
// Returns:
//   - error: non-nil if sizeGB is outside the supported bounds.
//
// Example:
//
//	if err := provider.ValidateVolumeSizeGB(25); err != nil {
//	    return err
//	}
func ValidateVolumeSizeGB(sizeGB int) error {
	if sizeGB < MinVolumeSizeGB || sizeGB > MaxVolumeSizeGB {
		return fmt.Errorf("volume size %d GB out of range: must be between %d and %d GB", sizeGB, MinVolumeSizeGB, MaxVolumeSizeGB)
	}
	return nil
}
