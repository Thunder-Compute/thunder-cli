package cmd

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Thunder-Compute/thunder-cli/api"
	"github.com/Thunder-Compute/thunder-cli/tui"
	helpmenus "github.com/Thunder-Compute/thunder-cli/tui/help-menus"
)

// sandboxCmd is the parent of the sandbox commands. Sandboxes are addressed
// by their permanent sbx- ID; names are only labels.
var sandboxCmd = &cobra.Command{
	Use:     "sandbox",
	Aliases: []string{"sandboxes", "sbx"},
	Short:   "Manage Thunder Compute sandboxes",
	Long:    "Create, list, stop and run commands in Thunder Compute sandboxes.",
	Args:    wrapArgs(cobra.NoArgs),
	Run: func(cmd *cobra.Command, args []string) {
		_ = cmd.Help()
	},
}

func init() {
	sandboxCmd.SetHelpFunc(wrapHelp(helpmenus.RenderSandboxHelp))
	rootCmd.AddCommand(sandboxCmd)
}

// validateSandboxID rejects anything but a permanent sandbox ID, so a name
// gets a clear answer rather than a not-found error from the API.
func validateSandboxID(id string) error {
	if !strings.HasPrefix(id, "sbx-") {
		return usageErr("sandbox IDs start with 'sbx-' (got %q); a sandbox's name cannot be used to address it", id)
	}
	return nil
}

// optionalIDFlag returns the trimmed value of an optional ID flag, refusing
// one that was given but is empty.
func optionalIDFlag(cmd *cobra.Command, name, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" && cmd.Flags().Changed(name) {
		return "", usageErr("--%s must not be empty", name)
	}
	return value, nil
}

// pickActiveSandbox lists the active sandboxes in the main workspace and asks
// the user to choose one. It returns nil without an error when there is none
// to choose.
func pickActiveSandbox(client *api.Client, title string) (*api.Sandbox, error) {
	var sandboxes []api.Sandbox
	if err := tui.RunWithBusySpinner("Fetching sandboxes...", os.Stdout, func() error {
		var e error
		sandboxes, e = client.ListSandboxes(context.Background(), "", "active")
		return e
	}); err != nil {
		return nil, fmt.Errorf("failed to fetch sandboxes: %w", err)
	}
	if len(sandboxes) == 0 {
		PrintWarningSimple("No active sandboxes found.")
		return nil, nil
	}
	return tui.RunSandboxPicker(title, sandboxes)
}

// sortedSandboxSpecKeys lists CPU-only specs first, then GPU specs by key.
func sortedSandboxSpecKeys(specs api.SandboxSpecs) []string {
	keys := make([]string, 0, len(specs))
	for key := range specs {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		iCPU, jCPU := specs[keys[i]].GPUCount == 0, specs[keys[j]].GPUCount == 0
		if iCPU != jCPU {
			return iCPU
		}
		return keys[i] < keys[j]
	})
	return keys
}
