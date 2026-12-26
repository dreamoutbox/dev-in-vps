package main

import (
	"context"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/dreamoutbox/dev-in-vps/pkg/provider"
	"github.com/spf13/cobra"
)

// newVolumeListCmd constructs the 'dev-vps volume list' subcommand.
//
// Returns:
//   - *cobra.Command: command that lists dev-vps block storage volumes.
//
// Example:
//
//	volCmd.AddCommand(newVolumeListCmd())
func newVolumeListCmd() *cobra.Command {
	var jsonOutput bool

	listCmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List dev-vps block storage volumes",
		Long:    `Displays all block storage volumes tagged with dev-vps as a table or JSON.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runVolumeList(cmd, jsonOutput)
		},
	}

	listCmd.Flags().BoolVar(&jsonOutput, "json", false, "output results in JSON format")

	return listCmd
}

func runVolumeList(cmd *cobra.Command, jsonOutput bool) error {
	_, prov, err := loadVolumeProvider()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
	defer cancel()

	volumes, err := prov.ListVolumes(ctx)
	if err != nil {
		return fmt.Errorf("failed to list volumes: %w", err)
	}

	if jsonOutput {
		if volumes == nil {
			volumes = []provider.VolumeInfo{}
		}
		return writeIndentedJSON(cmd.OutOrStdout(), volumes)
	}

	if len(volumes) == 0 {
		cmd.Println("No dev-vps volumes found. Run 'dev-vps volume create' to create one.")
		return nil
	}

	serverNames := fetchServerNameMap(ctx, prov)

	tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tID\tREGION\tSIZE\tFILESYSTEM\tATTACHED TO")

	for _, vol := range volumes {
		attached := formatAttachedServers(vol.DropletIDs, serverNames)
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d GB\t%s\t%s\n",
			vol.Name,
			vol.ID,
			vol.Region,
			vol.SizeGB,
			formatFilesystemLabel(vol.FilesystemType),
			attached,
		)
	}

	return tw.Flush()
}

func fetchServerNameMap(ctx context.Context, prov provider.Provider) map[string]string {
	nameMap := make(map[string]string)
	servers, err := prov.ListServers(ctx)
	if err != nil {
		return nameMap
	}
	for _, s := range servers {
		if s.ID != "" && s.Name != "" {
			nameMap[s.ID] = s.Name
		}
	}
	return nameMap
}

func formatAttachedServers(dropletIDs []string, serverNames map[string]string) string {
	if len(dropletIDs) == 0 {
		return "-"
	}
	labels := make([]string, len(dropletIDs))
	for i, id := range dropletIDs {
		if name, ok := serverNames[id]; ok {
			labels[i] = name
		} else {
			labels[i] = id
		}
	}
	return strings.Join(labels, ", ")
}
