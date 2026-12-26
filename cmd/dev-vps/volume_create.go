package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dreamoutbox/dev-in-vps/pkg/provider"
	"github.com/dreamoutbox/dev-in-vps/pkg/types"
	"github.com/dreamoutbox/dev-in-vps/pkg/ui"
	"github.com/spf13/cobra"
)

// newVolumeCreateCmd constructs the 'dev-vps volume create' subcommand.
//
// Returns:
//   - *cobra.Command: command that provisions a new block storage volume.
//
// Example:
//
//	volCmd.AddCommand(newVolumeCreateCmd())
func newVolumeCreateCmd() *cobra.Command {
	var (
		name     string
		sizeGB   int
		region   string
		rawMount string
		rawFS    string
	)

	createCmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new block storage volume",
		Long: `Provisions a new cloud block storage volume tagged with dev-vps.
In auto mount mode the volume is created with the chosen filesystem (default: ext4).
In manual mount mode the volume is created unformatted.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runVolumeCreate(cmd, volumeCreateOptions{
				name:         name,
				sizeGB:       sizeGB,
				sizeChanged:  cmd.Flags().Changed("size"),
				region:       region,
				rawMount:     rawMount,
				mountChanged: cmd.Flags().Changed("mount"),
				rawFS:        rawFS,
				fsChanged:    cmd.Flags().Changed("fs"),
			})
		},
	}

	createCmd.Flags().StringVar(&name, "name", "", "volume name")
	createCmd.Flags().IntVar(&sizeGB, "size", 0, "volume size in GB (1-16000)")
	createCmd.Flags().StringVar(&region, "region", "", "datacenter region slug (e.g. nyc1, sfo3)")
	createCmd.Flags().StringVar(&rawMount, "mount", types.VolumeMountAuto.String(), "mount mode: auto or manual")
	createCmd.Flags().StringVar(&rawFS, "fs", types.VolumeFSExt4.String(), "filesystem type for auto mode: ext4 or xfs")

	return createCmd
}

type volumeCreateOptions struct {
	name         string
	sizeGB       int
	sizeChanged  bool
	region       string
	rawMount     string
	mountChanged bool
	rawFS        string
	fsChanged    bool
}

func runVolumeCreate(cmd *cobra.Command, opts volumeCreateOptions) error {
	mountMode, fs, err := parseMountAndFSFlags(opts.rawMount, opts.rawFS, opts.fsChanged)
	if err != nil {
		return err
	}

	if opts.sizeChanged {
		if err := provider.ValidateVolumeSizeGB(opts.sizeGB); err != nil {
			return err
		}
	}

	name := strings.TrimSpace(opts.name)
	sizeGB := opts.sizeGB
	if !ui.IsInteractive() {
		if !opts.sizeChanged {
			return fmt.Errorf("--size is required in non-interactive mode")
		}
		if name == "" {
			return fmt.Errorf("--name is required in non-interactive mode")
		}
	}

	cfg, prov, err := loadVolumeProvider()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Minute)
	defer cancel()

	region := strings.TrimSpace(opts.region)
	if region == "" {
		regions, listErr := prov.ListRegions(ctx)
		if listErr != nil {
			return fmt.Errorf("failed to list regions: %w", listErr)
		}
		region, err = ui.SelectRegion(regions, cfg.DefaultRegion)
		if err != nil {
			return err
		}
	}

	if !opts.sizeChanged {
		sizeGB, err = ui.PromptVolumeSizeGB("Volume size (GB)", defaultVolumeSizeGB)
		if err != nil {
			return err
		}
	}

	if name == "" {
		name, err = ui.PromptText("Volume name", "")
		if err != nil {
			return err
		}
		name = strings.TrimSpace(name)
		if name == "" {
			return fmt.Errorf("volume name must not be empty")
		}
	}

	if !opts.mountChanged && ui.IsInteractive() {
		mountMode, err = ui.SelectMountMode(mountMode)
		if err != nil {
			return err
		}
	}

	if mountMode == types.VolumeMountAuto && !opts.fsChanged && ui.IsInteractive() {
		fs, err = ui.SelectFilesystem(fs)
		if err != nil {
			return err
		}
	}

	req := provider.CreateVolumeRequest{
		Name:   name,
		Region: region,
		SizeGB: sizeGB,
	}
	if mountMode == types.VolumeMountAuto {
		req.FilesystemType = fs
	}

	vol, err := prov.CreateVolume(ctx, req)
	if err != nil {
		return fmt.Errorf("failed to create volume %q: %w", name, err)
	}

	cmd.Printf("Volume created:\n")
	cmd.Printf("  Name:       %s\n", vol.Name)
	cmd.Printf("  ID:         %s\n", vol.ID)
	cmd.Printf("  Region:     %s\n", vol.Region)
	cmd.Printf("  Size:       %d GB\n", vol.SizeGB)
	cmd.Printf("  Filesystem: %s\n", formatFilesystemLabel(vol.FilesystemType))
	cmd.Printf("  Mount mode: %s\n", mountMode)
	return nil
}
