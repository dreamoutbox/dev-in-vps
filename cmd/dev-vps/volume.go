package main

import (
	"context"
	"fmt"
	"slices"

	"github.com/dreamoutbox/dev-in-vps/pkg/config"
	"github.com/dreamoutbox/dev-in-vps/pkg/provider"
	"github.com/dreamoutbox/dev-in-vps/pkg/types"
	"github.com/dreamoutbox/dev-in-vps/pkg/ui"
	"github.com/dreamoutbox/dev-in-vps/pkg/volume"
	"github.com/spf13/cobra"
)

const (
	defaultVolumeSizeGB  = 10
	unformattedFSLabel   = "unformatted"
	volumeSSHDefaultUser = "root"
)

// volumeMounterFactory instantiates the remote volume mounter.
// It can be replaced in unit tests with a fake mounter.
var volumeMounterFactory = func() volume.Mounter { return volume.NewSSHMounter() }

// newVolumeCmd constructs the 'dev-vps volume' command group with all subcommands.
//
// Returns:
//   - *cobra.Command: parent command grouping block storage volume subcommands.
//
// Example:
//
//	rootCmd.AddCommand(newVolumeCmd())
func newVolumeCmd() *cobra.Command {
	volCmd := &cobra.Command{
		Use:     "volume",
		Aliases: []string{"vol", "volumes"},
		Short:   "Manage block storage volumes for dev VPS instances",
		Long:    `Create, list, attach, mount, detach, resize, and delete dev-vps block storage volumes.`,
	}

	volCmd.AddCommand(newVolumeCreateCmd())
	volCmd.AddCommand(newVolumeListCmd())
	volCmd.AddCommand(newVolumeAttachCmd())
	volCmd.AddCommand(newVolumeMountCmd())
	volCmd.AddCommand(newVolumeDetachCmd())
	volCmd.AddCommand(newVolumeResizeCmd())
	volCmd.AddCommand(newVolumeDeleteCmd())

	return volCmd
}

// loadVolumeProvider loads configuration and instantiates the cloud provider client.
func loadVolumeProvider() (*config.Config, provider.Provider, error) {
	cfg, err := config.LoadConfig(customBaseDir)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to load configuration: %w", err)
	}

	prov, err := providerFactory(cfg)
	if err != nil {
		return nil, nil, err
	}

	return cfg, prov, nil
}

// resolveVolumeTarget looks up a volume by arg when provided, or lists volumes and
// prompts the user to select one when arg is empty.
//
// Input args:
//   - ctx: execution context for provider calls.
//   - prov: cloud provider client.
//   - arg: optional volume name or ID.
//
// Returns:
//   - *provider.VolumeInfo: resolved volume metadata.
//   - error: non-nil if no volumes exist, lookup fails, or selection is cancelled.
//
// Example:
//
//	vol, err := resolveVolumeTarget(ctx, prov, "my-data")
func resolveVolumeTarget(ctx context.Context, prov provider.Provider, arg string) (*provider.VolumeInfo, error) {
	if arg != "" {
		vol, err := prov.GetVolume(ctx, arg)
		if err != nil {
			return nil, fmt.Errorf("failed to get volume %q: %w", arg, err)
		}
		return vol, nil
	}

	volumes, err := prov.ListVolumes(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list volumes: %w", err)
	}
	if len(volumes) == 0 {
		return nil, fmt.Errorf("no dev-vps volumes found; run 'dev-vps volume create' to create one")
	}

	selectedID, err := ui.SelectVolume(volumes)
	if err != nil {
		return nil, err
	}

	for i := range volumes {
		if volumes[i].ID == selectedID {
			vol := volumes[i]
			return &vol, nil
		}
	}

	return nil, fmt.Errorf("selected volume %q not found", selectedID)
}

// resolveServerInfo resolves a server name or ID to full ServerInfo including Region and IPAddress.
// It consults prov.ListServers (falling back to prov.GetServer) and enriches missing fields from local state.
//
// Input args:
//   - ctx: execution context for provider calls.
//   - prov: cloud provider client.
//   - nameOrID: server name or provider ID.
//
// Returns:
//   - *provider.ServerInfo: full server metadata.
//   - error: non-nil if the server cannot be found or the provider call fails.
//
// Example:
//
//	srv, err := resolveServerInfo(ctx, prov, "dev-box")
func resolveServerInfo(ctx context.Context, prov provider.Provider, nameOrID string) (*provider.ServerInfo, error) {
	st, stateErr := config.LoadState(customBaseDir)
	var localRec config.ServerRecord
	hasLocal := false
	if stateErr == nil {
		localRec, hasLocal = st.GetServer(nameOrID)
	}

	servers, listErr := prov.ListServers(ctx)
	if listErr == nil {
		for i := range servers {
			if servers[i].Name == nameOrID || servers[i].ID == nameOrID || (hasLocal && servers[i].ID == localRec.ID) {
				srv := servers[i]
				enrichServerFromState(&srv, st, stateErr)
				return &srv, nil
			}
		}
	}

	lookupID := nameOrID
	if hasLocal && localRec.ID != "" {
		lookupID = localRec.ID
	}

	srv, getErr := prov.GetServer(ctx, lookupID)
	if getErr == nil && srv != nil {
		copySrv := *srv
		enrichServerFromState(&copySrv, st, stateErr)
		return &copySrv, nil
	}

	if listErr != nil {
		return nil, fmt.Errorf("failed to look up server %q: %w", nameOrID, listErr)
	}
	if getErr != nil {
		return nil, fmt.Errorf("failed to look up server %q: %w", nameOrID, getErr)
	}
	return nil, fmt.Errorf("server %q not found", nameOrID)
}

func enrichServerFromState(srv *provider.ServerInfo, st *config.State, stateErr error) {
	if stateErr != nil || st == nil {
		return
	}
	rec, ok := st.GetServer(srv.ID)
	if !ok {
		rec, ok = st.GetServer(srv.Name)
	}
	if !ok {
		return
	}
	if srv.Name == "" {
		srv.Name = rec.Name
	}
	if srv.Region == "" {
		srv.Region = rec.Region
	}
	if srv.IPAddress == "" {
		srv.IPAddress = rec.IPAddress
	}
	if srv.PrivateIPAddress == "" {
		srv.PrivateIPAddress = rec.PrivateIPAddress
	}
}

// resolveServerTarget resolves a server by arg when provided, or lists servers and
// auto-picks when only one exists (prompting interactively otherwise).
//
// Input args:
//   - ctx: execution context for provider calls.
//   - prov: cloud provider client.
//   - arg: optional server name or ID.
//
// Returns:
//   - *provider.ServerInfo: resolved server metadata.
//   - error: non-nil if no servers exist, lookup fails, or selection is cancelled.
//
// Example:
//
//	srv, err := resolveServerTarget(ctx, prov, "")
func resolveServerTarget(ctx context.Context, prov provider.Provider, arg string) (*provider.ServerInfo, error) {
	if arg != "" {
		return resolveServerInfo(ctx, prov, arg)
	}

	servers, err := prov.ListServers(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list servers: %w", err)
	}
	if len(servers) == 0 {
		return nil, fmt.Errorf("no active dev servers found")
	}

	st, stateErr := config.LoadState(customBaseDir)
	if len(servers) == 1 {
		srv := servers[0]
		enrichServerFromState(&srv, st, stateErr)
		return &srv, nil
	}

	records := make([]config.ServerRecord, len(servers))
	for i := range servers {
		srv := servers[i]
		enrichServerFromState(&srv, st, stateErr)
		records[i] = ServerInfoToRecord(srv)
	}

	chosenName, err := ui.SelectServer(records)
	if err != nil {
		return nil, err
	}

	for i := range servers {
		if servers[i].Name == chosenName || servers[i].ID == chosenName {
			srv := servers[i]
			enrichServerFromState(&srv, st, stateErr)
			return &srv, nil
		}
	}

	return nil, fmt.Errorf("selected server %q not found", chosenName)
}

// resolveAttachedServerTarget resolves the server for mount/detach commands.
// When serverArg is empty, it auto-selects the single attached server, errors if
// unattached, or prompts interactively when attached to multiple servers.
func resolveAttachedServerTarget(ctx context.Context, prov provider.Provider, vol *provider.VolumeInfo, serverArg string) (*provider.ServerInfo, error) {
	if serverArg != "" {
		return resolveServerInfo(ctx, prov, serverArg)
	}

	if len(vol.DropletIDs) == 0 {
		return nil, fmt.Errorf("volume %q is not attached to any server", vol.Name)
	}
	if len(vol.DropletIDs) == 1 {
		return resolveServerInfo(ctx, prov, vol.DropletIDs[0])
	}

	if !ui.IsInteractive() {
		return nil, fmt.Errorf("volume %q is attached to multiple servers; specify the target server explicitly", vol.Name)
	}

	servers, err := prov.ListServers(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list servers: %w", err)
	}

	st, stateErr := config.LoadState(customBaseDir)
	var records []config.ServerRecord
	for i := range servers {
		if slices.Contains(vol.DropletIDs, servers[i].ID) {
			srv := servers[i]
			enrichServerFromState(&srv, st, stateErr)
			records = append(records, ServerInfoToRecord(srv))
		}
	}
	if len(records) == 0 {
		return nil, fmt.Errorf("could not resolve servers attached to volume %q", vol.Name)
	}

	chosenName, err := ui.SelectServer(records)
	if err != nil {
		return nil, err
	}
	return resolveServerInfo(ctx, prov, chosenName)
}

// buildVolumeSSHTarget builds the SSH connection parameters for remote volume mount/unmount scripts.
//
// Input args:
//   - ip: public IP address of the target server.
//
// Returns:
//   - volume.SSHTarget: populated SSH target using root and the configured private key path.
//
// Example:
//
//	target := buildVolumeSSHTarget(srv.IPAddress)
func buildVolumeSSHTarget(ip string) volume.SSHTarget {
	return volume.SSHTarget{
		Host:           ip,
		User:           volumeSSHDefaultUser,
		PrivateKeyPath: config.SSHPrivateKeyPath(customBaseDir),
	}
}

// syncStateVolumeAttached records volumeID on serverID in local state.
// Missing state files or server records are ignored so successful API operations do not fail.
//
// Input args:
//   - serverID: provider ID of the server.
//   - volumeID: provider ID of the attached volume.
//
// Example:
//
//	syncStateVolumeAttached(srv.ID, vol.ID)
func syncStateVolumeAttached(serverID string, volumeID string) {
	st, err := config.LoadState(customBaseDir)
	if err != nil {
		return
	}
	if !st.AddVolumeToServer(serverID, volumeID) {
		return
	}
	_ = config.SaveState(customBaseDir, st)
}

// syncStateVolumeDetached removes volumeID from serverID in local state.
// Missing state files or server records are ignored so successful API operations do not fail.
//
// Input args:
//   - serverID: provider ID of the server.
//   - volumeID: provider ID of the detached volume.
//
// Example:
//
//	syncStateVolumeDetached(srv.ID, vol.ID)
func syncStateVolumeDetached(serverID string, volumeID string) {
	st, err := config.LoadState(customBaseDir)
	if err != nil {
		return
	}
	if !st.RemoveVolumeFromServer(serverID, volumeID) {
		return
	}
	_ = config.SaveState(customBaseDir, st)
}

// parseMountAndFSFlags parses mount mode and filesystem flags and rejects explicitly
// passing --fs when --mount is set to manual.
//
// Input args:
//   - rawMount: raw value of --mount flag.
//   - rawFS: raw value of --fs flag.
//   - fsChanged: true if the user explicitly passed --fs.
//
// Returns:
//   - types.VolumeMountMode: parsed mount mode.
//   - types.VolumeFilesystem: parsed filesystem type.
//   - error: non-nil if either enum is invalid or --fs is used with manual mode.
//
// Example:
//
//	mode, fs, err := parseMountAndFSFlags("auto", "ext4", false)
func parseMountAndFSFlags(rawMount string, rawFS string, fsChanged bool) (types.VolumeMountMode, types.VolumeFilesystem, error) {
	mountMode, err := types.ParseVolumeMountMode(rawMount)
	if err != nil {
		return "", "", err
	}

	fs, err := types.ParseVolumeFilesystem(rawFS)
	if err != nil {
		return "", "", err
	}

	if fsChanged && mountMode == types.VolumeMountManual {
		return "", "", fmt.Errorf("--fs cannot be used with --mount %s", types.VolumeMountManual)
	}

	return mountMode, fs, nil
}

// resolveEffectiveFilesystem returns the filesystem to pass to the mounter, preserving any
// existing filesystem recorded on vol and warning if --fs explicitly requested a different one.
func resolveEffectiveFilesystem(cmd *cobra.Command, vol *provider.VolumeInfo, requestedFS types.VolumeFilesystem, fsChanged bool) types.VolumeFilesystem {
	if vol.FilesystemType == "" {
		return requestedFS
	}

	existingFS, err := types.ParseVolumeFilesystem(vol.FilesystemType)
	if err != nil {
		return requestedFS
	}

	if fsChanged && requestedFS != existingFS {
		cmd.PrintErrf(
			"Warning: volume %q already has filesystem %s; preserving existing filesystem (never reformatted) instead of %s.\n",
			vol.Name, existingFS, requestedFS,
		)
	}
	return existingFS
}

func formatFilesystemLabel(fs string) string {
	if fs == "" {
		return unformattedFSLabel
	}
	return fs
}
