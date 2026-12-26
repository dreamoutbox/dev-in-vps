package volume

import (
	"strings"
	"testing"

	"github.com/dreamoutbox/dev-in-vps/pkg/types"
)

func TestManualInstructions(t *testing.T) {
	tests := []struct {
		name         string
		volumeName   string
		fs           types.VolumeFilesystem
		wantMkfs     string
		wantFstabFS  string
	}{
		{
			name:        "ext4",
			volumeName:  "dev-data",
			fs:          types.VolumeFSExt4,
			wantMkfs:    "mkfs.ext4 -F /dev/disk/by-id/scsi-0DO_Volume_dev-data",
			wantFstabFS: "ext4 defaults,nofail,discard 0 0",
		},
		{
			name:        "xfs",
			volumeName:  "app-cache",
			fs:          types.VolumeFSXFS,
			wantMkfs:    "mkfs.xfs -f /dev/disk/by-id/scsi-0DO_Volume_app-cache",
			wantFstabFS: "xfs defaults,nofail,discard 0 0",
		},
		{
			name:        "empty defaults to ext4",
			volumeName:  "fallback-vol",
			fs:          "",
			wantMkfs:    "mkfs.ext4 -F /dev/disk/by-id/scsi-0DO_Volume_fallback-vol",
			wantFstabFS: "ext4 defaults,nofail,discard 0 0",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ManualInstructions(tc.volumeName, tc.fs)
			dev := DevicePath(tc.volumeName)
			mnt := MountPoint(tc.volumeName)

			for _, want := range []string{
				dev,
				mnt,
				tc.wantMkfs,
				"mkdir -p " + mnt,
				"mount -o discard,defaults,noatime " + dev + " " + mnt,
				dev + " " + mnt + " " + tc.wantFstabFS,
			} {
				if !strings.Contains(got, want) {
					t.Errorf("ManualInstructions(%q, %q) missing %q\ngot:\n%s", tc.volumeName, tc.fs, want, got)
				}
			}
		})
	}
}
