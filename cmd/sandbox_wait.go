package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/Thunder-Compute/thunder-cli/api"
	"github.com/Thunder-Compute/thunder-cli/internal/clierr"
	helpmenus "github.com/Thunder-Compute/thunder-cli/tui/help-menus"
)

var sandboxWaitTimeout int

var sandboxWaitCmd = &cobra.Command{
	Use:          "wait-until-ready <sandbox_id>",
	Short:        "Wait until a sandbox is ready",
	Args:         wrapArgs(cobra.ExactArgs(1)),
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runSandboxWait(cmd, args[0])
	},
}

func init() {
	sandboxWaitCmd.SetHelpFunc(wrapHelp(helpmenus.RenderSandboxWaitHelp))
	sandboxWaitCmd.Flags().IntVar(&sandboxWaitTimeout, "timeout", 300, "Seconds to wait for readiness (0 for no limit; does not change the sandbox lifetime)")
	sandboxCmd.AddCommand(sandboxWaitCmd)
}

func runSandboxWait(cmd *cobra.Command, id string) error {
	if err := validateSandboxID(id); err != nil {
		return err
	}
	duration, err := sandboxTimeoutDuration(sandboxWaitTimeout)
	if err != nil {
		return err
	}
	client, err := getAuthenticatedClient()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, duration)
		defer cancel()
	}
	fmt.Fprintf(os.Stderr, "Waiting for sandbox %s to become ready...\n", id)
	sandbox, err := client.WaitSandboxReady(ctx, id)
	// A sandbox returned as the wait expires is still the answer.
	if err != nil && ctx.Err() == context.DeadlineExceeded {
		return clierr.Mark(fmt.Errorf("sandbox %s did not become ready within %d seconds; waiting does not terminate the sandbox", id, sandboxWaitTimeout))
	}
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("failed to wait for sandbox %s: %w", id, err)
	}
	if sandbox.Status != api.SandboxStatusReady {
		message := fmt.Sprintf("sandbox %s did not become ready (status: %s)", id, sandbox.Status)
		if sandbox.Failure != "" {
			message += ": " + sandbox.Failure
		}
		return clierr.New(message)
	}
	if JSONOutput {
		printJSON(sandbox)
	} else {
		fmt.Printf("Sandbox %s is ready\n", id)
	}
	return nil
}

// sandboxTimeoutDuration prevents overflowing time.Duration when converting
// the seconds accepted by wait and exec into nanoseconds.
func sandboxTimeoutDuration(seconds int) (time.Duration, error) {
	const maxSeconds = int64((1<<63 - 1) / time.Second)
	if seconds < 0 || int64(seconds) > maxSeconds {
		return 0, usageErr("--timeout must be between 0 and %d seconds", maxSeconds)
	}
	return time.Duration(seconds) * time.Second, nil
}
