package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/dreamoutbox/dev-in-vps/pkg/config"
	"github.com/dreamoutbox/dev-in-vps/pkg/firewall"
	"github.com/dreamoutbox/dev-in-vps/pkg/provider"
	"github.com/dreamoutbox/dev-in-vps/pkg/sshutil"
	"github.com/dreamoutbox/dev-in-vps/pkg/types"
	"github.com/dreamoutbox/dev-in-vps/pkg/ui"
	"github.com/dreamoutbox/dev-in-vps/pkg/volume"
	"github.com/spf13/cobra"
)

type createOptions struct {
	name          string
	region        string
	size          string
	initScript    string
	sshKeyName    string
	volume        string
	newVolumeSize int
	newVolumeName string
	noVolume      bool
	volumeMount   string
	volumeFS      string
}

type createVolumePlan struct {
	action        types.CreateVolumeAction
	existing      *provider.VolumeInfo
	newName       string
	newSizeGB     int
	mountMode     types.VolumeMountMode
	fs            types.VolumeFilesystem
	fsChanged     bool
	anyVolumeFlag bool
}

// newCreateCmd constructs the 'dev-vps create' command.
func newCreateCmd() *cobra.Command {
	opts := &createOptions{}

	createCmd := &cobra.Command{
		Use:   "create",
		Short: "Spin up a new dev VPS server",
		Long: `Provisions a cloud VPS instance with your chosen region and size specifications.
Prompts interactively for region, size, and optional block storage volume if flags are omitted.
Automatically manages SSH keys and executes ~/.dev-vps/auto-setup/init.sh on initial boot.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCreateServer(cmd, opts)
		},
	}

	createCmd.Flags().StringVar(&opts.name, "name", "", "name for the dev server (prompts if omitted)")
	createCmd.Flags().StringVar(&opts.region, "region", "", "datacenter region slug (prompts if omitted)")
	createCmd.Flags().StringVar(&opts.size, "size", "", "compute size slug (prompts if omitted)")
	createCmd.Flags().StringVar(&opts.initScript, "init-script", "", "custom path to auto-setup bootstrap script")
	createCmd.Flags().StringVar(&opts.sshKeyName, "ssh-key-name", "", "custom SSH key name for provider registration (defaults to dev-vps-pub-key-<user>-<machine>-<dd-mm-yyyy-HH-MM-SS>)")
	createCmd.Flags().StringVar(&opts.volume, "volume", "", "attach an existing block storage volume by name or ID")
	createCmd.Flags().IntVar(&opts.newVolumeSize, "new-volume-size", 0, "create and attach a new block storage volume of this size in GB")
	createCmd.Flags().StringVar(&opts.newVolumeName, "new-volume-name", "", "name for the new volume (defaults to <server>-data)")
	createCmd.Flags().BoolVar(&opts.noVolume, "no-volume", false, "skip the volume prompt and attach no volume")
	createCmd.Flags().StringVar(&opts.volumeMount, "volume-mount", types.VolumeMountAuto.String(), "mount mode for the attached volume: auto or manual")
	createCmd.Flags().StringVar(&opts.volumeFS, "volume-fs", types.VolumeFSExt4.String(), "filesystem type for auto-mounted volume: ext4 or xfs")

	return createCmd
}

// runCreateServer handles the end-to-end creation, optional volume provisioning/mounting,
// polling, and local state persistence.
func runCreateServer(cmd *cobra.Command, opts *createOptions) error {
	volPlan, err := validateCreateVolumeFlags(cmd, opts)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), 10*time.Minute)
	defer cancel()

	cfg, err := config.LoadConfig(customBaseDir)
	if err != nil {
		return fmt.Errorf("failed to load configuration: %w", err)
	}

	// Validate firewall defaults before any provider API call so bad config creates no droplet.
	defaultFirewallRules, _, err := resolveFirewallDefaults(cfg)
	if err != nil {
		return err
	}

	prov, err := providerFactory(cfg)
	if err != nil {
		return err
	}

	// 1. Ensure local SSH key and register with cloud provider
	_, _, pubContent, created, err := sshutil.EnsureLocalSSHKey(customBaseDir)
	if err != nil {
		return fmt.Errorf("failed to ensure local SSH key: %w", err)
	}
	if created {
		cmd.Printf("Auto-generated new SSH key pair at ~/.dev-vps/.ssh/\n")
	}

	keyName := strings.TrimSpace(opts.sshKeyName)
	if keyName == "" {
		keyName = sshutil.DefaultKeyName(pubContent, time.Now())
	}

	keyInfo, err := prov.EnsureSSHKey(ctx, keyName, pubContent)
	if err != nil {
		return fmt.Errorf("failed to register SSH key with cloud provider: %w", err)
	}

	// 2. Resolve Region
	selectedRegion := opts.region
	if selectedRegion == "" {
		regions, listErr := prov.ListRegions(ctx)
		if listErr != nil {
			return fmt.Errorf("failed to list regions: %w", listErr)
		}
		var pickErr error
		selectedRegion, pickErr = ui.SelectRegion(regions, cfg.DefaultRegion)
		if pickErr != nil {
			return pickErr
		}
	}

	// 3. Resolve Size
	selectedSize := opts.size
	if selectedSize == "" {
		sizes, listErr := prov.ListSizes(ctx, selectedRegion)
		if listErr != nil {
			return fmt.Errorf("failed to list sizes for region %s: %w", selectedRegion, listErr)
		}
		var pickErr error
		selectedSize, pickErr = ui.SelectSize(sizes, cfg.DefaultSize)
		if pickErr != nil {
			return pickErr
		}
	}

	// 4. Resolve Server Name
	serverName := opts.name
	if serverName == "" {
		defaultName := fmt.Sprintf("dev-%d", time.Now().Unix())
		var promptErr error
		serverName, promptErr = ui.PromptText("Server name:", defaultName)
		if promptErr != nil {
			return promptErr
		}
	}

	// 5. Resolve optional block storage volume plan (validate existing volume before droplet creation)
	volPlan, err = resolveCreateVolumePlan(ctx, cmd, prov, opts, volPlan, selectedRegion, serverName)
	if err != nil {
		return err
	}

	targetVol, createdNewVol, err := prepareVolumeForCreate(ctx, cmd, prov, selectedRegion, volPlan)
	if err != nil {
		return err
	}

	// 6. Read init.sh bootstrap script
	initPath := opts.initScript
	if initPath == "" {
		initPath = config.AutoSetupScriptPath(customBaseDir)
	}

	var userData string
	if scriptData, readErr := os.ReadFile(initPath); readErr == nil {
		userData = config.EnsureStartupLogging(string(scriptData))
	}

	cmd.Printf("Creating %s instance (%s, %s) in %s...\n", serverName, prov.Type(), selectedSize, selectedRegion)

	req := provider.CreateServerRequest{
		Name:     serverName,
		Region:   selectedRegion,
		Size:     selectedSize,
		SSHKeyID: keyInfo.ID,
		UserData: userData,
	}
	if targetVol != nil {
		req.Volumes = []string{targetVol.ID}
	}

	info, err := prov.CreateServer(ctx, req)
	if err != nil {
		if createdNewVol {
			return fmt.Errorf(
				"failed to provision server: %w\nCreated volume %s (ID: %s) was preserved; delete it with: dev-vps volume delete %s",
				err, targetVol.Name, targetVol.ID, targetVol.Name,
			)
		}
		return fmt.Errorf("failed to provision server: %w", err)
	}

	cmd.Printf("Server provisioned (ID: %s). Waiting for public IP and active status...\n", info.ID)

	// 7. Poll until IP is assigned and status is active
	activeInfo, err := pollServerActive(ctx, prov, info.ID)
	if err != nil {
		return fmt.Errorf("polling server failed: %w", err)
	}

	// 8. Attach default cloud firewall (warn and keep droplet if firewall creation fails)
	firewallName := provider.FirewallNamePrefix + activeInfo.Name
	createdFirewall, fwErr := prov.CreateFirewall(ctx, activeInfo.ID, firewallName, defaultFirewallRules)
	if fwErr != nil {
		cmd.PrintErrf("Warning: failed to create firewall %s: %v\n", firewallName, fwErr)
		cmd.PrintErrf("The server is still running; you can create the firewall later with `dev-vps firewall allow %s <rule>`.\n", activeInfo.Name)
	}

	// 9. Persist to local state (ensure attached volume ID is recorded even if provider response omits it)
	st, err := config.LoadState(customBaseDir)
	if err != nil {
		return fmt.Errorf("failed to load state: %w", err)
	}

	rec := ServerInfoToRecord(*activeInfo)
	if targetVol != nil && !slices.Contains(rec.VolumeIDs, targetVol.ID) {
		rec.VolumeIDs = append(rec.VolumeIDs, targetVol.ID)
	}

	st.AddServer(rec)
	if err := config.SaveState(customBaseDir, st); err != nil {
		return fmt.Errorf("failed to save state: %w", err)
	}

	// 10. Format/mount volume (auto) or print manual instructions
	volumeSummary := ""
	if targetVol != nil {
		volumeSummary = finalizeCreatedServerVolume(ctx, cmd, activeInfo, targetVol, volPlan)
	}

	reuseCmd := formatCreateReuseCommand(activeInfo, opts, volPlan, targetVol, customBaseDir)

	cmd.Printf("\nDev server created successfully!\n")
	cmd.Printf("  Name:        %s\n", activeInfo.Name)
	cmd.Printf("  Provider:    %s\n", activeInfo.Provider)
	cmd.Printf("  Region:      %s\n", activeInfo.Region)
	cmd.Printf("  Size:        %s\n", activeInfo.Size)
	cmd.Printf("  IP Address:  %s\n", activeInfo.IPAddress)
	if activeInfo.PrivateIPAddress != "" {
		cmd.Printf("  Internal IP: %s\n", activeInfo.PrivateIPAddress)
	}
	if createdFirewall != nil {
		cmd.Printf("  Firewall:    %s (%s)\n", createdFirewall.Name, formatRuleSpecsSummary(createdFirewall.InboundRules))
	}
	if volumeSummary != "" {
		cmd.Printf("  Volume:      %s\n", volumeSummary)
	}
	cmd.Printf("  Status:      %s\n\n", activeInfo.Status)
	cmd.Printf("Create command for reuse:\n  %s\n\n", reuseCmd)
	cmd.Printf("Connect to server:\n  dev-vps ssh %s\n", activeInfo.Name)

	return nil
}

// formatCreateReuseCommand builds a repeatable `dev-vps create` command line reflecting
// the created server's configuration, volume settings, SSH key name, init script, and home dir.
// It omits --volume-fs when mount mode is manual so the printed command stays valid.
//
// Input args:
//   - activeInfo: provisioned and active server metadata.
//   - opts: parsed CLI options from the create invocation.
//   - volPlan: resolved volume action, mount mode, filesystem, and new volume settings.
//   - targetVol: created or attached volume metadata, or nil when no volume was attached.
//   - homeDir: custom configuration directory override, or empty for default.
//
// Returns:
//   - string: formatted `dev-vps create ...` command suitable for reuse.
//
// Example:
//
//	cmdStr := formatCreateReuseCommand(activeInfo, opts, volPlan, targetVol, "")
func formatCreateReuseCommand(
	activeInfo *provider.ServerInfo,
	opts *createOptions,
	volPlan createVolumePlan,
	targetVol *provider.VolumeInfo,
	homeDir string,
) string {
	var reuseCmd strings.Builder
	reuseCmd.WriteString(fmt.Sprintf("dev-vps create --name %s --region %s --size %s", activeInfo.Name, activeInfo.Region, activeInfo.Size))

	switch volPlan.action {
	case types.CreateVolumeNew:
		reuseCmd.WriteString(fmt.Sprintf(" --new-volume-size %d --new-volume-name %s --volume-mount %s", volPlan.newSizeGB, volPlan.newName, volPlan.mountMode))
		if volPlan.mountMode == types.VolumeMountAuto {
			reuseCmd.WriteString(fmt.Sprintf(" --volume-fs %s", volPlan.fs))
		}
	case types.CreateVolumeExisting:
		if targetVol != nil {
			reuseCmd.WriteString(fmt.Sprintf(" --volume %s --volume-mount %s", targetVol.Name, volPlan.mountMode))
			if volPlan.mountMode == types.VolumeMountAuto {
				fs := volPlan.fs
				if parsedFS, err := types.ParseVolumeFilesystem(targetVol.FilesystemType); err == nil {
					fs = parsedFS
				}
				reuseCmd.WriteString(fmt.Sprintf(" --volume-fs %s", fs))
			}
		}
	case types.CreateVolumeNone:
		if opts.noVolume {
			reuseCmd.WriteString(" --no-volume")
		}
	}

	if opts.sshKeyName != "" {
		reuseCmd.WriteString(fmt.Sprintf(" --ssh-key-name %s", opts.sshKeyName))
	}
	if opts.initScript != "" {
		reuseCmd.WriteString(fmt.Sprintf(" --init-script %s", opts.initScript))
	}
	if homeDir != "" {
		reuseCmd.WriteString(fmt.Sprintf(" --home-dir %s", homeDir))
	}

	return reuseCmd.String()
}

// validateCreateVolumeFlags checks volume flag combinations, mount mode, filesystem,
// and new volume size bounds before any provider API call is made.
func validateCreateVolumeFlags(cmd *cobra.Command, opts *createOptions) (createVolumePlan, error) {
	hasVolume := opts.volume != ""
	hasNewSize := cmd.Flags().Changed("new-volume-size")
	hasNewName := cmd.Flags().Changed("new-volume-name")
	mountChanged := cmd.Flags().Changed("volume-mount")
	fsChanged := cmd.Flags().Changed("volume-fs")

	if opts.noVolume && (hasVolume || hasNewSize || hasNewName || mountChanged || fsChanged) {
		return createVolumePlan{}, fmt.Errorf("--no-volume cannot be combined with other volume flags")
	}
	if hasVolume && (hasNewSize || hasNewName) {
		return createVolumePlan{}, fmt.Errorf("--volume cannot be combined with --new-volume-size or --new-volume-name")
	}
	if hasNewName && !hasNewSize {
		return createVolumePlan{}, fmt.Errorf("--new-volume-name requires --new-volume-size")
	}

	mountMode, fs, err := parseMountAndFSFlags(opts.volumeMount, opts.volumeFS, fsChanged)
	if err != nil {
		return createVolumePlan{}, err
	}

	if hasNewSize {
		if err := provider.ValidateVolumeSizeGB(opts.newVolumeSize); err != nil {
			return createVolumePlan{}, err
		}
	}

	return createVolumePlan{
		action:        types.CreateVolumeNone,
		mountMode:     mountMode,
		fs:            fs,
		fsChanged:     fsChanged,
		anyVolumeFlag: opts.noVolume || hasVolume || hasNewSize || hasNewName || mountChanged || fsChanged,
	}, nil
}

// resolveCreateVolumePlan resolves whether to skip, create, or attach a volume based
// on CLI flags or interactive prompts after region and server name are known.
func resolveCreateVolumePlan(
	ctx context.Context,
	cmd *cobra.Command,
	prov provider.Provider,
	opts *createOptions,
	plan createVolumePlan,
	selectedRegion string,
	serverName string,
) (createVolumePlan, error) {
	if opts.volume != "" {
		vol, err := prov.GetVolume(ctx, opts.volume)
		if err != nil {
			return plan, fmt.Errorf("failed to get volume %q: %w", opts.volume, err)
		}
		if vol.Region != selectedRegion {
			return plan, fmt.Errorf("region mismatch: volume %q is in region %q, server will be created in region %q", vol.Name, vol.Region, selectedRegion)
		}
		if len(vol.DropletIDs) > 0 {
			return plan, fmt.Errorf("volume %q is already attached to server %s; detach it first", vol.Name, vol.DropletIDs[0])
		}
		plan.action = types.CreateVolumeExisting
		plan.existing = vol
		return plan, nil
	}

	if cmd.Flags().Changed("new-volume-size") {
		name := strings.TrimSpace(opts.newVolumeName)
		if name == "" {
			name = serverName + "-data"
		}
		plan.action = types.CreateVolumeNew
		plan.newName = name
		plan.newSizeGB = opts.newVolumeSize
		return plan, nil
	}

	if plan.anyVolumeFlag || !ui.IsInteractive() {
		plan.action = types.CreateVolumeNone
		return plan, nil
	}

	return promptCreateVolumePlan(ctx, cmd, prov, plan, selectedRegion, serverName)
}

// promptCreateVolumePlan interactively asks whether to attach no volume, create a new
// volume, or attach an existing unattached volume in selectedRegion.
func promptCreateVolumePlan(
	ctx context.Context,
	cmd *cobra.Command,
	prov provider.Provider,
	plan createVolumePlan,
	selectedRegion string,
	serverName string,
) (createVolumePlan, error) {
	volumes, err := prov.ListVolumes(ctx)
	if err != nil {
		return plan, fmt.Errorf("failed to list volumes: %w", err)
	}

	var unattached []provider.VolumeInfo
	for i := range volumes {
		if volumes[i].Region == selectedRegion && len(volumes[i].DropletIDs) == 0 {
			unattached = append(unattached, volumes[i])
		}
	}

	action, err := ui.SelectCreateVolumeAction(len(unattached) > 0)
	if err != nil {
		return plan, err
	}
	if action == types.CreateVolumeNone {
		plan.action = types.CreateVolumeNone
		return plan, nil
	}

	if action == types.CreateVolumeNew {
		return promptNewVolumePlan(plan, serverName)
	}

	return promptExistingVolumePlan(cmd, plan, unattached)
}

func promptNewVolumePlan(plan createVolumePlan, serverName string) (createVolumePlan, error) {
	sizeGB, err := ui.PromptVolumeSizeGB("Volume size (GB):", defaultVolumeSizeGB)
	if err != nil {
		return plan, err
	}

	defaultName := serverName + "-data"
	name, err := ui.PromptText("Volume name:", defaultName)
	if err != nil {
		return plan, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = defaultName
	}

	mountMode, err := ui.SelectMountMode(plan.mountMode)
	if err != nil {
		return plan, err
	}
	if mountMode == types.VolumeMountAuto {
		fs, fsErr := ui.SelectFilesystem(plan.fs)
		if fsErr != nil {
			return plan, fsErr
		}
		plan.fs = fs
	}

	plan.action = types.CreateVolumeNew
	plan.newName = name
	plan.newSizeGB = sizeGB
	plan.mountMode = mountMode
	return plan, nil
}

func promptExistingVolumePlan(cmd *cobra.Command, plan createVolumePlan, unattached []provider.VolumeInfo) (createVolumePlan, error) {
	selectedID, err := ui.SelectVolume(unattached)
	if err != nil {
		return plan, err
	}

	var chosen *provider.VolumeInfo
	for i := range unattached {
		if unattached[i].ID == selectedID {
			vol := unattached[i]
			chosen = &vol
			break
		}
	}
	if chosen == nil {
		return plan, fmt.Errorf("selected volume %q not found", selectedID)
	}

	mountMode, err := ui.SelectMountMode(plan.mountMode)
	if err != nil {
		return plan, err
	}
	if mountMode == types.VolumeMountAuto {
		if chosen.FilesystemType != "" {
			cmd.Printf("Volume %s already has filesystem %s; preserving existing filesystem.\n", chosen.Name, chosen.FilesystemType)
		} else {
			fs, fsErr := ui.SelectFilesystem(plan.fs)
			if fsErr != nil {
				return plan, fsErr
			}
			plan.fs = fs
		}
	}

	plan.action = types.CreateVolumeExisting
	plan.existing = chosen
	plan.mountMode = mountMode
	return plan, nil
}

// prepareVolumeForCreate returns the volume to attach before CreateServer, creating
// a new volume first when plan.action is CreateVolumeNew.
func prepareVolumeForCreate(
	ctx context.Context,
	cmd *cobra.Command,
	prov provider.Provider,
	selectedRegion string,
	plan createVolumePlan,
) (*provider.VolumeInfo, bool, error) {
	switch plan.action {
	case types.CreateVolumeExisting:
		return plan.existing, false, nil
	case types.CreateVolumeNew:
		var volFS types.VolumeFilesystem
		if plan.mountMode == types.VolumeMountAuto {
			volFS = plan.fs
		}
		vol, err := prov.CreateVolume(ctx, provider.CreateVolumeRequest{
			Name:           plan.newName,
			Region:         selectedRegion,
			SizeGB:         plan.newSizeGB,
			FilesystemType: volFS,
		})
		if err != nil {
			return nil, false, fmt.Errorf("failed to create volume %q: %w", plan.newName, err)
		}
		cmd.Printf("Created volume %s (ID: %s, %d GB).\n", vol.Name, vol.ID, vol.SizeGB)
		return vol, true, nil
	default:
		return nil, false, nil
	}
}

// finalizeCreatedServerVolume runs auto-mount over SSH or prints manual setup commands
// after the server becomes active. Mount failures warn instead of failing create.
func finalizeCreatedServerVolume(
	ctx context.Context,
	cmd *cobra.Command,
	activeInfo *provider.ServerInfo,
	vol *provider.VolumeInfo,
	plan createVolumePlan,
) string {
	effectiveFS := resolveEffectiveFilesystem(cmd, vol, plan.fs, plan.fsChanged)
	if plan.mountMode == types.VolumeMountManual {
		cmd.Println(volume.ManualInstructions(vol.Name, effectiveFS))
		return fmt.Sprintf("%s (%d GB, manual)", vol.Name, vol.SizeGB)
	}

	mounter := volumeMounterFactory()
	if mountErr := mounter.Mount(ctx, buildVolumeSSHTarget(activeInfo.IPAddress), vol.Name, effectiveFS); mountErr != nil {
		cmd.PrintErrf("Warning: volume %s attached, but automatic mount failed: %v\n", vol.Name, mountErr)
		cmd.PrintErrf("Retry with: dev-vps volume mount %s %s\n", vol.Name, activeInfo.Name)
		return fmt.Sprintf("%s (%d GB, mount failed)", vol.Name, vol.SizeGB)
	}

	return fmt.Sprintf("%s (%d GB, %s)", vol.Name, vol.SizeGB, volume.MountPoint(vol.Name))
}

// formatRuleSpecsSummary joins rule specs into a compact comma-separated summary string.
func formatRuleSpecsSummary(rules []firewall.Rule) string {
	specs := make([]string, len(rules))
	for i, r := range rules {
		specs[i] = r.Spec()
	}
	return strings.Join(specs, ", ")
}

// pollServerActive polls the provider until the instance reaches StatusActive with an IPv4 address.
func pollServerActive(ctx context.Context, prov provider.Provider, serverID string) (*provider.ServerInfo, error) {
	// Check immediately before waiting on ticker
	if info, err := prov.GetServer(ctx, serverID); err == nil && info != nil {
		if info.Status == types.StatusActive && info.IPAddress != "" {
			return info, nil
		}
	}

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
			info, err := prov.GetServer(ctx, serverID)
			if err != nil {
				continue
			}
			if info.Status == types.StatusActive && info.IPAddress != "" {
				return info, nil
			}
		}
	}
}
