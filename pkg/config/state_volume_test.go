package config_test

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dreamoutbox/dev-in-vps/pkg/config"
	"github.com/dreamoutbox/dev-in-vps/pkg/types"
)

func TestLoadLegacyStateWithoutVolumeIDs(t *testing.T) {
	tempDir := t.TempDir()
	if err := config.InitStorage(tempDir); err != nil {
		t.Fatalf("InitStorage failed: %v", err)
	}

	legacyJSON := `{
  "servers": {
    "legacy-box": {
      "id": "do-999",
      "name": "legacy-box",
      "provider": "digitalocean",
      "region": "nyc1",
      "size": "s-1vcpu-1gb",
      "ip_address": "192.0.2.10",
      "private_ip_address": "10.0.0.10",
      "status": "active",
      "created_at": "2026-01-02T03:04:05Z"
    }
  }
}
`
	if err := os.WriteFile(config.StatePath(tempDir), []byte(legacyJSON), 0600); err != nil {
		t.Fatalf("failed to write legacy state: %v", err)
	}

	st, err := config.LoadState(tempDir)
	if err != nil {
		t.Fatalf("LoadState failed: %v", err)
	}

	rec, ok := st.GetServer("legacy-box")
	if !ok {
		t.Fatalf("expected legacy-box to be loaded")
	}
	if rec.ID != "do-999" || rec.Region != "nyc1" || rec.Status != types.StatusActive {
		t.Errorf("unexpected server metadata: %+v", rec)
	}
	if rec.VolumeIDs != nil {
		t.Errorf("expected nil VolumeIDs for legacy state, got %#v", rec.VolumeIDs)
	}
}

func TestAddVolumeToServer(t *testing.T) {
	st := config.NewState()
	st.AddServer(config.ServerRecord{
		ID:     "do-101",
		Name:   "dev-box",
		Region: "nyc1",
	})

	if !st.AddVolumeToServer("dev-box", "vol-1") {
		t.Fatalf("expected AddVolumeToServer by name to return true")
	}
	if !st.AddVolumeToServer("do-101", "vol-2") {
		t.Fatalf("expected AddVolumeToServer by ID to return true")
	}
	if !st.AddVolumeToServer("dev-box", "vol-1") {
		t.Fatalf("expected idempotent AddVolumeToServer to return true")
	}

	rec, ok := st.GetServer("dev-box")
	if !ok {
		t.Fatalf("expected dev-box to exist")
	}
	want := []string{"vol-1", "vol-2"}
	if !slices.Equal(rec.VolumeIDs, want) {
		t.Errorf("VolumeIDs = %v, want %v", rec.VolumeIDs, want)
	}

	if st.AddVolumeToServer("missing-box", "vol-3") {
		t.Errorf("expected AddVolumeToServer for unknown server to return false")
	}
	if st.AddVolumeToServer("dev-box", "") {
		t.Errorf("expected AddVolumeToServer with empty volume ID to return false")
	}

	rec, _ = st.GetServer("dev-box")
	if !slices.Equal(rec.VolumeIDs, want) {
		t.Errorf("VolumeIDs mutated on failed calls: got %v, want %v", rec.VolumeIDs, want)
	}
}

func TestRemoveVolumeFromServer(t *testing.T) {
	st := config.NewState()
	st.AddServer(config.ServerRecord{
		ID:        "do-202",
		Name:      "work-box",
		VolumeIDs: []string{"vol-a", "vol-b"},
	})

	if st.RemoveVolumeFromServer("work-box", "vol-missing") {
		t.Errorf("expected removing missing volume to return false")
	}
	if st.RemoveVolumeFromServer("unknown-box", "vol-a") {
		t.Errorf("expected removing from unknown server to return false")
	}
	if st.RemoveVolumeFromServer("work-box", "") {
		t.Errorf("expected removing empty volume ID to return false")
	}

	if !st.RemoveVolumeFromServer("work-box", "vol-a") {
		t.Fatalf("expected RemoveVolumeFromServer by name to return true")
	}
	rec, _ := st.GetServer("work-box")
	if !slices.Equal(rec.VolumeIDs, []string{"vol-b"}) {
		t.Errorf("VolumeIDs = %v, want [vol-b]", rec.VolumeIDs)
	}

	if !st.RemoveVolumeFromServer("do-202", "vol-b") {
		t.Fatalf("expected RemoveVolumeFromServer by ID to return true")
	}
	rec, _ = st.GetServer("work-box")
	if rec.VolumeIDs != nil {
		t.Errorf("expected nil VolumeIDs after removing last volume, got %#v", rec.VolumeIDs)
	}
}

func TestStateVolumeIDsRoundTrip(t *testing.T) {
	tempDir := t.TempDir()
	if err := config.InitStorage(tempDir); err != nil {
		t.Fatalf("InitStorage failed: %v", err)
	}

	created := time.Date(2026, 12, 26, 8, 30, 0, 0, time.UTC)
	st := config.NewState()
	st.AddServer(config.ServerRecord{
		ID:        "do-303",
		Name:      "data-box",
		Provider:  types.ProviderDigitalOcean,
		Region:    "sgp1",
		Size:      "s-2vcpu-4gb",
		IPAddress: "198.51.100.5",
		Status:    types.StatusActive,
		VolumeIDs: []string{"vol-10", "vol-20"},
		CreatedAt: created,
	})
	st.AddServer(config.ServerRecord{
		ID:        "do-304",
		Name:      "plain-box",
		Provider:  types.ProviderDigitalOcean,
		Region:    "sgp1",
		Size:      "s-1vcpu-1gb",
		IPAddress: "198.51.100.6",
		Status:    types.StatusActive,
		CreatedAt: created,
	})

	if err := config.SaveState(tempDir, st); err != nil {
		t.Fatalf("SaveState failed: %v", err)
	}

	reloaded, err := config.LoadState(tempDir)
	if err != nil {
		t.Fatalf("LoadState failed: %v", err)
	}

	dataBox, ok := reloaded.GetServer("data-box")
	if !ok {
		t.Fatalf("expected data-box in reloaded state")
	}
	wantDataBox, _ := st.GetServer("data-box")
	if !dataBox.Equal(wantDataBox) {
		t.Errorf("reloaded data-box = %+v, want %+v", dataBox, wantDataBox)
	}

	raw, err := os.ReadFile(config.StatePath(tempDir))
	if err != nil {
		t.Fatalf("failed to read state.json: %v", err)
	}
	if count := strings.Count(string(raw), `"volume_ids"`); count != 1 {
		t.Errorf("expected volume_ids to appear once (omitted for plain-box), found %d in:\n%s", count, string(raw))
	}
}

func TestServerRecordEqual(t *testing.T) {
	utcTime := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	offsetZone := time.FixedZone("UTC+7", 7*3600)

	base := config.ServerRecord{
		ID:               "do-1",
		Name:             "dev",
		Provider:         types.ProviderDigitalOcean,
		Region:           "nyc1",
		Size:             "s-2vcpu-4gb",
		IPAddress:        "192.0.2.1",
		PrivateIPAddress: "10.0.0.1",
		Status:           types.StatusActive,
		VolumeIDs:        []string{"vol-1", "vol-2"},
		CreatedAt:        utcTime,
	}

	tests := []struct {
		name  string
		other func(config.ServerRecord) config.ServerRecord
		want  bool
	}{
		{
			name:  "identical records",
			other: func(r config.ServerRecord) config.ServerRecord { return r },
			want:  true,
		},
		{
			name: "same instant with different timezone offset",
			other: func(r config.ServerRecord) config.ServerRecord {
				r.CreatedAt = r.CreatedAt.In(offsetZone)
				return r
			},
			want: true,
		},
		{
			name: "different ID",
			other: func(r config.ServerRecord) config.ServerRecord {
				r.ID = "do-2"
				return r
			},
			want: false,
		},
		{
			name: "different Name",
			other: func(r config.ServerRecord) config.ServerRecord {
				r.Name = "dev-2"
				return r
			},
			want: false,
		},
		{
			name: "different Provider",
			other: func(r config.ServerRecord) config.ServerRecord {
				r.Provider = types.ProviderType("other")
				return r
			},
			want: false,
		},
		{
			name: "different Region",
			other: func(r config.ServerRecord) config.ServerRecord {
				r.Region = "sfo3"
				return r
			},
			want: false,
		},
		{
			name: "different Size",
			other: func(r config.ServerRecord) config.ServerRecord {
				r.Size = "s-4vcpu-8gb"
				return r
			},
			want: false,
		},
		{
			name: "different IPAddress",
			other: func(r config.ServerRecord) config.ServerRecord {
				r.IPAddress = "192.0.2.2"
				return r
			},
			want: false,
		},
		{
			name: "different PrivateIPAddress",
			other: func(r config.ServerRecord) config.ServerRecord {
				r.PrivateIPAddress = "10.0.0.2"
				return r
			},
			want: false,
		},
		{
			name: "different Status",
			other: func(r config.ServerRecord) config.ServerRecord {
				r.Status = types.StatusOff
				return r
			},
			want: false,
		},
		{
			name: "different VolumeIDs element",
			other: func(r config.ServerRecord) config.ServerRecord {
				r.VolumeIDs = []string{"vol-1", "vol-3"}
				return r
			},
			want: false,
		},
		{
			name: "different VolumeIDs order",
			other: func(r config.ServerRecord) config.ServerRecord {
				r.VolumeIDs = []string{"vol-2", "vol-1"}
				return r
			},
			want: false,
		},
		{
			name: "different VolumeIDs length",
			other: func(r config.ServerRecord) config.ServerRecord {
				r.VolumeIDs = []string{"vol-1"}
				return r
			},
			want: false,
		},
		{
			name: "different CreatedAt instant",
			other: func(r config.ServerRecord) config.ServerRecord {
				r.CreatedAt = r.CreatedAt.Add(time.Second)
				return r
			},
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := base.Equal(tc.other(base))
			if got != tc.want {
				t.Errorf("base.Equal(other) = %v, want %v", got, tc.want)
			}
		})
	}
}
