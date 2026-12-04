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
	sandboxListStatus string
	sandboxListWatch  bool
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
	sandboxListCmd.Flags().String("workspace", "", "Workspace name or ID (defaults to TNR_WORKSPACE, then main)")
	sandboxListCmd.Flags().BoolVar(&sandboxListWatch, "watch", false, "Monitor the list until Q (requires a terminal; unavailable with --json)")
}

func runSandboxList(cmd *cobra.Command) error {
	if sandboxListWatch && (JSONOutput || !tui.IsInteractive()) {
		return usageErr("--watch requires a terminal and cannot be combined with --json")
	}
	client, err := getAuthenticatedClient()
	if err != nil {
		return err
	}
	workspaceID, err := sandboxWorkspace(cmd, client)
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
	if !sandboxListWatch {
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
	return tui.RunSandboxList(fetch, sandboxListWatch, sandboxes)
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
