package cmd

import (
	"github.com/spf13/cobra"

	"github.com/babarot/syno/internal/version"
)

func NewRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "syno",
		Short:         "Understand your Synology NAS with a CLI for people and an MCP server for AI agents",
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       version.String(),
	}

	root.PersistentFlags().StringVarP(&profileFlag, "profile", "p", "", "Profile to use (default: $SYNO_PROFILE, then the current profile)")

	root.AddCommand(
		newDiscoverCmd(),
		newLoginCmd(),
		newLogoutCmd(),
		newProfileCmd(),
		newStatusCmd(),
		newDoctorCmd(),
		newAPICmd(),
		newMCPCmd(),
		newDashboardCmd(),
		newContainerCmd(),
		newPackageCmd(),
		newShareCmd(),
		newAccountCmd(),
		newAccessCmd(),
		newLogCmd(),
		newNotificationCmd(),
		newBackupCmd(),
		newBaselineCmd(),
		newWakeCmd(),
	)

	return root
}
