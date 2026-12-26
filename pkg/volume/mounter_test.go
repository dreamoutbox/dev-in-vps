package volume

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dreamoutbox/dev-in-vps/pkg/types"
)

type recordedCall struct {
	args  []string
	stdin string
}

func TestDevicePathAndMountPoint(t *testing.T) {
	if got, want := DevicePath("dev-data"), "/dev/disk/by-id/scsi-0DO_Volume_dev-data"; got != want {
		t.Fatalf("DevicePath() = %q, want %q", got, want)
	}
	if got, want := MountPoint("dev-data"), "/mnt/dev-data"; got != want {
		t.Fatalf("MountPoint() = %q, want %q", got, want)
	}
}

func TestSSHMounterMountValidation(t *testing.T) {
	tests := []struct {
		name       string
		target     SSHTarget
		volumeName string
		fs         types.VolumeFilesystem
	}{
		{
			name:       "empty host",
			target:     SSHTarget{Host: ""},
			volumeName: "dev-data",
			fs:         types.VolumeFSExt4,
		},
		{
			name:       "empty volume name",
			target:     SSHTarget{Host: "203.0.113.10"},
			volumeName: "",
			fs:         types.VolumeFSExt4,
		},
		{
			name:       "volume name with slash",
			target:     SSHTarget{Host: "203.0.113.10"},
			volumeName: "dev/data",
			fs:         types.VolumeFSExt4,
		},
		{
			name:       "volume name with whitespace",
			target:     SSHTarget{Host: "203.0.113.10"},
			volumeName: "dev data",
			fs:         types.VolumeFSExt4,
		},
		{
			name:       "invalid filesystem",
			target:     SSHTarget{Host: "203.0.113.10"},
			volumeName: "dev-data",
			fs:         types.VolumeFilesystem("btrfs"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			m := &SSHMounter{
				Executor: func(ctx context.Context, args []string, stdin string) error {
					called = true
					return nil
				},
				RetryInterval: time.Millisecond,
				SSHTimeout:    50 * time.Millisecond,
			}

			err := m.Mount(context.Background(), tc.target, tc.volumeName, tc.fs)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if called {
				t.Fatalf("expected executor not to be called for %s", tc.name)
			}
		})
	}
}

func TestSSHMounterMountRetriesSSHAndRunsMountScript(t *testing.T) {
	var calls []recordedCall
	m := &SSHMounter{
		Executor: func(ctx context.Context, args []string, stdin string) error {
			calls = append(calls, recordedCall{
				args:  slices.Clone(args),
				stdin: stdin,
			})
			if len(calls) < 3 {
				return errors.New("connection refused")
			}
			return nil
		},
		RetryInterval: time.Millisecond,
		SSHTimeout:    time.Second,
	}

	target := SSHTarget{
		Host:           "203.0.113.10",
		PrivateKeyPath: "/tmp/id_ed25519",
	}

	if err := m.Mount(context.Background(), target, "dev-data", types.VolumeFSXFS); err != nil {
		t.Fatalf("Mount() unexpected error: %v", err)
	}

	if len(calls) != 4 {
		t.Fatalf("got %d executor calls, want 4 (3 readiness probes + 1 mount)", len(calls))
	}

	wantBase := []string{
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=5",
		"-i", "/tmp/id_ed25519",
		"root@203.0.113.10",
	}
	wantProbe := append(slices.Clone(wantBase), "true")
	for i := 0; i < 3; i++ {
		if !slices.Equal(calls[i].args, wantProbe) {
			t.Fatalf("probe %d args = %v, want %v", i, calls[i].args, wantProbe)
		}
		if calls[i].stdin != "" {
			t.Fatalf("probe %d stdin = %q, want empty", i, calls[i].stdin)
		}
	}

	wantMount := append(slices.Clone(wantBase), "bash", "-s", "--", "dev-data", "xfs")
	if !slices.Equal(calls[3].args, wantMount) {
		t.Fatalf("mount args = %v, want %v", calls[3].args, wantMount)
	}
	if calls[3].stdin != mountScript {
		t.Fatalf("mount stdin did not match embedded mount.sh")
	}
}

func TestSSHMounterMountTimesOutWhenSSHUnreachable(t *testing.T) {
	attempts := 0
	m := &SSHMounter{
		Executor: func(ctx context.Context, args []string, stdin string) error {
			attempts++
			return errors.New("connection refused")
		},
		RetryInterval: 5 * time.Millisecond,
		SSHTimeout:    25 * time.Millisecond,
	}

	err := m.Mount(context.Background(), SSHTarget{Host: "203.0.113.10"}, "dev-data", types.VolumeFSExt4)
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded in error chain, got %v", err)
	}
	if !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("expected last error in timeout message, got %q", err.Error())
	}
	if attempts < 1 {
		t.Fatalf("expected at least 1 probe attempt, got %d", attempts)
	}
}

func TestSSHMounterUnmountValidation(t *testing.T) {
	tests := []struct {
		name       string
		target     SSHTarget
		volumeName string
	}{
		{name: "empty host", target: SSHTarget{}, volumeName: "dev-data"},
		{name: "empty volume", target: SSHTarget{Host: "203.0.113.10"}, volumeName: ""},
		{name: "slash in volume", target: SSHTarget{Host: "203.0.113.10"}, volumeName: "a/b"},
		{name: "space in volume", target: SSHTarget{Host: "203.0.113.10"}, volumeName: "a b"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			m := &SSHMounter{
				Executor: func(ctx context.Context, args []string, stdin string) error {
					called = true
					return nil
				},
			}
			if err := m.Unmount(context.Background(), tc.target, tc.volumeName); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if called {
				t.Fatalf("expected executor not to be called for %s", tc.name)
			}
		})
	}
}

func TestSSHMounterUnmountRunsUnmountScript(t *testing.T) {
	var calls []recordedCall
	m := &SSHMounter{
		Executor: func(ctx context.Context, args []string, stdin string) error {
			calls = append(calls, recordedCall{
				args:  slices.Clone(args),
				stdin: stdin,
			})
			return nil
		},
	}

	target := SSHTarget{
		Host: "203.0.113.10",
		User: "ubuntu",
	}

	if err := m.Unmount(context.Background(), target, "dev-data"); err != nil {
		t.Fatalf("Unmount() unexpected error: %v", err)
	}

	if len(calls) != 1 {
		t.Fatalf("got %d executor calls, want 1", len(calls))
	}

	wantArgs := []string{
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=5",
		"ubuntu@203.0.113.10",
		"bash", "-s", "--", "dev-data",
	}
	if !slices.Equal(calls[0].args, wantArgs) {
		t.Fatalf("unmount args = %v, want %v", calls[0].args, wantArgs)
	}
	if calls[0].stdin != unmountScript {
		t.Fatalf("unmount stdin did not match embedded unmount.sh")
	}
}
