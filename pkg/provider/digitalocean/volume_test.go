package digitalocean_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/digitalocean/godo"
	"github.com/dreamoutbox/dev-in-vps/pkg/provider"
	"github.com/dreamoutbox/dev-in-vps/pkg/provider/digitalocean"
	"github.com/dreamoutbox/dev-in-vps/pkg/types"
)

func TestDigitalOceanVolumes(t *testing.T) {
	var (
		lastCreateVolumeRaw  []byte
		lastCreateDropletRaw []byte
		attachCalls          int
		detachCalls          int
		resizeCalls          int
		lastResizeSizeGB     int
		lastResizeRegion     string
		actionPollCounts     = make(map[int]int)
		forceForbidden       bool
	)

	createdAt := time.Date(2026, 12, 26, 8, 0, 0, 0, time.UTC)

	volumes := map[string]*godo.Volume{
		"vol-managed-1": {
			ID:             "vol-managed-1",
			Name:           "data-alpha",
			Region:         &godo.Region{Slug: "nyc1"},
			SizeGigaBytes:  25,
			DropletIDs:     []int{},
			FilesystemType: "ext4",
			Tags:           []string{provider.DevVPSTag},
			CreatedAt:      createdAt,
		},
		"vol-managed-2": {
			ID:             "vol-managed-2",
			Name:           "data-beta",
			Region:         &godo.Region{Slug: "sfo3"},
			SizeGigaBytes:  50,
			DropletIDs:     []int{1001},
			FilesystemType: "xfs",
			Tags:           []string{provider.DevVPSTag},
			CreatedAt:      createdAt,
		},
		"vol-unmanaged": {
			ID:             "vol-unmanaged",
			Name:           "other-team-vol",
			Region:         &godo.Region{Slug: "nyc1"},
			SizeGigaBytes:  100,
			FilesystemType: "ext4",
			Tags:           []string{"other"},
			CreatedAt:      createdAt,
		},
	}

	droplets := map[int]*godo.Droplet{
		1001: {
			ID:        1001,
			Name:      "server-nyc",
			Status:    "active",
			SizeSlug:  "s-1vcpu-1gb",
			Region:    &godo.Region{Slug: "nyc1"},
			VolumeIDs: []string{"vol-managed-1"},
			Tags:      []string{provider.DevVPSTag},
			Created:   "2026-12-26T08:00:00Z",
		},
		2002: {
			ID:       2002,
			Name:     "server-sfo",
			Status:   "active",
			SizeSlug: "s-1vcpu-1gb",
			Region:   &godo.Region{Slug: "sfo3"},
			Tags:     []string{provider.DevVPSTag},
			Created:  "2026-12-26T08:00:00Z",
		},
	}

	var serverURL string
	mux := http.NewServeMux()

	// POST /v2/volumes and GET /v2/volumes (paginated)
	mux.HandleFunc("/v2/volumes", func(w http.ResponseWriter, r *http.Request) {
		if forceForbidden {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "forbidden", "message": "forbidden"})
			return
		}

		switch r.Method {
		case http.MethodPost:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			lastCreateVolumeRaw = body

			var req godo.VolumeCreateRequest
			if err := json.Unmarshal(body, &req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			id := "vol-created-" + req.Name
			vol := &godo.Volume{
				ID:             id,
				Name:           req.Name,
				Region:         &godo.Region{Slug: req.Region},
				SizeGigaBytes:  req.SizeGigaBytes,
				FilesystemType: req.FilesystemType,
				Tags:           req.Tags,
				CreatedAt:      createdAt,
			}
			volumes[id] = vol
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]*godo.Volume{"volume": vol})

		case http.MethodGet:
			pageStr := r.URL.Query().Get("page")
			if pageStr == "" || pageStr == "1" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"volumes": []godo.Volume{*volumes["vol-managed-1"], *volumes["vol-unmanaged"]},
					"links": map[string]any{
						"pages": map[string]string{
							"next": serverURL + "/v2/volumes?page=2&per_page=200",
							"last": serverURL + "/v2/volumes?page=2&per_page=200",
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"volumes": []godo.Volume{*volumes["vol-managed-2"]},
				"links": map[string]any{
					"pages": map[string]string{
						"prev": serverURL + "/v2/volumes?page=1&per_page=200",
					},
				},
			})

		default:
			http.NotFound(w, r)
		}
	})

	// /v2/volumes/{id}, /v2/volumes/{id}/actions, /v2/volumes/{id}/actions/{actionID}
	mux.HandleFunc("/v2/volumes/", func(w http.ResponseWriter, r *http.Request) {
		if forceForbidden {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "forbidden", "message": "forbidden"})
			return
		}

		trimmed := strings.TrimPrefix(r.URL.Path, "/v2/volumes/")
		parts := strings.Split(trimmed, "/")
		volID := parts[0]

		if len(parts) == 1 {
			switch r.Method {
			case http.MethodGet:
				vol, ok := volumes[volID]
				if !ok {
					http.NotFound(w, r)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]*godo.Volume{"volume": vol})
			case http.MethodDelete:
				vol, ok := volumes[volID]
				if !ok {
					http.NotFound(w, r)
					return
				}
				if len(vol.DropletIDs) > 0 {
					w.WriteHeader(http.StatusConflict)
					_ = json.NewEncoder(w).Encode(map[string]string{"id": "conflict", "message": "attached volume cannot be deleted"})
					return
				}
				delete(volumes, volID)
				w.WriteHeader(http.StatusNoContent)
			default:
				http.NotFound(w, r)
			}
			return
		}

		if len(parts) == 2 && parts[1] == "actions" && r.Method == http.MethodPost {
			var req struct {
				Type          string `json:"type"`
				DropletID     int    `json:"droplet_id"`
				SizeGigabytes int    `json:"size_gigabytes"`
				Region        string `json:"region"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			vol, ok := volumes[volID]
			if !ok {
				http.NotFound(w, r)
				return
			}

			var actionID int
			switch req.Type {
			case "attach":
				attachCalls++
				actionID = 501
				vol.DropletIDs = append(vol.DropletIDs, req.DropletID)
			case "detach":
				detachCalls++
				actionID = 502
				var remaining []int
				for _, id := range vol.DropletIDs {
					if id != req.DropletID {
						remaining = append(remaining, id)
					}
				}
				vol.DropletIDs = remaining
			case "resize":
				resizeCalls++
				actionID = 503
				lastResizeSizeGB = req.SizeGigabytes
				lastResizeRegion = req.Region
				vol.SizeGigaBytes = int64(req.SizeGigabytes)
			default:
				http.Error(w, "unknown action type", http.StatusBadRequest)
				return
			}

			actionPollCounts[actionID] = 0
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]*godo.Action{
				"action": {
					ID:     actionID,
					Status: "in-progress",
					Type:   req.Type,
				},
			})
			return
		}

		if len(parts) == 3 && parts[1] == "actions" && r.Method == http.MethodGet {
			actionID, err := strconv.Atoi(parts[2])
			if err != nil {
				http.NotFound(w, r)
				return
			}
			actionPollCounts[actionID]++
			status := "in-progress"
			if actionPollCounts[actionID] >= 2 {
				status = "completed"
			}
			_ = json.NewEncoder(w).Encode(map[string]*godo.Action{
				"action": {
					ID:     actionID,
					Status: status,
				},
			})
			return
		}

		http.NotFound(w, r)
	})

	// POST /v2/droplets
	mux.HandleFunc("/v2/droplets", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		lastCreateDropletRaw = body

		var req struct {
			Name    string                     `json:"name"`
			Region  string                     `json:"region"`
			Size    string                     `json:"size"`
			Volumes []godo.DropletCreateVolume `json:"volumes"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		volIDs := make([]string, 0, len(req.Volumes))
		for _, v := range req.Volumes {
			volIDs = append(volIDs, v.ID)
		}
		droplet := &godo.Droplet{
			ID:        3003,
			Name:      req.Name,
			Status:    "new",
			SizeSlug:  req.Size,
			Region:    &godo.Region{Slug: req.Region},
			VolumeIDs: volIDs,
			Created:   "2026-12-26T08:00:00Z",
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]*godo.Droplet{"droplet": droplet})
	})

	// GET /v2/droplets/{id}
	mux.HandleFunc("/v2/droplets/", func(w http.ResponseWriter, r *http.Request) {
		idStr := strings.TrimPrefix(r.URL.Path, "/v2/droplets/")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		droplet, ok := droplets[id]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]*godo.Droplet{"droplet": droplet})
	})

	server := httptest.NewServer(mux)
	defer server.Close()
	serverURL = server.URL

	client := digitalocean.New(
		"fake-token",
		digitalocean.WithHTTPClient(server.Client()),
		digitalocean.WithBaseURL(server.URL),
		digitalocean.WithActionPollInterval(time.Millisecond),
	)
	ctx := context.Background()

	t.Run("CreateVolume with ext4, xfs, and unformatted", func(t *testing.T) {
		cases := []struct {
			name string
			fs   types.VolumeFilesystem
		}{
			{name: "vol-ext4", fs: types.VolumeFSExt4},
			{name: "vol-xfs", fs: types.VolumeFSXFS},
			{name: "vol-raw", fs: ""},
		}

		for _, tc := range cases {
			vol, err := client.CreateVolume(ctx, provider.CreateVolumeRequest{
				Name:           tc.name,
				Region:         "nyc1",
				SizeGB:         10,
				FilesystemType: tc.fs,
			})
			if err != nil {
				t.Fatalf("CreateVolume(%q) failed: %v", tc.name, err)
			}
			if vol.Name != tc.name || vol.SizeGB != 10 || vol.Region != "nyc1" {
				t.Errorf("unexpected VolumeInfo: %+v", vol)
			}
			if vol.FilesystemType != tc.fs.String() {
				t.Errorf("expected filesystem %q, got %q", tc.fs, vol.FilesystemType)
			}

			var payload map[string]any
			if err := json.Unmarshal(lastCreateVolumeRaw, &payload); err != nil {
				t.Fatalf("failed to unmarshal payload: %v", err)
			}
			if tc.fs == "" {
				if rawFS, present := payload["filesystem_type"]; present && rawFS != "" {
					t.Errorf("expected filesystem_type omitted or empty for unformatted volume, got %v", rawFS)
				}
			} else if payload["filesystem_type"] != tc.fs.String() {
				t.Errorf("expected filesystem_type %q in payload, got %v", tc.fs, payload["filesystem_type"])
			}

			tags, _ := payload["tags"].([]any)
			if len(tags) != 1 || tags[0] != provider.DevVPSTag {
				t.Errorf("expected tag %q, got %v", provider.DevVPSTag, tags)
			}
		}
	})

	t.Run("CreateVolume validation errors", func(t *testing.T) {
		if _, err := client.CreateVolume(ctx, provider.CreateVolumeRequest{
			Name:   "too-small",
			Region: "nyc1",
			SizeGB: 0,
		}); err == nil {
			t.Errorf("expected error for size 0")
		}
		if _, err := client.CreateVolume(ctx, provider.CreateVolumeRequest{
			Name:   "too-big",
			Region: "nyc1",
			SizeGB: 16001,
		}); err == nil {
			t.Errorf("expected error for size 16001")
		}
		if _, err := client.CreateVolume(ctx, provider.CreateVolumeRequest{
			Name:           "bad-fs",
			Region:         "nyc1",
			SizeGB:         10,
			FilesystemType: types.VolumeFilesystem("btrfs"),
		}); err == nil {
			t.Errorf("expected error for invalid filesystem")
		}
	})

	t.Run("ListVolumes paginates and filters to dev-vps tag", func(t *testing.T) {
		list, err := client.ListVolumes(ctx)
		if err != nil {
			t.Fatalf("ListVolumes failed: %v", err)
		}
		if len(list) != 2 {
			t.Fatalf("expected 2 managed volumes across 2 pages, got %d: %+v", len(list), list)
		}
		ids := []string{list[0].ID, list[1].ID}
		if !reflect.DeepEqual(ids, []string{"vol-managed-1", "vol-managed-2"}) {
			t.Errorf("unexpected volume IDs: %v", ids)
		}
	})

	t.Run("GetVolume by ID, by name fallback, and not found", func(t *testing.T) {
		byID, err := client.GetVolume(ctx, "vol-managed-1")
		if err != nil {
			t.Fatalf("GetVolume by ID failed: %v", err)
		}
		if byID.Name != "data-alpha" {
			t.Errorf("expected data-alpha, got %q", byID.Name)
		}

		byName, err := client.GetVolume(ctx, "data-beta")
		if err != nil {
			t.Fatalf("GetVolume by name fallback failed: %v", err)
		}
		if byName.ID != "vol-managed-2" {
			t.Errorf("expected vol-managed-2, got %q", byName.ID)
		}

		_, err = client.GetVolume(ctx, "missing-volume")
		if !errors.Is(err, provider.ErrVolumeNotFound) {
			t.Errorf("expected ErrVolumeNotFound, got %v", err)
		}
	})

	t.Run("403 returns clear block storage scope error", func(t *testing.T) {
		forceForbidden = true
		defer func() { forceForbidden = false }()

		if _, err := client.ListVolumes(ctx); err == nil || !strings.Contains(err.Error(), "block storage read/write scope") {
			t.Errorf("expected block storage scope error from ListVolumes, got: %v", err)
		}
		if _, err := client.GetVolume(ctx, "vol-managed-1"); err == nil || !strings.Contains(err.Error(), "block storage read/write scope") {
			t.Errorf("expected block storage scope error from GetVolume, got: %v", err)
		}
	})

	t.Run("AttachVolume polls until completed", func(t *testing.T) {
		if err := client.AttachVolume(ctx, "vol-managed-1", "1001"); err != nil {
			t.Fatalf("AttachVolume failed: %v", err)
		}
		if attachCalls != 1 {
			t.Errorf("expected 1 attach call, got %d", attachCalls)
		}
		if actionPollCounts[501] != 2 {
			t.Errorf("expected 2 polls for action 501, got %d", actionPollCounts[501])
		}
	})

	t.Run("AttachVolume rejects region mismatch without calling attach endpoint", func(t *testing.T) {
		before := attachCalls
		err := client.AttachVolume(ctx, "vol-managed-1", "2002")
		if err == nil {
			t.Fatalf("expected region mismatch error, got nil")
		}
		if !strings.Contains(err.Error(), "nyc1") || !strings.Contains(err.Error(), "sfo3") {
			t.Errorf("expected error mentioning both regions, got: %v", err)
		}
		if attachCalls != before {
			t.Errorf("attach endpoint must not be called on region mismatch")
		}
	})

	t.Run("DetachVolume polls until completed", func(t *testing.T) {
		if err := client.DetachVolume(ctx, "vol-managed-1", "1001"); err != nil {
			t.Fatalf("DetachVolume failed: %v", err)
		}
		if detachCalls != 1 {
			t.Errorf("expected 1 detach call, got %d", detachCalls)
		}
		if actionPollCounts[502] != 2 {
			t.Errorf("expected 2 polls for action 502, got %d", actionPollCounts[502])
		}
	})

	t.Run("ResizeVolume polls until completed and rejects invalid size", func(t *testing.T) {
		if err := client.ResizeVolume(ctx, "vol-managed-1", 0); err == nil {
			t.Fatalf("expected error for invalid resize size 0")
		}
		if err := client.ResizeVolume(ctx, "vol-managed-1", 80); err != nil {
			t.Fatalf("ResizeVolume failed: %v", err)
		}
		if resizeCalls != 1 || lastResizeSizeGB != 80 || lastResizeRegion != "nyc1" {
			t.Errorf("unexpected resize call: count=%d size=%d region=%q", resizeCalls, lastResizeSizeGB, lastResizeRegion)
		}
		if actionPollCounts[503] != 2 {
			t.Errorf("expected 2 polls for action 503, got %d", actionPollCounts[503])
		}
	})

	t.Run("DeleteVolume deletes existing volume and maps 404 to ErrVolumeNotFound", func(t *testing.T) {
		if err := client.DeleteVolume(ctx, "vol-managed-1"); err != nil {
			t.Fatalf("DeleteVolume failed: %v", err)
		}
		err := client.DeleteVolume(ctx, "vol-managed-1")
		if !errors.Is(err, provider.ErrVolumeNotFound) {
			t.Errorf("expected ErrVolumeNotFound on second delete, got: %v", err)
		}
	})

	t.Run("DeleteVolume maps 409 conflict to ErrVolumeAttached", func(t *testing.T) {
		volumes["vol-attached"] = &godo.Volume{
			ID:         "vol-attached",
			Name:       "busy-vol",
			Region:     &godo.Region{Slug: "nyc1"},
			DropletIDs: []int{1001},
		}
		err := client.DeleteVolume(ctx, "vol-attached")
		if !errors.Is(err, provider.ErrVolumeAttached) {
			t.Errorf("expected ErrVolumeAttached on 409 conflict, got: %v", err)
		}
	})

	t.Run("CreateServer sends volumes and parses volume_ids", func(t *testing.T) {
		info, err := client.CreateServer(ctx, provider.CreateServerRequest{
			Name:    "with-vol",
			Region:  "nyc1",
			Size:    "s-1vcpu-1gb",
			Volumes: []string{"vol-a", "vol-b"},
		})
		if err != nil {
			t.Fatalf("CreateServer failed: %v", err)
		}

		var sent struct {
			Volumes []map[string]string `json:"volumes"`
		}
		if err := json.Unmarshal(lastCreateDropletRaw, &sent); err != nil {
			t.Fatalf("failed to unmarshal droplet create body: %v", err)
		}
		wantVolumes := []map[string]string{{"id": "vol-a"}, {"id": "vol-b"}}
		if !reflect.DeepEqual(sent.Volumes, wantVolumes) {
			t.Errorf("expected volumes %+v, got %+v", wantVolumes, sent.Volumes)
		}
		if !reflect.DeepEqual(info.VolumeIDs, []string{"vol-a", "vol-b"}) {
			t.Errorf("expected ServerInfo.VolumeIDs [vol-a vol-b], got %v", info.VolumeIDs)
		}
	})
}
