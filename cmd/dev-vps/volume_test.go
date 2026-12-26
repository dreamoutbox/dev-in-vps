package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dreamoutbox/dev-in-vps/pkg/config"
	"github.com/dreamoutbox/dev-in-vps/pkg/provider"
	"github.com/dreamoutbox/dev-in-vps/pkg/types"
	"github.com/dreamoutbox/dev-in-vps/pkg/volume"
)

type volumeMountCall struct {
	Target     volume.SSHTarget
	VolumeName string
	FS         types.VolumeFilesystem
}

type volumeUnmountCall struct {
	Target     volume.SSHTarget
	VolumeName string
}

type fakeVolumeMounter struct {
	mountCalls   []volumeMountCall
	unmountCalls []volumeUnmountCall
	mountErr     error
	unmountErr   error
}

func (f *fakeVolumeMounter) Mount(ctx context.Context, target volume.SSHTarget, volumeName string, fs types.VolumeFilesystem) error {
	f.mountCalls = append(f.mountCalls, volumeMountCall{
		Target:     target,
		VolumeName: volumeName,
		FS:         fs,
	})
	return f.mountErr
}

func (f *fakeVolumeMounter) Unmount(ctx context.Context, target volume.SSHTarget, volumeName string) error {
	f.unmountCalls = append(f.unmountCalls, volumeUnmountCall{
		Target:     target,
		VolumeName: volumeName,
	})
	return f.unmountErr
}

func setupVolumeTestEnv(t *testing.T, mock *mockProvider, mounter *fakeVolumeMounter) string {
	t.Helper()

	tempDir := filepath.Join(t.TempDir(), "dev-vps-home")
	if err := config.InitStorage(tempDir); err != nil {
		t.Fatalf("InitStorage failed: %v", err)
	}

	oldProvFactory := providerFactory
	oldMounterFactory := volumeMounterFactory
	providerFactory = func(cfg *config.Config) (provider.Provider, error) { return mock, nil }
	volumeMounterFactory = func() volume.Mounter { return mounter }

	t.Cleanup(func() {
		providerFactory = oldProvFactory
		volumeMounterFactory = oldMounterFactory
		customBaseDir = ""
	})

	return tempDir
}

func execVolumeCmd(t *testing.T, homeDir string, args ...string) (string, string, error) {
	t.Helper()

	cmd := newRootCmd()
	outBuf := new(bytes.Buffer)
	errBuf := new(bytes.Buffer)
	cmd.SetOut(outBuf)
	cmd.SetErr(errBuf)
	fullArgs := append([]string{"--home-dir", homeDir}, args...)
	cmd.SetArgs(fullArgs)

	err := cmd.Execute()
	return outBuf.String(), errBuf.String(), err
}

func seedServer(t *testing.T, homeDir string, mock *mockProvider, id, name, region, ip string) {
	t.Helper()

	mock.servers[id] = &provider.ServerInfo{
		ID:        id,
		Name:      name,
		Provider:  types.ProviderDigitalOcean,
		Region:    region,
		Size:      "s-2vcpu-4gb",
		IPAddress: ip,
		Status:    types.StatusActive,
		CreatedAt: time.Now(),
	}

	st, err := config.LoadState(homeDir)
	if err != nil {
		t.Fatalf("LoadState failed: %v", err)
	}
	st.AddServer(ServerInfoToRecord(*mock.servers[id]))
	if err := config.SaveState(homeDir, st); err != nil {
		t.Fatalf("SaveState failed: %v", err)
	}
}

func TestVolumeHelpListsAllSubcommands(t *testing.T) {
	mock := newMockProvider()
	mounter := &fakeVolumeMounter{}
	homeDir := setupVolumeTestEnv(t, mock, mounter)

	stdout, _, err := execVolumeCmd(t, homeDir, "volume", "--help")
	if err != nil {
		t.Fatalf("volume --help failed: %v", err)
	}

	for _, sub := range []string{"create", "list", "attach", "mount", "detach", "resize", "delete"} {
		if !strings.Contains(stdout, sub) {
			t.Errorf("expected volume --help output to list %q, got:\n%s", sub, stdout)
		}
	}
}

func TestVolumeCreateCommand(t *testing.T) {
	t.Run("ext4 auto mode", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		stdout, _, err := execVolumeCmd(t, homeDir, "volume", "create", "--name", "data-ext4", "--size", "25", "--region", "nyc1")
		if err != nil {
			t.Fatalf("volume create failed: %v", err)
		}

		vol := mock.volumes["vol-data-ext4"]
		if vol == nil {
			t.Fatalf("expected volume to be created in mock provider")
		}
		if vol.FilesystemType != types.VolumeFSExt4.String() || vol.SizeGB != 25 || vol.Region != "nyc1" {
			t.Errorf("unexpected volume metadata: %+v", vol)
		}
		if !strings.Contains(stdout, "data-ext4") || !strings.Contains(stdout, "ext4") || !strings.Contains(stdout, "auto") {
			t.Errorf("unexpected stdout:\n%s", stdout)
		}
	})

	t.Run("xfs auto mode", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		_, _, err := execVolumeCmd(t, homeDir, "volume", "create", "--name", "data-xfs", "--size", "40", "--region", "sfo3", "--fs", "xfs")
		if err != nil {
			t.Fatalf("volume create xfs failed: %v", err)
		}

		vol := mock.volumes["vol-data-xfs"]
		if vol == nil {
			t.Fatalf("expected xfs volume to be created")
		}
		if vol.FilesystemType != types.VolumeFSXFS.String() {
			t.Errorf("expected filesystem xfs, got %q", vol.FilesystemType)
		}
	})

	t.Run("manual mode creates unformatted volume", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		stdout, _, err := execVolumeCmd(t, homeDir, "volume", "create", "--name", "data-raw", "--size", "15", "--region", "nyc1", "--mount", "manual")
		if err != nil {
			t.Fatalf("volume create manual failed: %v", err)
		}

		vol := mock.volumes["vol-data-raw"]
		if vol == nil {
			t.Fatalf("expected manual volume to be created")
		}
		if vol.FilesystemType != "" {
			t.Errorf("expected empty filesystem for manual mode, got %q", vol.FilesystemType)
		}
		if !strings.Contains(stdout, "unformatted") || !strings.Contains(stdout, "manual") {
			t.Errorf("expected unformatted and manual in output:\n%s", stdout)
		}
	})

	t.Run("rejects --fs with --mount manual", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		_, _, err := execVolumeCmd(t, homeDir, "volume", "create", "--name", "bad", "--size", "10", "--region", "nyc1", "--mount", "manual", "--fs", "xfs")
		if err == nil {
			t.Fatalf("expected error when combining --mount manual and --fs xfs")
		}
		if len(mock.callLog) != 0 {
			t.Errorf("expected no provider calls on conflict, got %v", mock.callLog)
		}
	})

	t.Run("rejects invalid sizes before API call", func(t *testing.T) {
		for _, badSize := range []string{"0", "16001"} {
			mock := newMockProvider()
			mounter := &fakeVolumeMounter{}
			homeDir := setupVolumeTestEnv(t, mock, mounter)

			_, _, err := execVolumeCmd(t, homeDir, "volume", "create", "--name", "bad-size", "--size", badSize, "--region", "nyc1")
			if err == nil {
				t.Fatalf("expected error for invalid size %s", badSize)
			}
			if len(mock.callLog) != 0 {
				t.Errorf("expected no provider calls for size %s, got %v", badSize, mock.callLog)
			}
		}
	})

	t.Run("rejects missing --size in non-interactive mode", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		_, _, err := execVolumeCmd(t, homeDir, "volume", "create", "--name", "no-size", "--region", "nyc1")
		if err == nil {
			t.Fatalf("expected error when --size omitted in non-interactive mode")
		}
		if !strings.Contains(err.Error(), "--size") {
			t.Errorf("expected error to mention --size, got: %v", err)
		}
		if len(mock.callLog) != 0 {
			t.Errorf("expected no provider calls, got %v", mock.callLog)
		}
	})
}

func TestVolumeListCommand(t *testing.T) {
	mock := newMockProvider()
	mounter := &fakeVolumeMounter{}
	homeDir := setupVolumeTestEnv(t, mock, mounter)

	seedServer(t, homeDir, mock, "srv-1", "web-box", "nyc1", "203.0.113.10")
	mock.volumes["vol-1"] = &provider.VolumeInfo{
		ID:             "vol-1",
		Name:           "app-data",
		Region:         "nyc1",
		SizeGB:         30,
		FilesystemType: "ext4",
		DropletIDs:     []string{"srv-1"},
	}
	mock.volumes["vol-2"] = &provider.VolumeInfo{
		ID:             "vol-2",
		Name:           "raw-disk",
		Region:         "sfo3",
		SizeGB:         10,
		FilesystemType: "",
	}

	t.Run("table output", func(t *testing.T) {
		stdout, _, err := execVolumeCmd(t, homeDir, "volume", "list")
		if err != nil {
			t.Fatalf("volume list failed: %v", err)
		}

		for _, want := range []string{"NAME", "ID", "REGION", "SIZE", "FILESYSTEM", "ATTACHED TO", "app-data", "web-box", "raw-disk", "unformatted"} {
			if !strings.Contains(stdout, want) {
				t.Errorf("expected table output to contain %q, got:\n%s", want, stdout)
			}
		}
	})

	t.Run("json output", func(t *testing.T) {
		stdout, _, err := execVolumeCmd(t, homeDir, "volume", "list", "--json")
		if err != nil {
			t.Fatalf("volume list --json failed: %v", err)
		}

		var got []provider.VolumeInfo
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("failed to decode JSON output: %v\n%s", err, stdout)
		}
		if len(got) != 2 {
			t.Fatalf("expected 2 volumes in JSON output, got %d", len(got))
		}
	})
}

func TestVolumeAttachCommand(t *testing.T) {
	t.Run("region mismatch fails without calling AttachVolume", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		seedServer(t, homeDir, mock, "srv-1", "nyc-box", "nyc1", "203.0.113.10")
		mock.volumes["vol-1"] = &provider.VolumeInfo{ID: "vol-1", Name: "sfo-vol", Region: "sfo3", SizeGB: 10}

		_, _, err := execVolumeCmd(t, homeDir, "volume", "attach", "sfo-vol", "nyc-box")
		if err == nil {
			t.Fatalf("expected region mismatch error")
		}
		if slices.Contains(mock.callLog, "AttachVolume:vol-1:srv-1") {
			t.Errorf("AttachVolume must not be called on region mismatch")
		}
	})

	t.Run("auto mode mounts and updates state", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		seedServer(t, homeDir, mock, "srv-1", "dev-box", "nyc1", "203.0.113.10")
		mock.volumes["vol-1"] = &provider.VolumeInfo{ID: "vol-1", Name: "data", Region: "nyc1", SizeGB: 20, FilesystemType: "ext4"}

		stdout, _, err := execVolumeCmd(t, homeDir, "volume", "attach", "data", "dev-box")
		if err != nil {
			t.Fatalf("volume attach failed: %v", err)
		}
		if len(mounter.mountCalls) != 1 {
			t.Fatalf("expected 1 mount call, got %d", len(mounter.mountCalls))
		}
		call := mounter.mountCalls[0]
		if call.Target.Host != "203.0.113.10" || call.VolumeName != "data" || call.FS != types.VolumeFSExt4 {
			t.Errorf("unexpected mount call: %+v", call)
		}
		if !strings.Contains(stdout, volume.MountPoint("data")) {
			t.Errorf("expected mount path in stdout:\n%s", stdout)
		}

		st, err := config.LoadState(homeDir)
		if err != nil {
			t.Fatalf("LoadState failed: %v", err)
		}
		rec, _ := st.GetServer("srv-1")
		if !slices.Contains(rec.VolumeIDs, "vol-1") {
			t.Errorf("expected state VolumeIDs to include vol-1, got %v", rec.VolumeIDs)
		}
	})

	t.Run("manual mode skips mounter and prints instructions", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		seedServer(t, homeDir, mock, "srv-1", "dev-box", "nyc1", "203.0.113.10")
		mock.volumes["vol-1"] = &provider.VolumeInfo{ID: "vol-1", Name: "raw", Region: "nyc1", SizeGB: 20}

		stdout, _, err := execVolumeCmd(t, homeDir, "volume", "attach", "raw", "dev-box", "--mount", "manual")
		if err != nil {
			t.Fatalf("volume attach manual failed: %v", err)
		}
		if len(mounter.mountCalls) != 0 {
			t.Errorf("expected mounter not to be called in manual mode, got %d calls", len(mounter.mountCalls))
		}
		if !strings.Contains(stdout, volume.DevicePath("raw")) || !strings.Contains(stdout, "mkfs.ext4") {
			t.Errorf("expected manual instructions in stdout:\n%s", stdout)
		}
	})

	t.Run("mount failure warns and succeeds", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{mountErr: errors.New("ssh timeout")}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		seedServer(t, homeDir, mock, "srv-1", "dev-box", "nyc1", "203.0.113.10")
		mock.volumes["vol-1"] = &provider.VolumeInfo{ID: "vol-1", Name: "data", Region: "nyc1", SizeGB: 20}

		_, stderr, err := execVolumeCmd(t, homeDir, "volume", "attach", "data", "dev-box")
		if err != nil {
			t.Fatalf("expected attach to succeed despite mount failure, got: %v", err)
		}
		if !strings.Contains(stderr, "Warning") || !strings.Contains(stderr, "dev-vps volume mount data dev-box") {
			t.Errorf("expected warning and retry command in stderr:\n%s", stderr)
		}
	})

	t.Run("preserves existing filesystem with warning when --fs differs", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		seedServer(t, homeDir, mock, "srv-1", "dev-box", "nyc1", "203.0.113.10")
		mock.volumes["vol-1"] = &provider.VolumeInfo{ID: "vol-1", Name: "data", Region: "nyc1", SizeGB: 20, FilesystemType: "xfs"}

		_, stderr, err := execVolumeCmd(t, homeDir, "volume", "attach", "data", "dev-box", "--fs", "ext4")
		if err != nil {
			t.Fatalf("volume attach failed: %v", err)
		}
		if len(mounter.mountCalls) != 1 || mounter.mountCalls[0].FS != types.VolumeFSXFS {
			t.Fatalf("expected mount to preserve xfs, got %+v", mounter.mountCalls)
		}
		if !strings.Contains(stderr, "Warning") || !strings.Contains(stderr, "xfs") {
			t.Errorf("expected warning about preserving xfs in stderr:\n%s", stderr)
		}
	})
}

func TestVolumeMountCommand(t *testing.T) {
	t.Run("auto-resolves single attached server", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		seedServer(t, homeDir, mock, "srv-1", "dev-box", "nyc1", "203.0.113.10")
		mock.volumes["vol-1"] = &provider.VolumeInfo{
			ID:             "vol-1",
			Name:           "data",
			Region:         "nyc1",
			SizeGB:         20,
			FilesystemType: "ext4",
			DropletIDs:     []string{"srv-1"},
		}

		stdout, _, err := execVolumeCmd(t, homeDir, "volume", "mount", "data")
		if err != nil {
			t.Fatalf("volume mount failed: %v", err)
		}
		if len(mounter.mountCalls) != 1 {
			t.Fatalf("expected 1 mount call, got %d", len(mounter.mountCalls))
		}
		if !strings.Contains(stdout, volume.MountPoint("data")) {
			t.Errorf("expected mount path in output:\n%s", stdout)
		}
	})

	t.Run("fails when volume is unattached", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		mock.volumes["vol-1"] = &provider.VolumeInfo{ID: "vol-1", Name: "data", Region: "nyc1", SizeGB: 20}

		_, _, err := execVolumeCmd(t, homeDir, "volume", "mount", "data")
		if err == nil {
			t.Fatalf("expected error mounting unattached volume")
		}
		if !strings.Contains(err.Error(), "not attached") {
			t.Errorf("expected 'not attached' error, got: %v", err)
		}
	})
}

func TestVolumeDetachCommand(t *testing.T) {
	t.Run("unmounts first then detaches and updates state", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		seedServer(t, homeDir, mock, "srv-1", "dev-box", "nyc1", "203.0.113.10")
		mock.servers["srv-1"].VolumeIDs = []string{"vol-1"}
		st, _ := config.LoadState(homeDir)
		st.AddVolumeToServer("srv-1", "vol-1")
		_ = config.SaveState(homeDir, st)

		mock.volumes["vol-1"] = &provider.VolumeInfo{
			ID:         "vol-1",
			Name:       "data",
			Region:     "nyc1",
			SizeGB:     20,
			DropletIDs: []string{"srv-1"},
		}

		_, _, err := execVolumeCmd(t, homeDir, "volume", "detach", "data")
		if err != nil {
			t.Fatalf("volume detach failed: %v", err)
		}
		if len(mounter.unmountCalls) != 1 || mounter.unmountCalls[0].VolumeName != "data" {
			t.Errorf("expected unmount call before detach, got %+v", mounter.unmountCalls)
		}
		if !slices.Contains(mock.callLog, "DetachVolume:vol-1:srv-1") {
			t.Errorf("expected DetachVolume call, got %v", mock.callLog)
		}

		updated, _ := config.LoadState(homeDir)
		rec, _ := updated.GetServer("srv-1")
		if slices.Contains(rec.VolumeIDs, "vol-1") {
			t.Errorf("expected vol-1 to be removed from state, got %v", rec.VolumeIDs)
		}
	})

	t.Run("unmount failure without -y fails without detaching", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{unmountErr: errors.New("ssh failed")}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		seedServer(t, homeDir, mock, "srv-1", "dev-box", "nyc1", "203.0.113.10")
		mock.volumes["vol-1"] = &provider.VolumeInfo{
			ID:         "vol-1",
			Name:       "data",
			Region:     "nyc1",
			SizeGB:     20,
			DropletIDs: []string{"srv-1"},
		}

		_, stderr, err := execVolumeCmd(t, homeDir, "volume", "detach", "data")
		if err == nil {
			t.Fatalf("expected error when unmount fails without -y")
		}
		if !strings.Contains(stderr, "Warning") {
			t.Errorf("expected warning in stderr:\n%s", stderr)
		}
		if slices.Contains(mock.callLog, "DetachVolume:vol-1:srv-1") {
			t.Errorf("DetachVolume must not be called when unmount fails without -y")
		}
	})

	t.Run("unmount failure with -y detaches anyway", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{unmountErr: errors.New("ssh failed")}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		seedServer(t, homeDir, mock, "srv-1", "dev-box", "nyc1", "203.0.113.10")
		mock.volumes["vol-1"] = &provider.VolumeInfo{
			ID:         "vol-1",
			Name:       "data",
			Region:     "nyc1",
			SizeGB:     20,
			DropletIDs: []string{"srv-1"},
		}

		_, stderr, err := execVolumeCmd(t, homeDir, "volume", "detach", "data", "-y")
		if err != nil {
			t.Fatalf("expected detach with -y to succeed, got: %v", err)
		}
		if !strings.Contains(stderr, "Warning") {
			t.Errorf("expected warning in stderr:\n%s", stderr)
		}
		if !slices.Contains(mock.callLog, "DetachVolume:vol-1:srv-1") {
			t.Errorf("expected DetachVolume call, got %v", mock.callLog)
		}
	})
}

func TestVolumeResizeCommand(t *testing.T) {
	t.Run("grow ext4 prints resize2fs hint", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		mock.volumes["vol-1"] = &provider.VolumeInfo{ID: "vol-1", Name: "data-ext4", Region: "nyc1", SizeGB: 10, FilesystemType: "ext4"}

		stdout, _, err := execVolumeCmd(t, homeDir, "volume", "resize", "data-ext4", "--size", "30")
		if err != nil {
			t.Fatalf("volume resize failed: %v", err)
		}
		if mock.volumes["vol-1"].SizeGB != 30 {
			t.Errorf("expected size 30, got %d", mock.volumes["vol-1"].SizeGB)
		}
		if !strings.Contains(stdout, "resize2fs") {
			t.Errorf("expected resize2fs hint in stdout:\n%s", stdout)
		}
	})

	t.Run("grow xfs prints xfs_growfs hint", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		mock.volumes["vol-1"] = &provider.VolumeInfo{ID: "vol-1", Name: "data-xfs", Region: "nyc1", SizeGB: 10, FilesystemType: "xfs"}

		stdout, _, err := execVolumeCmd(t, homeDir, "volume", "resize", "data-xfs", "--size", "50")
		if err != nil {
			t.Fatalf("volume resize failed: %v", err)
		}
		if !strings.Contains(stdout, "xfs_growfs") {
			t.Errorf("expected xfs_growfs hint in stdout:\n%s", stdout)
		}
	})

	t.Run("rejects shrink or equal size before ResizeVolume call", func(t *testing.T) {
		for _, target := range []string{"10", "5"} {
			mock := newMockProvider()
			mounter := &fakeVolumeMounter{}
			homeDir := setupVolumeTestEnv(t, mock, mounter)

			mock.volumes["vol-1"] = &provider.VolumeInfo{ID: "vol-1", Name: "data", Region: "nyc1", SizeGB: 10}

			_, _, err := execVolumeCmd(t, homeDir, "volume", "resize", "data", "--size", target)
			if err == nil {
				t.Fatalf("expected error for target size %s", target)
			}
			if slices.Contains(mock.callLog, "ResizeVolume:vol-1") {
				t.Errorf("ResizeVolume must not be called for size %s", target)
			}
		}
	})
}

func TestVolumeDeleteCommand(t *testing.T) {
	t.Run("refuses while attached", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		mock.volumes["vol-1"] = &provider.VolumeInfo{ID: "vol-1", Name: "data", Region: "nyc1", SizeGB: 10, DropletIDs: []string{"srv-1"}}

		_, _, err := execVolumeCmd(t, homeDir, "volume", "delete", "data", "-y")
		if err == nil {
			t.Fatalf("expected error deleting attached volume")
		}
		if slices.Contains(mock.callLog, "DeleteVolume:vol-1") {
			t.Errorf("DeleteVolume must not be called while attached")
		}
	})

	t.Run("requires -y in non-interactive mode", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		mock.volumes["vol-1"] = &provider.VolumeInfo{ID: "vol-1", Name: "data", Region: "nyc1", SizeGB: 10}

		_, _, err := execVolumeCmd(t, homeDir, "volume", "delete", "data")
		if err == nil {
			t.Fatalf("expected error deleting without -y in non-interactive mode")
		}
		if slices.Contains(mock.callLog, "DeleteVolume:vol-1") {
			t.Errorf("DeleteVolume must not be called without confirmation")
		}
	})

	t.Run("deletes detached volume with -y", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		mock.volumes["vol-1"] = &provider.VolumeInfo{ID: "vol-1", Name: "data", Region: "nyc1", SizeGB: 10}

		_, _, err := execVolumeCmd(t, homeDir, "volume", "delete", "data", "-y")
		if err != nil {
			t.Fatalf("volume delete -y failed: %v", err)
		}
		if _, exists := mock.volumes["vol-1"]; exists {
			t.Errorf("expected vol-1 to be deleted")
		}
	})
}
