package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/dreamoutbox/dev-in-vps/pkg/config"
	"github.com/dreamoutbox/dev-in-vps/pkg/provider"
	"github.com/dreamoutbox/dev-in-vps/pkg/ui"
	"github.com/spf13/cobra"
)

type destroyOptions struct {
	force         bool
	deleteVolumes bool
}

// newDestroyCmd constructs the 'dev-vps destroy' command.
func newDestroyCmd() *cobra.Command {
	opts := &destroyOptions{}

	destroyCmd := &cobra.Command{
		Use:     "destroy [name-or-id]",
		Aliases: []string{"rm", "delete"},
		Short:   "Terminate and delete a dev VPS server",
		Long: `Permanently deletes the specified cloud VPS instance using the provider API
and removes its record from local tracking in ~/.dev-vps/state.json.
Attached block storage volumes are preserved by default unless --delete-volumes is passed.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDestroyServer(cmd, args, opts)
		},
	}

	destroyCmd.Flags().BoolVarP(&opts.force, "force", "y", false, "skip interactive confirmation prompt")
	destroyCmd.Flags().BoolVar(&opts.deleteVolumes, "delete-volumes", false, "delete block storage volumes attached to the server")

	return destroyCmd
}

// runDestroyServer handles server resolution, confirmation, deletion, optional volume
// cleanup, and local state removal.
func runDestroyServer(cmd *cobra.Command, args []string, opts *destroyOptions) error {
	ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Minute)
	defer cancel()

	cfg, err := config.LoadConfig(customBaseDir)
	if err != nil {
		return fmt.Errorf("failed to load configuration: %w", err)
	}

	st, err := config.LoadState(customBaseDir)
	if err != nil {
		return fmt.Errorf("failed to load state: %w", err)
	}

	targetName, targetID, stateVolumeIDs, err := resolveDestroyTarget(args, st)
	if err != nil {
		return err
	}

	// Refuse non-interactive destructive runs before contacting the provider.
	if !opts.force && !ui.IsInteractive() {
		return fmt.Errorf("confirmation required to destroy %s; pass --force or -y in non-interactive environments", targetName)
	}

	prov, err := providerFactory(cfg)
	if err != nil {
		return err
	}

	// Resolve attached volumes before DeleteServer so provider DropletIDs are still populated.
	attachedVolumes := resolveServerAttachedVolumes(ctx, cmd, prov, targetID, stateVolumeIDs)

	if !opts.force {
		confirmed, confirmErr := ui.PromptSimpleConfirm(buildDestroyConfirmMessage(targetName, targetID, opts.deleteVolumes, attachedVolumes))
		if confirmErr != nil {
			return confirmErr
		}
		if !confirmed {
			cmd.Println("Server destruction cancelled.")
			return nil
		}
	}

	cmd.Printf("Destroying server %s (ID: %s) on %s...\n", targetName, targetID, prov.Type())

	// Delete the managed firewall before deleting the droplet because ListByDroplet
	// cannot find the firewall once the droplet is gone.
	if fwErr := prov.DeleteFirewall(ctx, targetID); fwErr != nil {
		cmd.PrintErrf("Warning: failed to delete firewall for server %s: %v\n", targetName, fwErr)
	}

	if err := prov.DeleteServer(ctx, targetID); err != nil {
		return fmt.Errorf("failed to destroy server %s: %w", targetID, err)
	}

	handleDestroyedServerVolumes(ctx, cmd, prov, attachedVolumes, opts.deleteVolumes)

	// Clean up local state
	st.RemoveServer(targetName)
	st.RemoveServer(targetID)
	if err := config.SaveState(customBaseDir, st); err != nil {
		return fmt.Errorf("failed to update state after deletion: %w", err)
	}

	cmd.Printf("Server %s successfully destroyed and removed from state.\n", targetName)
	return nil
}

func resolveDestroyTarget(args []string, st *config.State) (string, string, []string, error) {
	if len(args) > 0 {
		targetInput := args[0]
		if rec, found := st.GetServer(targetInput); found {
			return rec.Name, rec.ID, slices.Clone(rec.VolumeIDs), nil
		}
		return targetInput, targetInput, nil, nil
	}

	servers := st.ListServers()
	if len(servers) == 0 {
		return "", "", nil, fmt.Errorf("no active dev servers found to destroy")
	}
	if len(servers) == 1 {
		return servers[0].Name, servers[0].ID, slices.Clone(servers[0].VolumeIDs), nil
	}

	chosenName, pickErr := ui.SelectServer(servers)
	if pickErr != nil {
		return "", "", nil, pickErr
	}
	rec, _ := st.GetServer(chosenName)
	return rec.Name, rec.ID, slices.Clone(rec.VolumeIDs), nil
}

// resolveServerAttachedVolumes performs a best-effort lookup of volumes attached to
// serverID by combining provider ListVolumes results with volume IDs recorded in state.
func resolveServerAttachedVolumes(
	ctx context.Context,
	cmd *cobra.Command,
	prov provider.Provider,
	serverID string,
	stateVolumeIDs []string,
) []provider.VolumeInfo {
	byID := make(map[string]provider.VolumeInfo)
	volumes, err := prov.ListVolumes(ctx)
	if err != nil {
		cmd.PrintErrf("Warning: failed to list volumes for server %s: %v\n", serverID, err)
	} else {
		for _, v := range volumes {
			byID[v.ID] = v
		}
	}

	seen := make(map[string]bool)
	var attached []provider.VolumeInfo

	for _, v := range volumes {
		if slices.Contains(v.DropletIDs, serverID) && !seen[v.ID] {
			seen[v.ID] = true
			attached = append(attached, v)
		}
	}

	for _, id := range stateVolumeIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		if v, ok := byID[id]; ok {
			attached = append(attached, v)
		} else {
			attached = append(attached, provider.VolumeInfo{ID: id})
		}
	}

	return attached
}

func buildDestroyConfirmMessage(targetName string, targetID string, deleteVolumes bool, volumes []provider.VolumeInfo) string {
	base := fmt.Sprintf("Are you sure you want to destroy server %s (ID: %s)?", targetName, targetID)
	if !deleteVolumes || len(volumes) == 0 {
		return base
	}
	return fmt.Sprintf("%s\nThis will also DELETE attached volumes: %s", base, formatVolumeLabels(volumes))
}

func handleDestroyedServerVolumes(
	ctx context.Context,
	cmd *cobra.Command,
	prov provider.Provider,
	volumes []provider.VolumeInfo,
	deleteVolumes bool,
) {
	if len(volumes) == 0 {
		return
	}

	if !deleteVolumes {
		cmd.Printf("Preserved attached volumes: %s\n", formatVolumeLabels(volumes))
		cmd.Printf("Delete them with 'dev-vps volume delete <name>' or pass --delete-volumes to 'dev-vps destroy'.\n")
		return
	}

	for _, vol := range volumes {
		label := formatVolumeLabel(vol)
		if err := prov.DeleteVolume(ctx, vol.ID); err != nil {
			cmd.PrintErrf("Warning: failed to delete volume %s: %v\n", label, err)
			continue
		}
		cmd.Printf("Deleted volume %s.\n", label)
	}
}

func formatVolumeLabel(vol provider.VolumeInfo) string {
	if vol.Name != "" {
		return fmt.Sprintf("%s (ID: %s)", vol.Name, vol.ID)
	}
	return vol.ID
}

func formatVolumeLabels(volumes []provider.VolumeInfo) string {
	labels := make([]string, len(volumes))
	for i, vol := range volumes {
		labels[i] = formatVolumeLabel(vol)
	}
	return strings.Join(labels, ", ")
}
