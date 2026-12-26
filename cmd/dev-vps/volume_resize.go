package main

import (
	"context"
	"fmt"
	"time"

	"github.com/dreamoutbox/dev-in-vps/pkg/provider"
	"github.com/dreamoutbox/dev-in-vps/pkg/types"
	"github.com/dreamoutbox/dev-in-vps/pkg/ui"
	"github.com/dreamoutbox/dev-in-vps/pkg/volume"
	"github.com/spf13/cobra"
)

// newVolumeResizeCmd constructs the 'dev-vps volume resize [volume]' subcommand.
//
// Returns:
//   - *cobra.Command: command that grows a block storage volume.
//
// Example:
//
//	volCmd.AddCommand(newVolumeResizeCmd())
func newVolumeResizeCmd() *cobra.Command {
	var newSizeGB int

	resizeCmd := &cobra.Command{
		Use:   "resize [volume]",
		Short: "Grow a block storage volume",
		Long:  `Expands a block storage volume to a larger size in GB. Volumes can only grow, never shrink.`,
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			volArg := ""
			if len(args) > 0 {
				volArg = args[0]
			}
			return runVolumeResize(cmd, volArg, newSizeGB, cmd.Flags().Changed("size"))
		},
	}

	resizeCmd.Flags().IntVar(&newSizeGB, "size", 0, "new volume size in GB (must be greater than current size)")

	return resizeCmd
}

func runVolumeResize(cmd *cobra.Command, volArg string, newSizeGB int, sizeChanged bool) error {
	_, prov, err := loadVolumeProvider()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Minute)
	defer cancel()

	vol, err := resolveVolumeTarget(ctx, prov, volArg)
	if err != nil {
		return err
	}

	targetSize := newSizeGB
	if !sizeChanged {
		if !ui.IsInteractive() {
			return fmt.Errorf("--size is required in non-interactive mode")
		}
		targetSize, err = ui.PromptVolumeSizeGB(
			fmt.Sprintf("New volume size in GB (current: %d GB)", vol.SizeGB),
			vol.SizeGB+defaultVolumeSizeGB,
		)
		if err != nil {
			return err
		}
	}

	if err := provider.ValidateVolumeSizeGB(targetSize); err != nil {
		return err
	}
	if targetSize <= vol.SizeGB {
		return fmt.Errorf("volume %q can only grow: requested %d GB must be greater than current %d GB", vol.Name, targetSize, vol.SizeGB)
	}

	if err := prov.ResizeVolume(ctx, vol.ID, targetSize); err != nil {
		return fmt.Errorf("failed to resize volume %q: %w", vol.Name, err)
	}

	cmd.Printf("Resized volume %s from %d GB to %d GB.\n", vol.Name, vol.SizeGB, targetSize)
	printResizeFilesystemHint(cmd, vol)
	return nil
}

func printResizeFilesystemHint(cmd *cobra.Command, vol *provider.VolumeInfo) {
	device := volume.DevicePath(vol.Name)
	mountPoint := volume.MountPoint(vol.Name)

	switch types.VolumeFilesystem(vol.FilesystemType) {
	case types.VolumeFSExt4:
		cmd.Printf("To grow the ext4 filesystem on the server, run:\n  sudo resize2fs %s\n", device)
	case types.VolumeFSXFS:
		cmd.Printf("To grow the xfs filesystem on the server, run:\n  sudo xfs_growfs %s\n", mountPoint)
	default:
		cmd.Printf("To grow the filesystem on the server, run:\n  sudo resize2fs %s        # ext4\n  sudo xfs_growfs %s   # xfs\n", device, mountPoint)
	}
}
