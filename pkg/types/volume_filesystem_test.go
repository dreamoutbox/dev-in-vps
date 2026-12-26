package types_test

import (
	"testing"

	"github.com/dreamoutbox/dev-in-vps/pkg/types"
)

func TestVolumeFilesystem(t *testing.T) {
	validCases := []struct {
		name string
		raw  string
		want types.VolumeFilesystem
	}{
		{name: "ext4 lowercase", raw: "ext4", want: types.VolumeFSExt4},
		{name: "ext4 uppercase", raw: "EXT4", want: types.VolumeFSExt4},
		{name: "xfs lowercase", raw: "xfs", want: types.VolumeFSXFS},
		{name: "xfs uppercase", raw: "XFS", want: types.VolumeFSXFS},
		{name: "xfs mixed case", raw: "Xfs", want: types.VolumeFSXFS},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := types.ParseVolumeFilesystem(tc.raw)
			if err != nil {
				t.Fatalf("expected nil error for %q, got: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Errorf("expected %q, got %q", tc.want, got)
			}
			if !got.IsValid() {
				t.Errorf("expected IsValid() to be true for %q", got)
			}
			if got.String() != string(tc.want) {
				t.Errorf("expected String() %q, got %q", string(tc.want), got.String())
			}
		})
	}

	invalidCases := []struct {
		name string
		raw  string
	}{
		{name: "empty", raw: ""},
		{name: "btrfs", raw: "btrfs"},
		{name: "ntfs", raw: "ntfs"},
		{name: "leading space", raw: " ext4"},
		{name: "trailing space", raw: "xfs "},
	}

	for _, tc := range invalidCases {
		t.Run("invalid_"+tc.name, func(t *testing.T) {
			got, err := types.ParseVolumeFilesystem(tc.raw)
			if err == nil {
				t.Fatalf("expected error for %q, got filesystem %q", tc.raw, got)
			}
			if types.VolumeFilesystem(tc.raw).IsValid() {
				t.Errorf("expected IsValid() to be false for %q", tc.raw)
			}
		})
	}
}
