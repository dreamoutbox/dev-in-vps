package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dreamoutbox/dev-in-vps/pkg/config"
	"github.com/dreamoutbox/dev-in-vps/pkg/firewall"
	"github.com/dreamoutbox/dev-in-vps/pkg/provider"
	"github.com/dreamoutbox/dev-in-vps/pkg/sshutil"
	"github.com/dreamoutbox/dev-in-vps/pkg/types"
)

func setupAITestEnv(t *testing.T, factory func(*config.Config) (provider.Provider, error)) (string, string, string, []string) {
	t.Helper()

	homeDir := filepath.Join(t.TempDir(), "dev-vps-home")
	if err := config.InitStorage(homeDir); err != nil {
		t.Fatalf("InitStorage failed: %v", err)
	}

	privPath, pubPath, _, _, err := sshutil.EnsureLocalSSHKey(homeDir)
	if err != nil {
		t.Fatalf("EnsureLocalSSHKey failed: %v", err)
	}

	absPriv, err := filepath.Abs(privPath)
	if err != nil {
		t.Fatalf("filepath.Abs(privPath) failed: %v", err)
	}
	absPub, err := filepath.Abs(pubPath)
	if err != nil {
		t.Fatalf("filepath.Abs(pubPath) failed: %v", err)
	}

	privBytes, err := os.ReadFile(absPriv)
	if err != nil {
		t.Fatalf("ReadFile(privPath) failed: %v", err)
	}
	var secretLines []string
	for _, line := range strings.Split(string(privBytes), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "-----") {
			continue
		}
		secretLines = append(secretLines, trimmed)
	}
	if len(secretLines) == 0 {
		t.Fatalf("expected non-empty private key material lines")
	}

	oldFactory := providerFactory
	providerFactory = factory
	t.Cleanup(func() {
		providerFactory = oldFactory
		customBaseDir = ""
	})

	return homeDir, absPriv, absPub, secretLines
}

func execAICmd(t *testing.T, homeDir string, args ...string) (string, string, error) {
	t.Helper()

	cmd := newRootCmd()
	outBuf := new(bytes.Buffer)
	errBuf := new(bytes.Buffer)
	cmd.SetOut(outBuf)
	cmd.SetErr(errBuf)
	fullArgs := append([]string{"--home-dir", homeDir, "ai"}, args...)
	cmd.SetArgs(fullArgs)

	err := cmd.Execute()
	return outBuf.String(), errBuf.String(), err
}

func assertNoPrivateKeyLeaked(t *testing.T, output string, secretLines []string) {
	t.Helper()

	if strings.Contains(output, "OPENSSH PRIVATE KEY") {
		t.Fatalf("output leaked OPENSSH PRIVATE KEY header:\n%s", output)
	}
	for _, line := range secretLines {
		if strings.Contains(output, line) {
			t.Fatalf("output leaked private key material line %q", line)
		}
	}
}

func seedRichAIMock(mock *mockProvider) {
	created := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)

	mock.servers["srv-1"] = &provider.ServerInfo{
		ID:               "srv-1",
		Name:             "alpha-dev",
		Provider:         types.ProviderDigitalOcean,
		Region:           "nyc1",
		Size:             "s-4vcpu-8gb",
		IPAddress:        "198.51.100.10",
		PrivateIPAddress: "10.132.0.10",
		Status:           types.StatusActive,
		VolumeIDs:        []string{"vol-data"},
		CreatedAt:        created,
	}
	mock.servers["srv-2"] = &provider.ServerInfo{
		ID:               "srv-2",
		Name:             "beta-dev",
		Provider:         types.ProviderDigitalOcean,
		Region:           "sfo3",
		Size:             "s-2vcpu-4gb",
		IPAddress:        "203.0.113.20",
		PrivateIPAddress: "",
		Status:           types.StatusActive,
		CreatedAt:        created.Add(time.Hour),
	}

	mock.volumes["vol-data"] = &provider.VolumeInfo{
		ID:             "vol-data",
		Name:           "alpha-data",
		Region:         "nyc1",
		SizeGB:         50,
		DropletIDs:     []string{"srv-1"},
		FilesystemType: "ext4",
		CreatedAt:      created,
	}

	mock.firewalls["srv-1"] = &provider.FirewallInfo{
		ID:       "fw-srv-1",
		Name:     "dev-vps-alpha-dev",
		ServerID: "srv-1",
		InboundRules: []firewall.Rule{
			{
				Protocol: types.ProtocolTCP,
				Ports:    firewall.PortRange{From: 22, To: 22},
				Sources:  []string{"0.0.0.0/0", "::/0"},
			},
			{
				Protocol: types.ProtocolTCP,
				Ports:    firewall.PortRange{From: 8080, To: 8080},
				Sources:  []string{"203.0.113.7/32"},
			},
		},
	}
}

func TestAICommandLiveMarkdown(t *testing.T) {
	mock := newMockProvider()
	seedRichAIMock(mock)

	homeDir, absPriv, absPub, secretLines := setupAITestEnv(t, func(cfg *config.Config) (provider.Provider, error) {
		return mock, nil
	})

	out, _, err := execAICmd(t, homeDir)
	if err != nil {
		t.Fatalf("dev-vps ai failed: %v", err)
	}

	assertNoPrivateKeyLeaked(t, out, secretLines)

	expectedSSH := fmt.Sprintf("ssh -i %s root@198.51.100.10", absPriv)
	wants := []string{
		"# dev-vps Environment Context",
		"Source: live",
		"## SSH Keys",
		absPriv,
		absPub,
		"Private key contents are never printed.",
		"alpha-dev",
		"srv-1",
		"active",
		"nyc1",
		"s-4vcpu-8gb",
		"198.51.100.10",
		"10.132.0.10",
		"root",
		expectedSSH,
		"alpha-data",
		"vol-data",
		"50 GB",
		"ext4",
		"/mnt/alpha-data",
		"22/tcp (sources: 0.0.0.0/0, ::/0)",
		"8080/tcp (sources: 203.0.113.7/32)",
		"beta-dev",
		"srv-2",
		"## Useful Commands",
		"dev-vps list",
		"dev-vps create",
		"dev-vps ssh",
		"dev-vps firewall",
		"dev-vps volume",
		"dev-vps destroy",
		"dev-vps ai",
	}
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("expected Markdown output to contain %q, got:\n%s", want, out)
		}
	}

	st, err := config.LoadState(homeDir)
	if err != nil {
		t.Fatalf("LoadState failed: %v", err)
	}
	if _, ok := st.GetServer("alpha-dev"); !ok {
		t.Errorf("expected live fetch to reconcile alpha-dev into state")
	}
}

func TestAICommandLiveJSON(t *testing.T) {
	mock := newMockProvider()
	seedRichAIMock(mock)

	homeDir, absPriv, absPub, secretLines := setupAITestEnv(t, func(cfg *config.Config) (provider.Provider, error) {
		return mock, nil
	})

	out, _, err := execAICmd(t, homeDir, "--json")
	if err != nil {
		t.Fatalf("dev-vps ai --json failed: %v", err)
	}

	assertNoPrivateKeyLeaked(t, out, secretLines)

	var got aiContext
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("failed to parse JSON output: %v\noutput:\n%s", err, out)
	}

	if got.Source != aiSourceLive {
		t.Errorf("expected source %q, got %q", aiSourceLive, got.Source)
	}
	if got.Warning != "" {
		t.Errorf("expected empty warning, got %q", got.Warning)
	}
	if got.SSHKey.User != "root" || got.SSHKey.PrivateKeyPath != absPriv || got.SSHKey.PublicKeyPath != absPub {
		t.Errorf("unexpected ssh_key: %+v", got.SSHKey)
	}
	if !got.SSHKey.PrivateKeyExists || !got.SSHKey.PublicKeyExists {
		t.Errorf("expected both SSH keys to exist, got: %+v", got.SSHKey)
	}
	if len(got.Servers) != 2 {
		t.Fatalf("expected 2 servers, got %d", len(got.Servers))
	}

	alpha := got.Servers[0]
	if alpha.Name != "alpha-dev" || alpha.ID != "srv-1" || alpha.Status != "active" ||
		alpha.Region != "nyc1" || alpha.Size != "s-4vcpu-8gb" ||
		alpha.PublicIP != "198.51.100.10" || alpha.PrivateIP != "10.132.0.10" ||
		alpha.SSHUser != "root" || alpha.SSHCommand != fmt.Sprintf("ssh -i %s root@198.51.100.10", absPriv) {
		t.Errorf("unexpected alpha server fields: %+v", alpha)
	}
	if len(alpha.Volumes) != 1 || alpha.Volumes[0].Name != "alpha-data" ||
		alpha.Volumes[0].MountPath != "/mnt/alpha-data" || alpha.Volumes[0].Filesystem != "ext4" ||
		alpha.Volumes[0].SizeGB != 50 {
		t.Errorf("unexpected alpha volumes: %+v", alpha.Volumes)
	}
	if len(alpha.FirewallRules) != 2 || alpha.FirewallRules[1] != "8080/tcp (sources: 203.0.113.7/32)" {
		t.Errorf("unexpected alpha firewall rules: %+v", alpha.FirewallRules)
	}
	if len(got.Commands) == 0 {
		t.Errorf("expected non-empty commands list")
	}
}

func TestAICommandFilterAndUnknownTarget(t *testing.T) {
	mock := newMockProvider()
	seedRichAIMock(mock)

	homeDir, _, _, secretLines := setupAITestEnv(t, func(cfg *config.Config) (provider.Provider, error) {
		return mock, nil
	})

	out, _, err := execAICmd(t, homeDir, "beta-dev", "--json")
	if err != nil {
		t.Fatalf("dev-vps ai beta-dev --json failed: %v", err)
	}
	assertNoPrivateKeyLeaked(t, out, secretLines)

	var got aiContext
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("failed to parse JSON output: %v", err)
	}
	if len(got.Servers) != 1 || got.Servers[0].ID != "srv-2" {
		t.Fatalf("expected only beta-dev (srv-2), got: %+v", got.Servers)
	}

	outByID, _, err := execAICmd(t, homeDir, "srv-1", "--json")
	if err != nil {
		t.Fatalf("dev-vps ai srv-1 --json failed: %v", err)
	}
	if err := json.Unmarshal([]byte(outByID), &got); err != nil {
		t.Fatalf("failed to parse JSON output by ID: %v", err)
	}
	if len(got.Servers) != 1 || got.Servers[0].Name != "alpha-dev" {
		t.Fatalf("expected only alpha-dev (srv-1), got: %+v", got.Servers)
	}

	if _, _, err := execAICmd(t, homeDir, "does-not-exist"); err == nil {
		t.Fatalf("expected error for unknown server target")
	}
}

func TestAICommandFallbackToState(t *testing.T) {
	homeDir, absPriv, _, secretLines := setupAITestEnv(t, func(cfg *config.Config) (provider.Provider, error) {
		return nil, errors.New("api unreachable")
	})

	st, err := config.LoadState(homeDir)
	if err != nil {
		t.Fatalf("LoadState failed: %v", err)
	}
	st.AddServer(config.ServerRecord{
		ID:               "srv-cached-1",
		Name:             "cached-box",
		Provider:         types.ProviderDigitalOcean,
		Region:           "sgp1",
		Size:             "s-2vcpu-4gb",
		IPAddress:        "198.51.100.77",
		PrivateIPAddress: "10.132.1.5",
		Status:           types.StatusActive,
		VolumeIDs:        []string{"vol-cached-1"},
		CreatedAt:        time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC),
	})
	if err := config.SaveState(homeDir, st); err != nil {
		t.Fatalf("SaveState failed: %v", err)
	}

	mdOut, _, err := execAICmd(t, homeDir)
	if err != nil {
		t.Fatalf("dev-vps ai fallback Markdown failed: %v", err)
	}
	assertNoPrivateKeyLeaked(t, mdOut, secretLines)
	for _, want := range []string{
		"Source: cached state",
		"Warning:",
		"api unreachable",
		"cached-box",
		"srv-cached-1",
		"198.51.100.77",
		fmt.Sprintf("ssh -i %s root@198.51.100.77", absPriv),
		"vol-cached-1",
	} {
		if !strings.Contains(mdOut, want) {
			t.Errorf("expected fallback Markdown to contain %q, got:\n%s", want, mdOut)
		}
	}

	jsonOut, _, err := execAICmd(t, homeDir, "--json")
	if err != nil {
		t.Fatalf("dev-vps ai fallback JSON failed: %v", err)
	}
	assertNoPrivateKeyLeaked(t, jsonOut, secretLines)

	var got aiContext
	if err := json.Unmarshal([]byte(jsonOut), &got); err != nil {
		t.Fatalf("failed to parse fallback JSON: %v", err)
	}
	if got.Source != aiSourceState {
		t.Errorf("expected source %q, got %q", aiSourceState, got.Source)
	}
	if !strings.Contains(got.Warning, "api unreachable") {
		t.Errorf("expected warning to contain live error, got %q", got.Warning)
	}
	if len(got.Servers) != 1 || got.Servers[0].Name != "cached-box" {
		t.Fatalf("expected cached-box in fallback servers, got: %+v", got.Servers)
	}
}

func TestAICommandNoServers(t *testing.T) {
	mock := newMockProvider()
	homeDir, _, _, secretLines := setupAITestEnv(t, func(cfg *config.Config) (provider.Provider, error) {
		return mock, nil
	})

	mdOut, _, err := execAICmd(t, homeDir)
	if err != nil {
		t.Fatalf("dev-vps ai (empty) failed: %v", err)
	}
	assertNoPrivateKeyLeaked(t, mdOut, secretLines)

	if !strings.Contains(mdOut, "No active dev servers found") {
		t.Errorf("expected empty-servers message, got:\n%s", mdOut)
	}
	if !strings.Contains(mdOut, "dev-vps create") {
		t.Errorf("expected dev-vps create hint, got:\n%s", mdOut)
	}

	jsonOut, _, err := execAICmd(t, homeDir, "--json")
	if err != nil {
		t.Fatalf("dev-vps ai --json (empty) failed: %v", err)
	}
	var got aiContext
	if err := json.Unmarshal([]byte(jsonOut), &got); err != nil {
		t.Fatalf("failed to parse empty JSON: %v", err)
	}
	if got.Servers == nil || len(got.Servers) != 0 {
		t.Errorf("expected empty non-nil servers slice, got: %#v", got.Servers)
	}
}
