package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/huh"
	"github.com/dreamoutbox/dev-in-vps/pkg/provider"
	"github.com/dreamoutbox/dev-in-vps/pkg/types"
)

// SelectVolume presents a selection list of block storage volumes and returns the chosen volume ID.
// In non-interactive mode it returns the first volume's ID.
//
// Input args:
//   - volumes: list of available block storage volumes.
//
// Returns:
//   - string: provider ID of the selected volume.
//   - error: non-nil if volumes is empty or the prompt is cancelled.
//
// Example:
//
//	volID, err := ui.SelectVolume(volumes)
func SelectVolume(volumes []provider.VolumeInfo) (string, error) {
	if len(volumes) == 0 {
		return "", fmt.Errorf("no volumes available")
	}

	options := make([]huh.Option[string], 0, len(volumes))
	for _, v := range volumes {
		fsLabel := v.FilesystemType
		if fsLabel == "" {
			fsLabel = "unformatted"
		}
		attachLabel := "unattached"
		if len(v.DropletIDs) > 0 {
			attachLabel = fmt.Sprintf("attached (%d)", len(v.DropletIDs))
		}
		label := fmt.Sprintf("%-16s | %s | %d GB | %s | %s",
			v.Name,
			v.Region,
			v.SizeGB,
			fsLabel,
			attachLabel,
		)
		options = append(options, huh.NewOption(label, v.ID))
	}

	selected := volumes[0].ID
	if !IsInteractive() {
		return selected, nil
	}

	form := huh.NewForm(
		huh.NewGroup(
			huh.NewSelect[string]().
				Title("Select Volume").
				Options(options...).
				Value(&selected),
		),
	)

	if err := form.Run(); err != nil {
		return "", fmt.Errorf("volume selection cancelled: %w", err)
	}

	return selected, nil
}

// SelectMountMode presents a selection list for how a volume should be formatted and mounted.
// In non-interactive mode it returns defaultMode (or VolumeMountAuto when invalid/empty).
//
// Input args:
//   - defaultMode: pre-selected or fallback mount mode.
//
// Returns:
//   - types.VolumeMountMode: chosen mount mode (auto or manual).
//   - error: non-nil if the prompt is cancelled.
//
// Example:
//
//	mode, err := ui.SelectMountMode(types.VolumeMountAuto)
func SelectMountMode(defaultMode types.VolumeMountMode) (types.VolumeMountMode, error) {
	selected := defaultMode
	if !selected.IsValid() {
		selected = types.VolumeMountAuto
	}

	if !IsInteractive() {
		return selected, nil
	}

	options := []huh.Option[types.VolumeMountMode]{
		huh.NewOption("auto   - format if empty, mount & persist in /etc/fstab", types.VolumeMountAuto),
		huh.NewOption("manual - attach raw device and print setup commands", types.VolumeMountManual),
	}

	form := huh.NewForm(
		huh.NewGroup(
			huh.NewSelect[types.VolumeMountMode]().
				Title("Select Volume Mount Mode").
				Options(options...).
				Value(&selected),
		),
	)

	if err := form.Run(); err != nil {
		return "", fmt.Errorf("mount mode selection cancelled: %w", err)
	}

	return selected, nil
}

// SelectFilesystem presents a selection list of supported filesystems for auto-mounted volumes.
// In non-interactive mode it returns defaultFS (or VolumeFSExt4 when invalid/empty).
//
// Input args:
//   - defaultFS: pre-selected or fallback filesystem type.
//
// Returns:
//   - types.VolumeFilesystem: chosen filesystem (ext4 or xfs).
//   - error: non-nil if the prompt is cancelled.
//
// Example:
//
//	fs, err := ui.SelectFilesystem(types.VolumeFSExt4)
func SelectFilesystem(defaultFS types.VolumeFilesystem) (types.VolumeFilesystem, error) {
	selected := defaultFS
	if !selected.IsValid() {
		selected = types.VolumeFSExt4
	}

	if !IsInteractive() {
		return selected, nil
	}

	options := []huh.Option[types.VolumeFilesystem]{
		huh.NewOption("ext4", types.VolumeFSExt4),
		huh.NewOption("xfs", types.VolumeFSXFS),
	}

	form := huh.NewForm(
		huh.NewGroup(
			huh.NewSelect[types.VolumeFilesystem]().
				Title("Select Volume Filesystem").
				Options(options...).
				Value(&selected),
		),
	)

	if err := form.Run(); err != nil {
		return "", fmt.Errorf("filesystem selection cancelled: %w", err)
	}

	return selected, nil
}

// PromptVolumeSizeGB prompts the user for a volume size in gigabytes and validates it
// against provider.ValidateVolumeSizeGB. In non-interactive mode it returns defaultGB
// if valid, or an error otherwise.
//
// Input args:
//   - title: prompt message displayed to the user.
//   - defaultGB: default size in gigabytes.
//
// Returns:
//   - int: validated volume size in gigabytes.
//   - error: non-nil if defaultGB is invalid (non-interactive) or the prompt is cancelled.
//
// Example:
//
//	sizeGB, err := ui.PromptVolumeSizeGB("Volume size (GB)", 10)
func PromptVolumeSizeGB(title string, defaultGB int) (int, error) {
	if !IsInteractive() {
		if err := provider.ValidateVolumeSizeGB(defaultGB); err != nil {
			return 0, err
		}
		return defaultGB, nil
	}

	raw := ""
	if provider.ValidateVolumeSizeGB(defaultGB) == nil {
		raw = strconv.Itoa(defaultGB)
	}

	form := huh.NewForm(
		huh.NewGroup(
			huh.NewInput().
				Title(title).
				Value(&raw).
				Validate(parseAndValidateVolumeSize),
		),
	)

	if err := form.Run(); err != nil {
		return 0, fmt.Errorf("volume size input cancelled: %w", err)
	}

	sizeGB, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, fmt.Errorf("invalid volume size %q: must be an integer", raw)
	}
	if err := provider.ValidateVolumeSizeGB(sizeGB); err != nil {
		return 0, err
	}
	return sizeGB, nil
}

func parseAndValidateVolumeSize(raw string) error {
	trimmed := strings.TrimSpace(raw)
	sizeGB, err := strconv.Atoi(trimmed)
	if err != nil {
		return fmt.Errorf("volume size must be an integer")
	}
	return provider.ValidateVolumeSizeGB(sizeGB)
}
