package types_test

import (
	"testing"

	"github.com/dreamoutbox/dev-in-vps/pkg/types"
)

func TestCreateVolumeAction(t *testing.T) {
	validCases := []struct {
		name string
		raw  string
		want types.CreateVolumeAction
	}{
		{name: "none lowercase", raw: "none", want: types.CreateVolumeNone},
		{name: "none uppercase", raw: "NONE", want: types.CreateVolumeNone},
		{name: "new lowercase", raw: "new", want: types.CreateVolumeNew},
		{name: "new mixed case", raw: "New", want: types.CreateVolumeNew},
		{name: "existing lowercase", raw: "existing", want: types.CreateVolumeExisting},
		{name: "existing uppercase", raw: "EXISTING", want: types.CreateVolumeExisting},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := types.ParseCreateVolumeAction(tc.raw)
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
		{name: "unknown", raw: "attach"},
		{name: "leading space", raw: " new"},
		{name: "trailing space", raw: "none "},
	}

	for _, tc := range invalidCases {
		t.Run("invalid_"+tc.name, func(t *testing.T) {
			got, err := types.ParseCreateVolumeAction(tc.raw)
			if err == nil {
				t.Fatalf("expected error for %q, got action %q", tc.raw, got)
			}
			if types.CreateVolumeAction(tc.raw).IsValid() {
				t.Errorf("expected IsValid() to be false for %q", tc.raw)
			}
		})
	}
}
