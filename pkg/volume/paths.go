package volume

const (
	// devicePathPrefix is the DigitalOcean by-id path prefix for attached block volumes.
	devicePathPrefix = "/dev/disk/by-id/scsi-0DO_Volume_"
	// mountPointPrefix is the base directory where volumes are mounted on servers.
	mountPointPrefix = "/mnt/"
)

// DevicePath returns the expected Linux block device path for a DigitalOcean volume.
//
// Input args:
//   - volumeName: name of the block storage volume.
//
// Returns:
//   - string: device path under /dev/disk/by-id/.
//
// Example:
//
//	dev := volume.DevicePath("dev-data")
//	// "/dev/disk/by-id/scsi-0DO_Volume_dev-data"
func DevicePath(volumeName string) string {
	return devicePathPrefix + volumeName
}

// MountPoint returns the standard mount directory path for a block storage volume.
//
// Input args:
//   - volumeName: name of the block storage volume.
//
// Returns:
//   - string: mount point path under /mnt/.
//
// Example:
//
//	mnt := volume.MountPoint("dev-data")
//	// "/mnt/dev-data"
func MountPoint(volumeName string) string {
	return mountPointPrefix + volumeName
}
