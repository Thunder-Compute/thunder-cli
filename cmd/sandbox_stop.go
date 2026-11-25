package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/Thunder-Compute/thunder-cli/api"
	"github.com/Thunder-Compute/thunder-cli/tui"
	helpmenus "github.com/Thunder-Compute/thunder-cli/tui/help-menus"
	"github.com/Thunder-Compute/thunder-cli/utils"
)

var sandboxStopCmd = &cobra.Command{
	Use:   "stop [sandbox_id]",
	Short: "Stop a sandbox",
	Args:  wrapArgs(cobra.MaximumNArgs(1)),
	RunE: func(cmd *cobra.Command, args []string) error {
		return runSandboxStop(args)
	},
}

func init() {
	sandboxStopCmd.SetHelpFunc(wrapHelp(helpmenus.RenderSandboxStopHelp))
	sandboxCmd.AddCommand(sandboxStopCmd)
}

func runSandboxStop(args []string) error {
	interactive := tui.IsInteractive() && !JSONOutput
	if len(args) == 0 && !interactive {
		return usageErr("sandbox ID required in non-interactive mode")
	}
	if !YesFlag && !interactive {
		return usageErr("use --yes to confirm stopping in non-interactive mode")
	}
	if len(args) == 1 {
		if err := validateSandboxID(args[0]); err != nil {
			return err
		}
	}

	client, err := getAuthenticatedClient()
	if err != nil {
		return err
	}

	id, label := "", ""
	if len(args) == 1 {
		id, label = args[0], args[0]
	} else {
		picked, err := pickActiveSandbox(client, "Stop Sandbox")
		if err != nil {
			if errors.Is(err, tui.ErrCancelled) {
				return nil
			}
			return err
		}
		if picked == nil {
			return nil
		}
		id, label = picked.ID, picked.ID
		if picked.Name != "" && picked.Name != picked.ID {
			label += " (" + picked.Name + ")"
		}
	}

	if !YesFlag {
		if err := tui.ConfirmSandboxStop(label); err != nil {
			if errors.Is(err, tui.ErrCancelled) {
				return nil
			}
			return err
		}
	}

	var stopped *api.SandboxStopResponse
	stop := func() error {
		var e error
		stopped, e = client.StopSandbox(context.Background(), id)
		return e
	}
	if interactive {
		err = tui.RunProgress(fmt.Sprintf("Stopping sandbox %s...", id), stop, nil)
	} else {
		fmt.Fprintln(os.Stderr, "Stopping sandbox...")
		err = stop()
	}
	if err != nil {
		return fmt.Errorf("failed to stop sandbox %s: %w", id, err)
	}

	if JSONOutput {
		printJSON(stopped)
		return nil
	}
	message := fmt.Sprintf("Stopped sandbox %s", id)
	if stopped.StoppedAt != nil {
		message += " at " + utils.FormatSandboxTime(stopped.StoppedAt)
	}
	if interactive {
		PrintSuccessSimple(message)
	} else {
		fmt.Println(message)
	}
	return nil
}
