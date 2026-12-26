package volume

import (
	"fmt"

	"github.com/dreamoutbox/dev-in-vps/pkg/types"
)

// ManualInstructions builds shell commands for manually formatting, mounting,
// and persisting a DigitalOcean block storage volume in /etc/fstab.
// An empty fs defaults to ext4.
//
// Input args:
//   - volumeName: name of the attached block storage volume.
//   - fs: target filesystem type (defaults to types.VolumeFSExt4 when empty).
//
// Returns:
//   - string: human-readable instructions containing the device path, mount point, and shell commands.
//
// Example:
//
//	hint := volume.ManualInstructions("dev-data", types.VolumeFSExt4)
func ManualInstructions(volumeName string, fs types.VolumeFilesystem) string {
	targetFS := fs
	if targetFS == "" {
		targetFS = types.VolumeFSExt4
	}

	device := DevicePath(volumeName)
	mountPoint := MountPoint(volumeName)

	mkfsCmd := fmt.Sprintf("mkfs.ext4 -F %s", device)
	if targetFS == types.VolumeFSXFS {
		mkfsCmd = fmt.Sprintf("mkfs.xfs -f %s", device)
	}

	return fmt.Sprintf(`Device path: %s
Mount point: %s

# 1. Format the volume (skip if it already contains a filesystem):
sudo %s

# 2. Create the mount point and mount the volume:
sudo mkdir -p %s
sudo mount -o discard,defaults,noatime %s %s

# 3. Persist the mount across reboots in /etc/fstab:
echo '%s %s %s defaults,nofail,discard 0 0' | sudo tee -a /etc/fstab`,
		device,
		mountPoint,
		mkfsCmd,
		mountPoint,
		device, mountPoint,
		device, mountPoint, targetFS.String(),
	)
}
