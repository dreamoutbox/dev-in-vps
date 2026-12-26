package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dreamoutbox/dev-in-vps/pkg/config"
	"github.com/dreamoutbox/dev-in-vps/pkg/firewall"
	"github.com/dreamoutbox/dev-in-vps/pkg/provider"
	"github.com/dreamoutbox/dev-in-vps/pkg/volume"
	"github.com/spf13/cobra"
)

const (
	// aiSourceLive indicates context was fetched live from the cloud provider API.
	aiSourceLive = "live"
	// aiSourceState indicates context fell back to cached local state.json.
	aiSourceState = "state"
	// aiCommandTimeout bounds live provider queries performed by dev-vps ai.
	aiCommandTimeout = 20 * time.Second
)

// aiContext is the structured environment snapshot printed by 'dev-vps ai'.
type aiContext struct {
	Source   string     `json:"source"`
	Warning  string     `json:"warning,omitempty"`
	SSHKey   aiSSHKey   `json:"ssh_key"`
	Servers  []aiServer `json:"servers"`
	Commands []string   `json:"commands"`
}

// aiSSHKey describes managed SSH key paths and existence without exposing key material.
type aiSSHKey struct {
	User             string `json:"user"`
	PrivateKeyPath   string `json:"private_key_path"`
	PublicKeyPath    string `json:"public_key_path"`
	PrivateKeyExists bool   `json:"private_key_exists"`
	PublicKeyExists  bool   `json:"public_key_exists"`
}

// aiVolume describes a block storage volume attached to a dev VPS instance.
type aiVolume struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	SizeGB     int    `json:"size_gb"`
	Region     string `json:"region"`
	Filesystem string `json:"filesystem"`
	MountPath  string `json:"mount_path"`
}

// aiServer describes a dev VPS instance along with SSH, volume, and firewall context.
type aiServer struct {
	Name          string     `json:"name"`
	ID            string     `json:"id"`
	Provider      string     `json:"provider"`
	Status        string     `json:"status"`
	Region        string     `json:"region"`
	Size          string     `json:"size"`
	PublicIP      string     `json:"public_ip"`
	PrivateIP     string     `json:"private_ip"`
	SSHUser       string     `json:"ssh_user"`
	SSHCommand    string     `json:"ssh_command"`
	Volumes       []aiVolume `json:"volumes"`
	FirewallRules []string   `json:"firewall_rules"`
	CreatedAt     string     `json:"created_at"`
}

// newAICmd constructs the 'dev-vps ai [name-or-id]' command.
//
// Returns:
//   - *cobra.Command: command that prints environment context for AI agents.
//
// Example:
//
//	rootCmd.AddCommand(newAICmd())
func newAICmd() *cobra.Command {
	var jsonOutput bool

	aiCmd := &cobra.Command{
		Use:   "ai [name-or-id]",
		Short: "Print current dev VPS environment context for AI agents",
		Long: `Prints a Markdown or JSON summary of active dev VPS instances, SSH key paths,
attached volumes, firewall rules, and useful dev-vps commands.

Private key contents are never read or printed; only absolute file paths are shown.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := ""
			if len(args) > 0 {
				target = args[0]
			}
			return runAICommand(cmd, target, jsonOutput)
		},
	}

	aiCmd.Flags().BoolVar(&jsonOutput, "json", false, "output context in JSON format")

	return aiCmd
}

func runAICommand(cmd *cobra.Command, target string, jsonOutput bool) error {
	ctx, cancel := context.WithTimeout(cmd.Context(), aiCommandTimeout)
	defer cancel()

	data, err := buildAIContext(ctx, customBaseDir, target)
	if err != nil {
		return err
	}

	if jsonOutput {
		return writeIndentedJSON(cmd.OutOrStdout(), data)
	}
	return renderAIMarkdown(cmd.OutOrStdout(), data)
}

func buildAIContext(ctx context.Context, baseDir string, target string) (aiContext, error) {
	sshKey, err := resolveAIKeyInfo(baseDir)
	if err != nil {
		return aiContext{}, err
	}

	liveData, liveErr := fetchLiveAIContext(ctx, baseDir, target, sshKey)
	if liveErr == nil {
		return liveData, nil
	}

	// Only fall back to cached state when provider/API calls fail, not when a filter misses.
	if errors.Is(liveErr, errAIServerNotFound) {
		return aiContext{}, liveErr
	}

	return buildStateFallbackContext(baseDir, target, sshKey, liveErr)
}

var errAIServerNotFound = errors.New("server not found")

func fetchLiveAIContext(ctx context.Context, baseDir string, target string, sshKey aiSSHKey) (aiContext, error) {
	cfg, err := config.LoadConfig(baseDir)
	if err != nil {
		return aiContext{}, fmt.Errorf("failed to load configuration: %w", err)
	}

	prov, err := providerFactory(cfg)
	if err != nil {
		return aiContext{}, err
	}

	remoteServers, err := prov.ListServers(ctx)
	if err != nil {
		return aiContext{}, err
	}

	if st, stErr := config.LoadState(baseDir); stErr == nil {
		if reconcileState(st, remoteServers) {
			_ = config.SaveState(baseDir, st)
		}
	}

	filtered, err := filterServerInfos(remoteServers, target)
	if err != nil {
		return aiContext{}, err
	}

	sortServerInfos(filtered)

	var warnings []string
	volumes, volErr := prov.ListVolumes(ctx)
	if volErr != nil {
		warnings = append(warnings, fmt.Sprintf("failed to list volumes (%v)", volErr))
	}
	volumesByID := mapVolumesByID(volumes)

	aiServers := make([]aiServer, 0, len(filtered))
	for _, srv := range filtered {
		var fwRules []string
		fwInfo, fwErr := prov.GetFirewall(ctx, srv.ID)
		if fwErr != nil && !errors.Is(fwErr, provider.ErrFirewallNotFound) {
			warnings = append(warnings, fmt.Sprintf("failed to fetch firewall for %s (%v)", srv.Name, fwErr))
		} else if fwInfo != nil {
			fwRules = formatAIFirewallRules(fwInfo.InboundRules)
		}

		aiServers = append(aiServers, buildAIServer(srv, sshKey, volumes, volumesByID, fwRules))
	}

	return aiContext{
		Source:   aiSourceLive,
		Warning:  strings.Join(warnings, "; "),
		SSHKey:   sshKey,
		Servers:  aiServers,
		Commands: defaultAICommands(),
	}, nil
}

func buildStateFallbackContext(baseDir string, target string, sshKey aiSSHKey, liveErr error) (aiContext, error) {
	st, err := config.LoadState(baseDir)
	if err != nil {
		return aiContext{}, fmt.Errorf("failed to fetch live servers (%v) and load cached state (%w)", liveErr, err)
	}

	records := st.ListServers()
	infos := make([]provider.ServerInfo, 0, len(records))
	for _, rec := range records {
		infos = append(infos, provider.ServerInfo{
			ID:               rec.ID,
			Name:             rec.Name,
			Provider:         rec.Provider,
			Region:           rec.Region,
			Size:             rec.Size,
			IPAddress:        rec.IPAddress,
			PrivateIPAddress: rec.PrivateIPAddress,
			Status:           rec.Status,
			VolumeIDs:        rec.VolumeIDs,
			CreatedAt:        rec.CreatedAt,
		})
	}

	filtered, err := filterServerInfos(infos, target)
	if err != nil {
		return aiContext{}, err
	}

	aiServers := make([]aiServer, 0, len(filtered))
	for _, srv := range filtered {
		aiServers = append(aiServers, buildAIServer(srv, sshKey, nil, nil, nil))
	}

	return aiContext{
		Source:   aiSourceState,
		Warning:  fmt.Sprintf("live fetch failed (%v); displaying cached state", liveErr),
		SSHKey:   sshKey,
		Servers:  aiServers,
		Commands: defaultAICommands(),
	}, nil
}

// resolveAIKeyInfo resolves absolute SSH key paths and checks existence via os.Stat only.
// It never reads or returns private key contents.
func resolveAIKeyInfo(baseDir string) (aiSSHKey, error) {
	privPath, err := filepath.Abs(config.SSHPrivateKeyPath(baseDir))
	if err != nil {
		return aiSSHKey{}, fmt.Errorf("failed to resolve private key path: %w", err)
	}

	pubPath, err := filepath.Abs(config.SSHPublicKeyPath(baseDir))
	if err != nil {
		return aiSSHKey{}, fmt.Errorf("failed to resolve public key path: %w", err)
	}

	return aiSSHKey{
		User:             volumeSSHDefaultUser,
		PrivateKeyPath:   privPath,
		PublicKeyPath:    pubPath,
		PrivateKeyExists: regularFileExists(privPath),
		PublicKeyExists:  regularFileExists(pubPath),
	}, nil
}

func regularFileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func filterServerInfos(servers []provider.ServerInfo, target string) ([]provider.ServerInfo, error) {
	if target == "" {
		return servers, nil
	}

	for _, srv := range servers {
		if srv.Name == target || srv.ID == target {
			return []provider.ServerInfo{srv}, nil
		}
	}

	return nil, fmt.Errorf("%w: %q", errAIServerNotFound, target)
}

func sortServerInfos(servers []provider.ServerInfo) {
	sort.Slice(servers, func(i, j int) bool {
		if !servers[i].CreatedAt.Equal(servers[j].CreatedAt) {
			return servers[i].CreatedAt.Before(servers[j].CreatedAt)
		}
		if servers[i].Name != servers[j].Name {
			return servers[i].Name < servers[j].Name
		}
		return servers[i].ID < servers[j].ID
	})
}

func mapVolumesByID(volumes []provider.VolumeInfo) map[string]provider.VolumeInfo {
	byID := make(map[string]provider.VolumeInfo, len(volumes))
	for _, vol := range volumes {
		byID[vol.ID] = vol
	}
	return byID
}

func buildAIServer(
	srv provider.ServerInfo,
	sshKey aiSSHKey,
	volumes []provider.VolumeInfo,
	volumesByID map[string]provider.VolumeInfo,
	fwRules []string,
) aiServer {
	createdAt := ""
	if !srv.CreatedAt.IsZero() {
		createdAt = srv.CreatedAt.Format(time.RFC3339)
	}

	rules := fwRules
	if rules == nil {
		rules = []string{}
	}

	return aiServer{
		Name:          srv.Name,
		ID:            srv.ID,
		Provider:      string(srv.Provider),
		Status:        string(srv.Status),
		Region:        srv.Region,
		Size:          srv.Size,
		PublicIP:      srv.IPAddress,
		PrivateIP:     srv.PrivateIPAddress,
		SSHUser:       sshKey.User,
		SSHCommand:    formatSSHCommand(sshKey.PrivateKeyPath, sshKey.User, srv.IPAddress),
		Volumes:       buildAttachedAIVolumes(srv, volumes, volumesByID),
		FirewallRules: rules,
		CreatedAt:     createdAt,
	}
}

func buildAttachedAIVolumes(
	srv provider.ServerInfo,
	volumes []provider.VolumeInfo,
	volumesByID map[string]provider.VolumeInfo,
) []aiVolume {
	seen := make(map[string]bool)
	attached := make([]aiVolume, 0)

	addVolume := func(vol provider.VolumeInfo) {
		if seen[vol.ID] {
			return
		}
		seen[vol.ID] = true
		attached = append(attached, aiVolume{
			ID:         vol.ID,
			Name:       vol.Name,
			SizeGB:     vol.SizeGB,
			Region:     vol.Region,
			Filesystem: formatFilesystemLabel(vol.FilesystemType),
			MountPath:  volume.MountPoint(vol.Name),
		})
	}

	for _, volID := range srv.VolumeIDs {
		if vol, ok := volumesByID[volID]; ok {
			addVolume(vol)
			continue
		}
		if seen[volID] {
			continue
		}
		seen[volID] = true
		attached = append(attached, aiVolume{
			ID: volID,
		})
	}

	for _, vol := range volumes {
		for _, dropletID := range vol.DropletIDs {
			if dropletID == srv.ID {
				addVolume(vol)
				break
			}
		}
	}

	sort.Slice(attached, func(i, j int) bool {
		if attached[i].Name != attached[j].Name {
			return attached[i].Name < attached[j].Name
		}
		return attached[i].ID < attached[j].ID
	})

	return attached
}

func formatAIFirewallRules(rules []firewall.Rule) []string {
	sorted := sortFirewallRules(rules)
	formatted := make([]string, 0, len(sorted))
	for _, r := range sorted {
		if len(r.Sources) == 0 {
			formatted = append(formatted, r.Spec())
			continue
		}
		formatted = append(formatted, fmt.Sprintf("%s (sources: %s)", r.Spec(), strings.Join(r.Sources, ", ")))
	}
	return formatted
}

func formatSSHCommand(privateKeyPath string, user string, publicIP string) string {
	if publicIP == "" {
		return ""
	}
	return fmt.Sprintf("ssh -i %s %s@%s", privateKeyPath, user, publicIP)
}

func defaultAICommands() []string {
	return []string{
		"dev-vps list [--json]",
		"dev-vps create --name <name> --region <region> --size <size>",
		"dev-vps ssh [name-or-id]",
		"dev-vps firewall list|allow|deny <server>",
		"dev-vps volume list|create|attach|mount|detach|resize|delete",
		"dev-vps destroy [name-or-id]",
		"dev-vps ai [name-or-id] [--json]",
	}
}

func renderAIMarkdown(w io.Writer, data aiContext) error {
	var b strings.Builder

	b.WriteString("# dev-vps Environment Context\n\n")

	if data.Source == aiSourceState {
		b.WriteString("Source: cached state\n")
	} else {
		b.WriteString("Source: live\n")
	}
	if data.Warning != "" {
		fmt.Fprintf(&b, "Warning: %s\n", data.Warning)
	}

	b.WriteString("\n## SSH Keys\n\n")
	fmt.Fprintf(&b, "- User: `%s`\n", data.SSHKey.User)
	fmt.Fprintf(&b, "- Private key: `%s` (%s)\n", data.SSHKey.PrivateKeyPath, formatKeyStatus(data.SSHKey.PrivateKeyExists))
	fmt.Fprintf(&b, "- Public key: `%s` (%s)\n", data.SSHKey.PublicKeyPath, formatKeyStatus(data.SSHKey.PublicKeyExists))
	b.WriteString("- Note: Private key contents are never printed.\n")

	b.WriteString("\n## Servers\n\n")
	if len(data.Servers) == 0 {
		b.WriteString("No active dev servers found. Run `dev-vps create` to spin one up.\n")
	} else {
		for i, srv := range data.Servers {
			if i > 0 {
				b.WriteString("\n")
			}
			renderAIServerMarkdown(&b, srv)
		}
	}

	b.WriteString("\n## Useful Commands\n\n")
	for _, cmdLine := range data.Commands {
		fmt.Fprintf(&b, "- `%s`\n", cmdLine)
	}

	_, err := io.WriteString(w, b.String())
	return err
}

func renderAIServerMarkdown(b *strings.Builder, srv aiServer) {
	privateIP := srv.PrivateIP
	if privateIP == "" {
		privateIP = "-"
	}
	publicIP := srv.PublicIP
	if publicIP == "" {
		publicIP = "-"
	}

	fmt.Fprintf(b, "### %s\n\n", srv.Name)
	fmt.Fprintf(b, "- ID: `%s`\n", srv.ID)
	fmt.Fprintf(b, "- Status: `%s`\n", srv.Status)
	fmt.Fprintf(b, "- Provider: `%s`\n", srv.Provider)
	fmt.Fprintf(b, "- Region: `%s`\n", srv.Region)
	fmt.Fprintf(b, "- Size: `%s`\n", srv.Size)
	fmt.Fprintf(b, "- Public IP: `%s`\n", publicIP)
	fmt.Fprintf(b, "- Private IP: `%s`\n", privateIP)
	fmt.Fprintf(b, "- SSH User: `%s`\n", srv.SSHUser)
	if srv.CreatedAt != "" {
		fmt.Fprintf(b, "- Created At: `%s`\n", srv.CreatedAt)
	}
	if srv.SSHCommand != "" {
		fmt.Fprintf(b, "- SSH Command: `%s`\n", srv.SSHCommand)
	} else {
		b.WriteString("- SSH Command: unavailable (no public IP)\n")
	}

	b.WriteString("- Volumes:\n")
	if len(srv.Volumes) == 0 {
		b.WriteString("  - None\n")
	} else {
		for _, vol := range srv.Volumes {
			if vol.Name == "" {
				fmt.Fprintf(b, "  - ID `%s` (details unavailable in cached mode)\n", vol.ID)
				continue
			}
			fmt.Fprintf(b, "  - `%s` (ID: `%s`, Size: %d GB, Filesystem: `%s`, Mount: `%s`)\n",
				vol.Name,
				vol.ID,
				vol.SizeGB,
				vol.Filesystem,
				vol.MountPath,
			)
		}
	}

	b.WriteString("- Firewall Rules:\n")
	if len(srv.FirewallRules) == 0 {
		b.WriteString("  - None\n")
	} else {
		for _, rule := range srv.FirewallRules {
			fmt.Fprintf(b, "  - `%s`\n", rule)
		}
	}
}

func formatKeyStatus(exists bool) string {
	if exists {
		return "exists"
	}
	return "missing"
}
