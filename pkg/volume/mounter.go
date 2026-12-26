package volume

import (
	"context"
	_ "embed"
	"fmt"
	"os/exec"
	"strings"
	"time"
	"unicode"

	"github.com/dreamoutbox/dev-in-vps/pkg/types"
)

//go:embed mount.sh
var mountScript string

//go:embed unmount.sh
var unmountScript string

const (
	defaultSSHUser       = "root"
	defaultRetryInterval = 3 * time.Second
	defaultSSHTimeout    = 90 * time.Second
)

// SSHTarget describes the remote host and credentials used to execute SSH commands.
type SSHTarget struct {
	Host           string
	User           string
	PrivateKeyPath string
}

// ScriptExecutor runs an SSH invocation with the given CLI arguments and stdin content.
type ScriptExecutor func(ctx context.Context, args []string, stdin string) error

// Mounter formats, mounts, and unmounts block storage volumes on remote servers.
type Mounter interface {
	// Mount waits for SSH readiness and runs the idempotent mount script on target.
	Mount(ctx context.Context, target SSHTarget, volumeName string, fs types.VolumeFilesystem) error
	// Unmount removes the fstab entry and unmounts the volume on target.
	Unmount(ctx context.Context, target SSHTarget, volumeName string) error
}

// SSHMounter implements Mounter by piping embedded shell scripts over the ssh CLI.
type SSHMounter struct {
	Executor      ScriptExecutor
	RetryInterval time.Duration
	SSHTimeout    time.Duration
}

// NewSSHMounter returns an SSHMounter configured with the default ssh CLI executor and timeouts.
//
// Returns:
//   - *SSHMounter: mounter ready to execute mount and unmount scripts over SSH.
//
// Example:
//
//	m := volume.NewSSHMounter()
//	err := m.Mount(ctx, target, "dev-data", types.VolumeFSExt4)
func NewSSHMounter() *SSHMounter {
	return &SSHMounter{
		Executor:      defaultSSHExecutor,
		RetryInterval: defaultRetryInterval,
		SSHTimeout:    defaultSSHTimeout,
	}
}

// Mount validates arguments, polls SSH until reachable (or SSHTimeout/ctx expires),
// and pipes the embedded mount.sh script to the remote host.
//
// Input args:
//   - ctx: parent execution context.
//   - target: SSH connection parameters for the target server.
//   - volumeName: name of the attached block storage volume.
//   - fs: requested filesystem type when formatting an empty volume.
//
// Returns:
//   - error: non-nil if validation fails, SSH never becomes ready, or mounting fails.
//
// Example:
//
//	err := m.Mount(ctx, volume.SSHTarget{Host: "203.0.113.10"}, "dev-data", types.VolumeFSExt4)
func (m *SSHMounter) Mount(ctx context.Context, target SSHTarget, volumeName string, fs types.VolumeFilesystem) error {
	if err := validateTargetAndVolume(target, volumeName); err != nil {
		return err
	}
	if !fs.IsValid() {
		return fmt.Errorf("unsupported volume filesystem: %q", fs)
	}

	if err := m.waitForSSH(ctx, target); err != nil {
		return err
	}

	args := append(baseSSHArgs(target), "bash", "-s", "--", volumeName, fs.String())
	if err := m.executor()(ctx, args, mountScript); err != nil {
		return fmt.Errorf("mount volume %q on %s: %w", volumeName, sshDestination(target), err)
	}
	return nil
}

// Unmount validates arguments and pipes the embedded unmount.sh script to the remote host.
//
// Input args:
//   - ctx: parent execution context.
//   - target: SSH connection parameters for the target server.
//   - volumeName: name of the block storage volume to unmount.
//
// Returns:
//   - error: non-nil if validation fails or unmounting fails.
//
// Example:
//
//	err := m.Unmount(ctx, volume.SSHTarget{Host: "203.0.113.10"}, "dev-data")
func (m *SSHMounter) Unmount(ctx context.Context, target SSHTarget, volumeName string) error {
	if err := validateTargetAndVolume(target, volumeName); err != nil {
		return err
	}

	args := append(baseSSHArgs(target), "bash", "-s", "--", volumeName)
	if err := m.executor()(ctx, args, unmountScript); err != nil {
		return fmt.Errorf("unmount volume %q on %s: %w", volumeName, sshDestination(target), err)
	}
	return nil
}

func (m *SSHMounter) executor() ScriptExecutor {
	if m.Executor != nil {
		return m.Executor
	}
	return defaultSSHExecutor
}

func (m *SSHMounter) waitForSSH(ctx context.Context, target SSHTarget) error {
	timeout := m.SSHTimeout
	if timeout <= 0 {
		timeout = defaultSSHTimeout
	}
	interval := m.RetryInterval
	if interval <= 0 {
		interval = defaultRetryInterval
	}

	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	probeArgs := append(baseSSHArgs(target), "true")
	var lastErr error
	for {
		err := m.executor()(waitCtx, probeArgs, "")
		if err == nil {
			return nil
		}
		lastErr = err

		if waitCtx.Err() != nil {
			return fmt.Errorf("SSH readiness timed out for %s after %s: %w (last error: %v)", sshDestination(target), timeout, waitCtx.Err(), lastErr)
		}

		timer := time.NewTimer(interval)
		select {
		case <-waitCtx.Done():
			timer.Stop()
			return fmt.Errorf("SSH readiness timed out for %s after %s: %w (last error: %v)", sshDestination(target), timeout, waitCtx.Err(), lastErr)
		case <-timer.C:
		}
	}
}

func validateTargetAndVolume(target SSHTarget, volumeName string) error {
	if strings.TrimSpace(target.Host) == "" {
		return fmt.Errorf("SSH host must not be empty")
	}
	if volumeName == "" {
		return fmt.Errorf("volume name must not be empty")
	}
	if strings.ContainsRune(volumeName, '/') {
		return fmt.Errorf("volume name %q must not contain '/'", volumeName)
	}
	for _, r := range volumeName {
		if unicode.IsSpace(r) {
			return fmt.Errorf("volume name %q must not contain whitespace", volumeName)
		}
	}
	return nil
}

func sshDestination(target SSHTarget) string {
	user := target.User
	if user == "" {
		user = defaultSSHUser
	}
	return user + "@" + target.Host
}

func baseSSHArgs(target SSHTarget) []string {
	args := []string{
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=5",
	}
	if target.PrivateKeyPath != "" {
		args = append(args, "-i", target.PrivateKeyPath)
	}
	return append(args, sshDestination(target))
}

func defaultSSHExecutor(ctx context.Context, args []string, stdin string) error {
	cmd := exec.CommandContext(ctx, "ssh", args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	output, err := cmd.CombinedOutput()
	if err != nil {
		trimmed := strings.TrimSpace(string(output))
		if trimmed != "" {
			return fmt.Errorf("ssh command failed: %s: %w", trimmed, err)
		}
		return fmt.Errorf("ssh command failed: %w", err)
	}
	return nil
}
