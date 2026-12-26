package ui_test

import (
	"testing"

	"github.com/dreamoutbox/dev-in-vps/pkg/provider"
	"github.com/dreamoutbox/dev-in-vps/pkg/types"
	"github.com/dreamoutbox/dev-in-vps/pkg/ui"
)

func TestSelectVolumeNonInteractive(t *testing.T) {
	volumes := []provider.VolumeInfo{
		{
			ID:             "vol-1",
			Name:           "data-one",
			Region:         "nyc1",
			SizeGB:         20,
			FilesystemType: "",
		},
		{
			ID:             "vol-2",
			Name:           "data-two",
			Region:         "sfo3",
			SizeGB:         50,
			FilesystemType: "ext4",
			DropletIDs:     []string{"srv-1"},
		},
	}

	selected, err := ui.SelectVolume(volumes)
	if err != nil {
		t.Fatalf("expected nil error, got: %v", err)
	}
	if selected != "vol-1" {
		t.Errorf("expected vol-1, got %q", selected)
	}

	if _, err := ui.SelectVolume(nil); err == nil {
		t.Errorf("expected error for empty volume list, got nil")
	}
}

func TestSelectMountModeNonInteractive(t *testing.T) {
	mode, err := ui.SelectMountMode(types.VolumeMountManual)
	if err != nil {
		t.Fatalf("expected nil error, got: %v", err)
	}
	if mode != types.VolumeMountManual {
		t.Errorf("expected manual, got %q", mode)
	}

	fallback, err := ui.SelectMountMode("")
	if err != nil {
		t.Fatalf("expected nil error for empty default, got: %v", err)
	}
	if fallback != types.VolumeMountAuto {
		t.Errorf("expected auto fallback, got %q", fallback)
	}
}

func TestSelectFilesystemNonInteractive(t *testing.T) {
	fs, err := ui.SelectFilesystem(types.VolumeFSXFS)
	if err != nil {
		t.Fatalf("expected nil error, got: %v", err)
	}
	if fs != types.VolumeFSXFS {
		t.Errorf("expected xfs, got %q", fs)
	}

	fallback, err := ui.SelectFilesystem("")
	if err != nil {
		t.Fatalf("expected nil error for empty default, got: %v", err)
	}
	if fallback != types.VolumeFSExt4 {
		t.Errorf("expected ext4 fallback, got %q", fallback)
	}
}

func TestPromptVolumeSizeGBNonInteractive(t *testing.T) {
	size, err := ui.PromptVolumeSizeGB("Volume size (GB)", 25)
	if err != nil {
		t.Fatalf("expected nil error, got: %v", err)
	}
	if size != 25 {
		t.Errorf("expected 25, got %d", size)
	}

	for _, invalid := range []int{0, -5, provider.MaxVolumeSizeGB + 1} {
		if _, err := ui.PromptVolumeSizeGB("Volume size (GB)", invalid); err == nil {
			t.Errorf("expected error for invalid default size %d, got nil", invalid)
		}
	}
}
