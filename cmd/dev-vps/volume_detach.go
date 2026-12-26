package main

import (
	"context"
	"fmt"
	"time"

	"github.com/dreamoutbox/dev-in-vps/pkg/ui"
	"github.com/spf13/cobra"
)

// newVolumeDetachCmd constructs the 'dev-vps volume detach [volume] [server]' subcommand.
//
// Returns:
//   - *cobra.Command: command that unmounts and detaches a block storage volume from a server.
//
// Example:
//
//	volCmd.AddCommand(newVolumeDetachCmd())
func newVolumeDetachCmd() *cobra.Command {
	var force bool

	detachCmd := &cobra.Command{
		Use:   "detach [volume] [server]",
		Short: "Unmount and detach a block storage volume from a server",
		Long: `Attempts to unmount the volume over SSH and remove its /etc/fstab entry before
detaching it via the provider API. Pass --force/-y to detach even if unmounting fails.`,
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
			return runVolumeDetach(cmd, volArg, srvArg, force)
		},
	}

	detachCmd.Flags().BoolVarP(&force, "force", "y", false, "detach without confirmation if unmounting fails")

	return detachCmd
}

func runVolumeDetach(cmd *cobra.Command, volArg string, srvArg string, force bool) error {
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

	if srv.IPAddress != "" {
		mounter := volumeMounterFactory()
		if unmountErr := mounter.Unmount(ctx, buildVolumeSSHTarget(srv.IPAddress), vol.Name); unmountErr != nil {
			cmd.PrintErrf("Warning: failed to unmount volume %s from %s: %v\n", vol.Name, srv.Name, unmountErr)
			if !force {
				if !ui.IsInteractive() {
					return fmt.Errorf("unmount failed; pass --force or -y to detach anyway")
				}
				confirmed, confirmErr := ui.PromptSimpleConfirm("Unmount failed; detach volume anyway?")
				if confirmErr != nil {
					return confirmErr
				}
				if !confirmed {
					cmd.Println("Volume detach cancelled.")
					return nil
				}
			}
		}
	}

	if err := prov.DetachVolume(ctx, vol.ID, srv.ID); err != nil {
		return fmt.Errorf("failed to detach volume %q from %q: %w", vol.Name, srv.Name, err)
	}
	syncStateVolumeDetached(srv.ID, vol.ID)
	cmd.Printf("Detached volume %s from %s.\n", vol.Name, srv.Name)
	return nil
}
