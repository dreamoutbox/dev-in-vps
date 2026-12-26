package main

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/dreamoutbox/dev-in-vps/pkg/types"
	"github.com/dreamoutbox/dev-in-vps/pkg/volume"
	"github.com/spf13/cobra"
)

// newVolumeAttachCmd constructs the 'dev-vps volume attach [volume] [server]' subcommand.
//
// Returns:
//   - *cobra.Command: command that attaches a volume to a server and optionally mounts it.
//
// Example:
//
//	volCmd.AddCommand(newVolumeAttachCmd())
func newVolumeAttachCmd() *cobra.Command {
	var (
		rawMount string
		rawFS    string
	)

	attachCmd := &cobra.Command{
		Use:   "attach [volume] [server]",
		Short: "Attach a block storage volume to a dev VPS server",
		Long: `Attaches a volume to a server in the same region.
In auto mode, runs the idempotent mount script over SSH after attaching.
In manual mode, prints the device path and manual setup commands.`,
		Args: cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			volArg := ""
			srvArg := ""
			if len(args) > 0 {
				volArg = args[0]
			}
			if len(args) > 1 {
				srvArg = args[1]
			}
			return runVolumeAttach(cmd, volArg, srvArg, rawMount, rawFS, cmd.Flags().Changed("fs"))
		},
	}

	attachCmd.Flags().StringVar(&rawMount, "mount", types.VolumeMountAuto.String(), "mount mode: auto or manual")
	attachCmd.Flags().StringVar(&rawFS, "fs", types.VolumeFSExt4.String(), "filesystem type for auto mode: ext4 or xfs")

	return attachCmd
}

func runVolumeAttach(
	cmd *cobra.Command,
	volArg string,
	srvArg string,
	rawMount string,
	rawFS string,
	fsChanged bool,
) error {
	mountMode, fs, err := parseMountAndFSFlags(rawMount, rawFS, fsChanged)
	if err != nil {
		return err
	}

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

	srv, err := resolveServerTarget(ctx, prov, srvArg)
	if err != nil {
		return err
	}

	if vol.Region != srv.Region {
		return fmt.Errorf("region mismatch: volume %q is in region %q, server %q is in region %q", vol.Name, vol.Region, srv.Name, srv.Region)
	}

	if len(vol.DropletIDs) > 0 {
		if slices.Contains(vol.DropletIDs, srv.ID) {
			cmd.Printf("Volume %s is already attached to %s.\n", vol.Name, srv.Name)
			return nil
		}
		return fmt.Errorf("volume %q is already attached to another server (%s); detach it first", vol.Name, vol.DropletIDs[0])
	}

	if err := prov.AttachVolume(ctx, vol.ID, srv.ID); err != nil {
		return fmt.Errorf("failed to attach volume %q to %q: %w", vol.Name, srv.Name, err)
	}
	syncStateVolumeAttached(srv.ID, vol.ID)
	cmd.Printf("Attached volume %s to %s.\n", vol.Name, srv.Name)

	if mountMode == types.VolumeMountManual {
		cmd.Println(volume.ManualInstructions(vol.Name, fs))
		return nil
	}

	effectiveFS := resolveEffectiveFilesystem(cmd, vol, fs, fsChanged)
	mounter := volumeMounterFactory()
	if mountErr := mounter.Mount(ctx, buildVolumeSSHTarget(srv.IPAddress), vol.Name, effectiveFS); mountErr != nil {
		cmd.PrintErrf("Warning: volume %s attached, but automatic mount failed: %v\n", vol.Name, mountErr)
		cmd.PrintErrf("Retry with: dev-vps volume mount %s %s\n", vol.Name, srv.Name)
		return nil
	}

	cmd.Printf("Mounted volume %s at %s.\n", vol.Name, volume.MountPoint(vol.Name))
	return nil
}
