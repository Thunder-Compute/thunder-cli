package cmd

import (
	"context"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Thunder-Compute/thunder-cli/api"
	"github.com/Thunder-Compute/thunder-cli/tui"
	helpmenus "github.com/Thunder-Compute/thunder-cli/tui/help-menus"
)

var (
	sandboxListStatus      string
	sandboxListWorkspaceID string
	sandboxListNoWait      bool
)

var sandboxListCmd = &cobra.Command{
	Use:     "list",
	Aliases: []string{"ls"},
	Short:   "List sandboxes",
	Args:    wrapArgs(cobra.NoArgs),
	RunE: func(cmd *cobra.Command, args []string) error {
		return runSandboxList(cmd)
	},
}

func init() {
	sandboxListCmd.SetHelpFunc(wrapHelp(helpmenus.RenderSandboxListHelp))
	sandboxCmd.AddCommand(sandboxListCmd)
	sandboxListCmd.Flags().StringVar(&sandboxListStatus, "status", "active", "Which sandboxes to list: active, all, created, ready, finished or failed")
	sandboxListCmd.Flags().StringVar(&sandboxListWorkspaceID, "workspace-id", "", "Workspace to list (default main)")
	sandboxListCmd.Flags().BoolVar(&sandboxListNoWait, "no-wait", false, "Display the list once and exit without monitoring")
}

func runSandboxList(cmd *cobra.Command) error {
	workspaceID, err := optionalIDFlag(cmd, "workspace-id", sandboxListWorkspaceID)
	if err != nil {
		return err
	}
	client, err := getAuthenticatedClient()
	if err != nil {
		return err
	}
	fetch := func() ([]api.Sandbox, error) {
		return client.ListSandboxes(context.Background(), workspaceID, sandboxListStatus)
	}

	var sandboxes []api.Sandbox
	load := func() error {
		var e error
		sandboxes, e = fetch()
		return e
	}
	if sandboxListNoWait {
		err = load()
	} else {
		err = tui.RunWithBusySpinner("Fetching sandboxes...", os.Stdout, load)
	}
	if err != nil {
		return fmt.Errorf("failed to fetch sandboxes: %w", err)
	}
	if JSONOutput {
		printJSON(sandboxes)
		return nil
	}
	if !tui.IsInteractive() {
		renderPlainSandboxTable(sandboxes)
		return nil
	}
	return tui.RunSandboxList(fetch, !sandboxListNoWait, sandboxes)
}

// renderPlainSandboxTable prints the columns of the interactive sandbox list
// as plain aligned text.
func renderPlainSandboxTable(sandboxes []api.Sandbox) {
	if len(sandboxes) == 0 {
		fmt.Fprintln(os.Stderr, "No sandboxes found.")
		return
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tNAME\tSTATUS\tDISK\tGPU\tvCPUs\tRAM\tEXPIRES")
	for _, sandbox := range sandboxes {
		fmt.Fprintln(w, strings.Join(tui.SandboxListRow(sandbox), "\t"))
	}
	w.Flush()
}
