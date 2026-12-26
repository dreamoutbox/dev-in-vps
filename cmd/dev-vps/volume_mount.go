package main

import (
	"context"
	"fmt"
	"time"

	"github.com/dreamoutbox/dev-in-vps/pkg/types"
	"github.com/dreamoutbox/dev-in-vps/pkg/volume"
	"github.com/spf13/cobra"
)

// newVolumeMountCmd constructs the 'dev-vps volume mount [volume] [server]' subcommand.
//
// Returns:
//   - *cobra.Command: command that formats (if empty) and mounts an attached volume over SSH.
//
// Example:
//
//	volCmd.AddCommand(newVolumeMountCmd())
func newVolumeMountCmd() *cobra.Command {
	var rawFS string

	mountCmd := &cobra.Command{
		Use:   "mount [volume] [server]",
		Short: "Format (if empty) and mount an attached block storage volume",
		Long:  `Runs the idempotent remote mount script over SSH for a volume already attached to a server.`,
		Args:  cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			volArg := ""
			srvArg := ""
			if len(args) > 0 {
				volArg = args[0]
			}
			if len(args) > 1 {
				srvArg = args[1]
			}
			return runVolumeMount(cmd, volArg, srvArg, rawFS, cmd.Flags().Changed("fs"))
		},
	}

	mountCmd.Flags().StringVar(&rawFS, "fs", types.VolumeFSExt4.String(), "filesystem type if volume is unformatted: ext4 or xfs")

	return mountCmd
}

func runVolumeMount(
	cmd *cobra.Command,
	volArg string,
	srvArg string,
	rawFS string,
	fsChanged bool,
) error {
	fs, err := types.ParseVolumeFilesystem(rawFS)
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

	srv, err := resolveAttachedServerTarget(ctx, prov, vol, srvArg)
	if err != nil {
		return err
	}

	effectiveFS := resolveEffectiveFilesystem(cmd, vol, fs, fsChanged)
	mounter := volumeMounterFactory()
	if err := mounter.Mount(ctx, buildVolumeSSHTarget(srv.IPAddress), vol.Name, effectiveFS); err != nil {
		return fmt.Errorf("failed to mount volume %q on %q: %w", vol.Name, srv.Name, err)
	}

	cmd.Printf("Mounted volume %s at %s.\n", vol.Name, volume.MountPoint(vol.Name))
	return nil
}
