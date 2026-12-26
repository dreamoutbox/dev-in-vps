package digitalocean

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/digitalocean/godo"
	"github.com/dreamoutbox/dev-in-vps/pkg/provider"
)

const (
	// volumeListPerPage is the page size requested when listing DigitalOcean volumes.
	volumeListPerPage = 200
	// actionStatusCompleted indicates a DigitalOcean storage action finished successfully.
	actionStatusCompleted = "completed"
	// actionStatusErrored indicates a DigitalOcean storage action failed.
	actionStatusErrored = "errored"
)

// CreateVolume provisions a DigitalOcean block storage volume tagged with dev-vps.
// Leaving req.FilesystemType empty creates an unformatted volume.
//
// Input args:
//   - ctx: execution context.
//   - req: volume creation parameters (name, region, size in GB, optional filesystem type).
//
// Returns:
//   - *provider.VolumeInfo: metadata of the created volume.
//   - error: non-nil if validation fails or the DigitalOcean API returns an error.
//
// Example:
//
//	vol, err := client.CreateVolume(ctx, provider.CreateVolumeRequest{
//	    Name:           "dev-data",
//	    Region:         "nyc1",
//	    SizeGB:         25,
//	    FilesystemType: types.VolumeFSExt4,
//	})
func (c *Client) CreateVolume(ctx context.Context, req provider.CreateVolumeRequest) (*provider.VolumeInfo, error) {
	if err := provider.ValidateVolumeSizeGB(req.SizeGB); err != nil {
		return nil, err
	}
	if req.FilesystemType != "" && !req.FilesystemType.IsValid() {
		return nil, fmt.Errorf("unsupported volume filesystem: %q", req.FilesystemType)
	}

	createReq := &godo.VolumeCreateRequest{
		Name:          req.Name,
		Region:        req.Region,
		SizeGigaBytes: int64(req.SizeGB),
		Tags:          []string{provider.DevVPSTag},
	}
	if req.FilesystemType != "" {
		createReq.FilesystemType = req.FilesystemType.String()
	}

	vol, resp, err := c.client.Storage.CreateVolume(ctx, createReq)
	if err != nil {
		return nil, wrapVolumeError(fmt.Sprintf("create DigitalOcean volume %q", req.Name), resp, err)
	}
	return godoVolumeToInfo(vol), nil
}

// ListVolumes fetches all DigitalOcean block storage volumes tagged with dev-vps,
// handling API pagination transparently.
//
// Input args:
//   - ctx: execution context.
//
// Returns:
//   - []provider.VolumeInfo: managed volumes visible to the account.
//   - error: non-nil if the DigitalOcean API returns an error.
//
// Example:
//
//	volumes, err := client.ListVolumes(ctx)
func (c *Client) ListVolumes(ctx context.Context) ([]provider.VolumeInfo, error) {
	var result []provider.VolumeInfo
	page := 1

	for {
		params := &godo.ListVolumeParams{
			ListOptions: &godo.ListOptions{
				Page:    page,
				PerPage: volumeListPerPage,
			},
		}
		vols, resp, err := c.client.Storage.ListVolumes(ctx, params)
		if err != nil {
			return nil, wrapVolumeError("list DigitalOcean volumes", resp, err)
		}

		for i := range vols {
			if slices.Contains(vols[i].Tags, provider.DevVPSTag) {
				result = append(result, *godoVolumeToInfo(&vols[i]))
			}
		}

		if len(vols) == 0 || resp == nil || resp.Links == nil || resp.Links.Pages == nil || resp.Links.Pages.Next == "" || resp.Links.IsLastPage() {
			break
		}
		page++
	}

	return result, nil
}

// GetVolume retrieves a DigitalOcean block storage volume by ID, falling back to scanning
// managed dev-vps volumes by name or ID when direct lookup returns 404.
//
// Input args:
//   - ctx: execution context.
//   - nameOrID: volume ID or volume name.
//
// Returns:
//   - *provider.VolumeInfo: matched volume metadata.
//   - error: provider.ErrVolumeNotFound if absent, or an API error (including 403 scope errors).
//
// Example:
//
//	vol, err := client.GetVolume(ctx, "dev-data")
func (c *Client) GetVolume(ctx context.Context, nameOrID string) (*provider.VolumeInfo, error) {
	vol, resp, err := c.client.Storage.GetVolume(ctx, nameOrID)
	if err == nil && vol != nil {
		return godoVolumeToInfo(vol), nil
	}
	if resp != nil && resp.StatusCode == http.StatusForbidden {
		return nil, wrapVolumeError(fmt.Sprintf("get DigitalOcean volume %q", nameOrID), resp, err)
	}
	if err != nil && (resp == nil || resp.StatusCode != http.StatusNotFound) {
		return nil, wrapVolumeError(fmt.Sprintf("get DigitalOcean volume %q", nameOrID), resp, err)
	}

	volumes, err := c.ListVolumes(ctx)
	if err != nil {
		return nil, err
	}
	for i := range volumes {
		if volumes[i].ID == nameOrID || volumes[i].Name == nameOrID {
			match := volumes[i]
			return &match, nil
		}
	}
	return nil, provider.ErrVolumeNotFound
}

// AttachVolume attaches a DigitalOcean volume to a droplet after verifying both are in
// the same region, and waits for the attach action to complete.
//
// Input args:
//   - ctx: execution context.
//   - volumeID: volume ID or name.
//   - serverID: numeric DigitalOcean droplet ID string.
//
// Returns:
//   - error: non-nil on invalid ID, region mismatch, API failure, or action error/timeout.
//
// Example:
//
//	err := client.AttachVolume(ctx, "vol-123", "1001")
func (c *Client) AttachVolume(ctx context.Context, volumeID string, serverID string) error {
	dropletID, err := parseDropletID(serverID)
	if err != nil {
		return err
	}

	vol, err := c.GetVolume(ctx, volumeID)
	if err != nil {
		return err
	}
	srv, err := c.GetServer(ctx, serverID)
	if err != nil {
		return err
	}
	if vol.Region != srv.Region {
		return fmt.Errorf("volume %s is in region %q, cannot attach to server %s in region %q", vol.ID, vol.Region, srv.ID, srv.Region)
	}

	action, resp, err := c.client.StorageActions.Attach(ctx, vol.ID, dropletID)
	if err != nil {
		return wrapVolumeError(fmt.Sprintf("attach volume %s to droplet %d", vol.ID, dropletID), resp, err)
	}
	return c.waitForVolumeAction(ctx, vol.ID, action)
}

// DetachVolume detaches a DigitalOcean volume from a droplet and waits for completion.
//
// Input args:
//   - ctx: execution context.
//   - volumeID: DigitalOcean volume ID.
//   - serverID: numeric DigitalOcean droplet ID string.
//
// Returns:
//   - error: non-nil on invalid ID, API failure, or action error/timeout.
//
// Example:
//
//	err := client.DetachVolume(ctx, "vol-123", "1001")
func (c *Client) DetachVolume(ctx context.Context, volumeID string, serverID string) error {
	dropletID, err := parseDropletID(serverID)
	if err != nil {
		return err
	}

	action, resp, err := c.client.StorageActions.DetachByDropletID(ctx, volumeID, dropletID)
	if err != nil {
		return wrapVolumeError(fmt.Sprintf("detach volume %s from droplet %d", volumeID, dropletID), resp, err)
	}
	return c.waitForVolumeAction(ctx, volumeID, action)
}

// ResizeVolume grows a DigitalOcean volume to sizeGB and waits for the resize action to complete.
//
// Input args:
//   - ctx: execution context.
//   - volumeID: volume ID or name.
//   - sizeGB: target volume size in gigabytes (must be in [MinVolumeSizeGB, MaxVolumeSizeGB]).
//
// Returns:
//   - error: non-nil if size is invalid, lookup fails, API fails, or action errors/times out.
//
// Example:
//
//	err := client.ResizeVolume(ctx, "vol-123", 100)
func (c *Client) ResizeVolume(ctx context.Context, volumeID string, sizeGB int) error {
	if err := provider.ValidateVolumeSizeGB(sizeGB); err != nil {
		return err
	}

	vol, err := c.GetVolume(ctx, volumeID)
	if err != nil {
		return err
	}

	action, resp, err := c.client.StorageActions.Resize(ctx, vol.ID, sizeGB, vol.Region)
	if err != nil {
		return wrapVolumeError(fmt.Sprintf("resize volume %s to %d GB", vol.ID, sizeGB), resp, err)
	}
	return c.waitForVolumeAction(ctx, vol.ID, action)
}

// DeleteVolume deletes a DigitalOcean block storage volume by ID.
// Returns provider.ErrVolumeNotFound when the API responds with HTTP 404.
//
// Input args:
//   - ctx: execution context.
//   - volumeID: DigitalOcean volume ID.
//
// Returns:
//   - error: provider.ErrVolumeNotFound if missing, or an API error.
//
// Example:
//
//	err := client.DeleteVolume(ctx, "vol-123")
func (c *Client) DeleteVolume(ctx context.Context, volumeID string) error {
	resp, err := c.client.Storage.DeleteVolume(ctx, volumeID)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusNotFound {
			return provider.ErrVolumeNotFound
		}
		if resp != nil && resp.StatusCode == http.StatusConflict {
			return fmt.Errorf("failed to delete DigitalOcean volume %s: %w: %v", volumeID, provider.ErrVolumeAttached, err)
		}
		return wrapVolumeError(fmt.Sprintf("delete DigitalOcean volume %s", volumeID), resp, err)
	}
	return nil
}

// wrapVolumeError enriches DigitalOcean volume API errors, highlighting missing block storage
// token permissions on HTTP 403 responses.
func wrapVolumeError(action string, resp *godo.Response, err error) error {
	if err == nil {
		return nil
	}
	if resp != nil && resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("failed to %s: DigitalOcean API token requires block storage read/write scope: %w", action, err)
	}
	return fmt.Errorf("failed to %s: %w", action, err)
}

// waitForVolumeAction polls a DigitalOcean storage action until it reaches completed or errored,
// or until ctx is canceled.
func (c *Client) waitForVolumeAction(ctx context.Context, volumeID string, action *godo.Action) error {
	if action == nil || action.Status == actionStatusCompleted {
		return nil
	}
	if action.Status == actionStatusErrored {
		return fmt.Errorf("volume action %d (%s) on volume %s failed with status %s", action.ID, action.Type, volumeID, action.Status)
	}

	pollInterval := c.actionPollInterval
	if pollInterval <= 0 {
		pollInterval = defaultActionPollInterval
	}

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("timed out waiting for volume action %d on volume %s: %w", action.ID, volumeID, ctx.Err())
		case <-ticker.C:
			current, resp, err := c.client.StorageActions.Get(ctx, volumeID, action.ID)
			if err != nil {
				return wrapVolumeError(fmt.Sprintf("poll volume action %d on volume %s", action.ID, volumeID), resp, err)
			}
			if current == nil {
				continue
			}
			switch current.Status {
			case actionStatusCompleted:
				return nil
			case actionStatusErrored:
				return fmt.Errorf("volume action %d (%s) on volume %s failed with status %s", current.ID, current.Type, volumeID, current.Status)
			}
		}
	}
}

// godoVolumeToInfo converts a godo.Volume into a provider.VolumeInfo struct.
func godoVolumeToInfo(vol *godo.Volume) *provider.VolumeInfo {
	if vol == nil {
		return nil
	}

	regionSlug := ""
	if vol.Region != nil {
		regionSlug = vol.Region.Slug
	}

	var dropletIDs []string
	if len(vol.DropletIDs) > 0 {
		dropletIDs = make([]string, len(vol.DropletIDs))
		for i, id := range vol.DropletIDs {
			dropletIDs[i] = strconv.Itoa(id)
		}
	}

	return &provider.VolumeInfo{
		ID:             vol.ID,
		Name:           vol.Name,
		Region:         regionSlug,
		SizeGB:         int(vol.SizeGigaBytes),
		DropletIDs:     dropletIDs,
		FilesystemType: vol.FilesystemType,
		CreatedAt:      vol.CreatedAt,
	}
}
