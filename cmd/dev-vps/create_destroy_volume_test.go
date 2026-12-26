package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/dreamoutbox/dev-in-vps/pkg/config"
	"github.com/dreamoutbox/dev-in-vps/pkg/provider"
	"github.com/dreamoutbox/dev-in-vps/pkg/types"
	"github.com/dreamoutbox/dev-in-vps/pkg/volume"
)

type failingCreateServerProvider struct {
	*mockProvider
	createServerErr error
}

func (p *failingCreateServerProvider) CreateServer(ctx context.Context, req provider.CreateServerRequest) (*provider.ServerInfo, error) {
	if p.createServerErr != nil {
		return nil, p.createServerErr
	}
	return p.mockProvider.CreateServer(ctx, req)
}

func TestCreateCommandVolumeFlags(t *testing.T) {
	t.Run("attach existing volume in auto mode", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		mock.volumes["vol-existing"] = &provider.VolumeInfo{
			ID:             "vol-existing",
			Name:           "app-data",
			Region:         "nyc1",
			SizeGB:         25,
			FilesystemType: "ext4",
		}

		stdout, _, err := execVolumeCmd(t, homeDir, "create", "--name", "dev-1", "--region", "nyc1", "--size", "s-2vcpu-4gb", "--volume", "app-data")
		if err != nil {
			t.Fatalf("create with --volume failed: %v", err)
		}

		if len(mock.createdReqs) != 1 {
			t.Fatalf("expected 1 CreateServer call, got %d", len(mock.createdReqs))
		}
		if !slices.Equal(mock.createdReqs[0].Volumes, []string{"vol-existing"}) {
			t.Errorf("expected Volumes=[vol-existing], got %v", mock.createdReqs[0].Volumes)
		}
		if len(mounter.mountCalls) != 1 {
			t.Fatalf("expected 1 mount call, got %d", len(mounter.mountCalls))
		}
		call := mounter.mountCalls[0]
		if call.VolumeName != "app-data" || call.FS != types.VolumeFSExt4 || call.Target.Host != "198.51.100.25" {
			t.Errorf("unexpected mount call: %+v", call)
		}
		if !strings.Contains(stdout, "app-data") || !strings.Contains(stdout, volume.MountPoint("app-data")) {
			t.Errorf("expected attached volume summary in stdout:\n%s", stdout)
		}

		st, err := config.LoadState(homeDir)
		if err != nil {
			t.Fatalf("LoadState failed: %v", err)
		}
		rec, found := st.GetServer("dev-1")
		if !found {
			t.Fatalf("expected dev-1 in local state")
		}
		if !slices.Contains(rec.VolumeIDs, "vol-existing") {
			t.Errorf("expected VolumeIDs to contain vol-existing, got %v", rec.VolumeIDs)
		}
	})

	t.Run("create new volume with default name and auto mount", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		stdout, _, err := execVolumeCmd(t, homeDir, "create", "--name", "dev-2", "--region", "nyc1", "--size", "s-2vcpu-4gb", "--new-volume-size", "30")
		if err != nil {
			t.Fatalf("create with --new-volume-size failed: %v", err)
		}

		vol := mock.volumes["vol-dev-2-data"]
		if vol == nil {
			t.Fatalf("expected volume vol-dev-2-data to be created, got %v", mock.volumes)
		}
		if vol.SizeGB != 30 || vol.Region != "nyc1" || vol.FilesystemType != types.VolumeFSExt4.String() {
			t.Errorf("unexpected created volume: %+v", vol)
		}
		if len(mock.createdReqs) != 1 || !slices.Equal(mock.createdReqs[0].Volumes, []string{vol.ID}) {
			t.Errorf("expected CreateServerRequest.Volumes=[%s], got %+v", vol.ID, mock.createdReqs)
		}
		if len(mounter.mountCalls) != 1 || mounter.mountCalls[0].VolumeName != "dev-2-data" {
			t.Errorf("expected mount call for dev-2-data, got %+v", mounter.mountCalls)
		}
		if !strings.Contains(stdout, "dev-2-data") || !strings.Contains(stdout, "30 GB") {
			t.Errorf("expected volume info in stdout:\n%s", stdout)
		}
	})

	t.Run("create new volume in manual mode skips mounter and prints hint", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		stdout, _, err := execVolumeCmd(t, homeDir,
			"create",
			"--name", "dev-3",
			"--region", "sfo3",
			"--size", "s-2vcpu-4gb",
			"--new-volume-size", "20",
			"--new-volume-name", "raw-store",
			"--volume-mount", "manual",
		)
		if err != nil {
			t.Fatalf("create manual volume failed: %v", err)
		}

		vol := mock.volumes["vol-raw-store"]
		if vol == nil {
			t.Fatalf("expected volume raw-store to be created")
		}
		if vol.FilesystemType != "" {
			t.Errorf("expected empty filesystem for manual mode, got %q", vol.FilesystemType)
		}
		if len(mounter.mountCalls) != 0 {
			t.Errorf("expected no mount calls in manual mode, got %d", len(mounter.mountCalls))
		}
		if !strings.Contains(stdout, volume.DevicePath("raw-store")) || !strings.Contains(stdout, "manual") {
			t.Errorf("expected manual instructions and summary in stdout:\n%s", stdout)
		}
	})

	t.Run("no-volume creates no volume", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		_, _, err := execVolumeCmd(t, homeDir, "create", "--name", "dev-4", "--region", "nyc1", "--size", "s-2vcpu-4gb", "--no-volume")
		if err != nil {
			t.Fatalf("create with --no-volume failed: %v", err)
		}
		if len(mock.volumes) != 0 {
			t.Errorf("expected no volumes created, got %v", mock.volumes)
		}
		if len(mock.createdReqs) != 1 || len(mock.createdReqs[0].Volumes) != 0 {
			t.Errorf("expected no attached volumes in request, got %+v", mock.createdReqs)
		}
		if len(mounter.mountCalls) != 0 {
			t.Errorf("expected no mount calls, got %d", len(mounter.mountCalls))
		}
	})

	t.Run("flag conflicts fail before any API call", func(t *testing.T) {
		cases := []struct {
			name string
			args []string
		}{
			{
				name: "volume with new-volume-size",
				args: []string{"create", "--name", "c1", "--region", "nyc1", "--size", "s-2vcpu-4gb", "--volume", "v1", "--new-volume-size", "10"},
			},
			{
				name: "no-volume with volume",
				args: []string{"create", "--name", "c2", "--region", "nyc1", "--size", "s-2vcpu-4gb", "--no-volume", "--volume", "v1"},
			},
			{
				name: "no-volume with new-volume-size",
				args: []string{"create", "--name", "c3", "--region", "nyc1", "--size", "s-2vcpu-4gb", "--no-volume", "--new-volume-size", "10"},
			},
			{
				name: "manual mount with explicit volume-fs",
				args: []string{"create", "--name", "c4", "--region", "nyc1", "--size", "s-2vcpu-4gb", "--new-volume-size", "10", "--volume-mount", "manual", "--volume-fs", "xfs"},
			},
			{
				name: "new-volume-name without new-volume-size",
				args: []string{"create", "--name", "c5", "--region", "nyc1", "--size", "s-2vcpu-4gb", "--new-volume-name", "orphan"},
			},
			{
				name: "invalid volume size zero",
				args: []string{"create", "--name", "c6", "--region", "nyc1", "--size", "s-2vcpu-4gb", "--new-volume-size", "0"},
			},
			{
				name: "invalid volume size above max",
				args: []string{"create", "--name", "c7", "--region", "nyc1", "--size", "s-2vcpu-4gb", "--new-volume-size", "16001"},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				mock := newMockProvider()
				mounter := &fakeVolumeMounter{}
				homeDir := setupVolumeTestEnv(t, mock, mounter)

				_, _, err := execVolumeCmd(t, homeDir, tc.args...)
				if err == nil {
					t.Fatalf("expected conflict/validation error for %s", tc.name)
				}
				if len(mock.callLog) != 0 || len(mock.createdReqs) != 0 {
					t.Errorf("expected no provider calls, got callLog=%v createdReqs=%d", mock.callLog, len(mock.createdReqs))
				}
			})
		}
	})

	t.Run("rejects existing volume region mismatch before CreateServer", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		mock.volumes["vol-sfo"] = &provider.VolumeInfo{ID: "vol-sfo", Name: "sfo-data", Region: "sfo3", SizeGB: 10}

		_, _, err := execVolumeCmd(t, homeDir, "create", "--name", "nyc-dev", "--region", "nyc1", "--size", "s-2vcpu-4gb", "--volume", "sfo-data")
		if err == nil {
			t.Fatalf("expected region mismatch error")
		}
		if len(mock.createdReqs) != 0 {
			t.Errorf("CreateServer must not be called on region mismatch")
		}
	})

	t.Run("rejects already-attached existing volume before CreateServer", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		mock.volumes["vol-busy"] = &provider.VolumeInfo{ID: "vol-busy", Name: "busy-data", Region: "nyc1", SizeGB: 10, DropletIDs: []string{"srv-other"}}

		_, _, err := execVolumeCmd(t, homeDir, "create", "--name", "nyc-dev", "--region", "nyc1", "--size", "s-2vcpu-4gb", "--volume", "busy-data")
		if err == nil {
			t.Fatalf("expected already-attached error")
		}
		if len(mock.createdReqs) != 0 {
			t.Errorf("CreateServer must not be called for already-attached volume")
		}
	})

	t.Run("mount failure warns and succeeds with retry command", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{mountErr: errors.New("ssh unreachable")}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		_, stderr, err := execVolumeCmd(t, homeDir, "create", "--name", "warn-dev", "--region", "nyc1", "--size", "s-2vcpu-4gb", "--new-volume-size", "15")
		if err != nil {
			t.Fatalf("expected create to succeed despite mount failure, got: %v", err)
		}
		if !strings.Contains(stderr, "Warning") || !strings.Contains(stderr, "dev-vps volume mount warn-dev-data warn-dev") {
			t.Errorf("expected warning and retry command in stderr:\n%s", stderr)
		}
	})

	t.Run("droplet creation failure preserves newly created volume", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)
		providerFactory = func(cfg *config.Config) (provider.Provider, error) {
			return &failingCreateServerProvider{
				mockProvider:    mock,
				createServerErr: errors.New("quota exceeded"),
			}, nil
		}

		_, _, err := execVolumeCmd(t, homeDir, "create", "--name", "fail-dev", "--region", "nyc1", "--size", "s-2vcpu-4gb", "--new-volume-size", "12")
		if err == nil {
			t.Fatalf("expected create error when CreateServer fails")
		}
		if _, exists := mock.volumes["vol-fail-dev-data"]; !exists {
			t.Errorf("expected newly created volume to be preserved")
		}
		if slices.Contains(mock.callLog, "DeleteVolume:vol-fail-dev-data") {
			t.Errorf("DeleteVolume must never be called silently on CreateServer failure")
		}
		if !strings.Contains(err.Error(), "fail-dev-data") || !strings.Contains(err.Error(), "dev-vps volume delete fail-dev-data") {
			t.Errorf("expected error to mention volume and delete command, got: %v", err)
		}
	})
}

func TestDestroyCommandVolumeHandling(t *testing.T) {
	t.Run("default destroy keeps volumes and prints surviving names", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		seedServer(t, homeDir, mock, "srv-1", "keep-vol-box", "nyc1", "203.0.113.10")
		mock.volumes["vol-1"] = &provider.VolumeInfo{
			ID:         "vol-1",
			Name:       "precious-data",
			Region:     "nyc1",
			SizeGB:     50,
			DropletIDs: []string{"srv-1"},
		}

		stdout, _, err := execVolumeCmd(t, homeDir, "destroy", "keep-vol-box", "-y")
		if err != nil {
			t.Fatalf("destroy failed: %v", err)
		}
		if _, exists := mock.volumes["vol-1"]; !exists {
			t.Errorf("expected vol-1 to survive default destroy")
		}
		if slices.Contains(mock.callLog, "DeleteVolume:vol-1") {
			t.Errorf("default destroy must never call DeleteVolume, got %v", mock.callLog)
		}
		if !strings.Contains(stdout, "precious-data") || !strings.Contains(stdout, "dev-vps volume delete") {
			t.Errorf("expected surviving volume notice in stdout:\n%s", stdout)
		}
	})

	t.Run("destroy with --delete-volumes deletes attached volumes after server", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		seedServer(t, homeDir, mock, "srv-2", "wipe-box", "nyc1", "203.0.113.11")
		mock.volumes["vol-2"] = &provider.VolumeInfo{
			ID:         "vol-2",
			Name:       "temp-data",
			Region:     "nyc1",
			SizeGB:     20,
			DropletIDs: []string{"srv-2"},
		}

		stdout, _, err := execVolumeCmd(t, homeDir, "destroy", "wipe-box", "--delete-volumes", "-y")
		if err != nil {
			t.Fatalf("destroy --delete-volumes failed: %v", err)
		}
		if _, exists := mock.volumes["vol-2"]; exists {
			t.Errorf("expected vol-2 to be deleted")
		}
		deleteSrvIdx := slices.Index(mock.callLog, "DeleteServer:srv-2")
		deleteVolIdx := slices.Index(mock.callLog, "DeleteVolume:vol-2")
		if deleteSrvIdx < 0 || deleteVolIdx < 0 {
			t.Fatalf("expected both DeleteServer and DeleteVolume in callLog, got %v", mock.callLog)
		}
		if deleteVolIdx < deleteSrvIdx {
			t.Errorf("expected DeleteVolume after DeleteServer, got %v", mock.callLog)
		}
		if !strings.Contains(stdout, "Deleted volume temp-data") {
			t.Errorf("expected deleted volume confirmation in stdout:\n%s", stdout)
		}
	})

	t.Run("non-interactive destroy --delete-volumes without -y fails safely", func(t *testing.T) {
		mock := newMockProvider()
		mounter := &fakeVolumeMounter{}
		homeDir := setupVolumeTestEnv(t, mock, mounter)

		seedServer(t, homeDir, mock, "srv-3", "safe-box", "nyc1", "203.0.113.12")
		mock.volumes["vol-3"] = &provider.VolumeInfo{
			ID:         "vol-3",
			Name:       "safe-data",
			Region:     "nyc1",
			SizeGB:     20,
			DropletIDs: []string{"srv-3"},
		}

		_, _, err := execVolumeCmd(t, homeDir, "destroy", "safe-box", "--delete-volumes")
		if err == nil {
			t.Fatalf("expected confirmation-required error")
		}
		if len(mock.callLog) != 0 {
			t.Errorf("expected no provider calls when confirmation missing, got %v", mock.callLog)
		}
		if _, exists := mock.servers["srv-3"]; !exists {
			t.Errorf("expected server to remain untouched")
		}
		if _, exists := mock.volumes["vol-3"]; !exists {
			t.Errorf("expected volume to remain untouched")
		}
	})
}
