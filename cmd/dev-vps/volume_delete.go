package main

import (
	"context"
	"fmt"
	"time"

	"github.com/dreamoutbox/dev-in-vps/pkg/ui"
	"github.com/spf13/cobra"
)

// newVolumeDeleteCmd constructs the 'dev-vps volume delete [volume]' subcommand.
//
// Returns:
//   - *cobra.Command: command that permanently deletes a detached block storage volume.
//
// Example:
//
//	volCmd.AddCommand(newVolumeDeleteCmd())
func newVolumeDeleteCmd() *cobra.Command {
	var force bool

	deleteCmd := &cobra.Command{
		Use:     "delete [volume]",
		Aliases: []string{"rm"},
		Short:   "Delete a detached block storage volume",
		Long:    `Permanently deletes a block storage volume. Refuses while attached to any server.`,
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			volArg := ""
			if len(args) > 0 {
				volArg = args[0]
			}
			return runVolumeDelete(cmd, volArg, force)
		},
	}

	deleteCmd.Flags().BoolVarP(&force, "force", "y", false, "skip interactive confirmation prompt")

	return deleteCmd
}

func runVolumeDelete(cmd *cobra.Command, volArg string, force bool) error {
	_, prov, err := loadVolumeProvider()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Minute)
	defer cancel()

	vol, err := resolveVolumeTarget(ctx, prov, volArg)
	if err != nil {
		return err
	}

	if len(vol.DropletIDs) > 0 {
		return fmt.Errorf("volume %q is currently attached; detach it first with 'dev-vps volume detach %s'", vol.Name, vol.Name)
	}

	if !force {
		if !ui.IsInteractive() {
			return fmt.Errorf("confirmation required to delete volume %q; pass --force or -y in non-interactive environments", vol.Name)
		}
		confirmed, confirmErr := ui.PromptSimpleConfirm(fmt.Sprintf("Are you sure you want to permanently delete volume %s (ID: %s, %d GB)?", vol.Name, vol.ID, vol.SizeGB))
		if confirmErr != nil {
			return confirmErr
		}
		if !confirmed {
			cmd.Println("Volume deletion cancelled.")
			return nil
		}
	}

	if err := prov.DeleteVolume(ctx, vol.ID); err != nil {
		return fmt.Errorf("failed to delete volume %q: %w", vol.Name, err)
	}

	cmd.Printf("Deleted volume %s (ID: %s).\n", vol.Name, vol.ID)
	return nil
}
