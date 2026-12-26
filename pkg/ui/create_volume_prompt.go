package ui

import (
	"fmt"

	"github.com/charmbracelet/huh"
	"github.com/dreamoutbox/dev-in-vps/pkg/types"
)

// SelectCreateVolumeAction asks whether to attach a block storage volume during server creation.
// When hasExisting is true, "Attach existing volume" is included in the choices.
// In non-interactive mode it returns types.CreateVolumeNone.
//
// Input args:
//   - hasExisting: true when unattached volumes exist in the selected region.
//
// Returns:
//   - types.CreateVolumeAction: chosen action (none, new, or existing).
//   - error: non-nil if the prompt is cancelled.
//
// Example:
//
//	action, err := ui.SelectCreateVolumeAction(len(unattached) > 0)
func SelectCreateVolumeAction(hasExisting bool) (types.CreateVolumeAction, error) {
	if !IsInteractive() {
		return types.CreateVolumeNone, nil
	}

	options := []huh.Option[types.CreateVolumeAction]{
		huh.NewOption("No volume", types.CreateVolumeNone),
		huh.NewOption("Create new volume", types.CreateVolumeNew),
	}
	if hasExisting {
		options = append(options, huh.NewOption("Attach existing volume", types.CreateVolumeExisting))
	}

	selected := types.CreateVolumeNone
	form := huh.NewForm(
		huh.NewGroup(
			huh.NewSelect[types.CreateVolumeAction]().
				Title("Block Storage Volume").
				Options(options...).
				Value(&selected),
		),
	)

	if err := form.Run(); err != nil {
		return "", fmt.Errorf("volume action selection cancelled: %w", err)
	}

	return selected, nil
}
