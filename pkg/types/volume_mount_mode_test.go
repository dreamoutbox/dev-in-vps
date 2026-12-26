package types_test

import (
	"testing"

	"github.com/dreamoutbox/dev-in-vps/pkg/types"
)

func TestVolumeMountMode(t *testing.T) {
	validCases := []struct {
		name string
		raw  string
		want types.VolumeMountMode
	}{
		{name: "auto lowercase", raw: "auto", want: types.VolumeMountAuto},
		{name: "auto uppercase", raw: "AUTO", want: types.VolumeMountAuto},
		{name: "manual lowercase", raw: "manual", want: types.VolumeMountManual},
		{name: "manual uppercase", raw: "MANUAL", want: types.VolumeMountManual},
		{name: "manual mixed case", raw: "Manual", want: types.VolumeMountManual},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := types.ParseVolumeMountMode(tc.raw)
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
		{name: "unknown", raw: "none"},
		{name: "leading space", raw: " auto"},
		{name: "trailing space", raw: "manual "},
	}

	for _, tc := range invalidCases {
		t.Run("invalid_"+tc.name, func(t *testing.T) {
			got, err := types.ParseVolumeMountMode(tc.raw)
			if err == nil {
				t.Fatalf("expected error for %q, got mode %q", tc.raw, got)
			}
			if types.VolumeMountMode(tc.raw).IsValid() {
				t.Errorf("expected IsValid() to be false for %q", tc.raw)
			}
		})
	}
}
