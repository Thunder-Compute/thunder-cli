package cmd

import (
	"fmt"

	"github.com/Thunder-Compute/thunder-cli/internal/clierr"
	"github.com/spf13/cobra"
)

// ErrUsage is a sentinel error for user-input validation failures
// (wrong flags, missing args, resource not found, etc.).
// Errors wrapping ErrUsage are excluded from Sentry reporting.
var ErrUsage = clierr.New("usage error")

// usageErr returns an error wrapping ErrUsage. Works like fmt.Errorf
// but automatically prepends the sentinel so isUserError catches it.
// wrapArgs wraps a Cobra positional-args validator so that its errors
// are tagged with ErrUsage, keeping them out of Sentry.
func wrapArgs(fn cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := fn(cmd, args); err != nil {
			return fmt.Errorf("%w: %s", ErrUsage, err)
		}
		return nil
	}
}

func usageErr(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrUsage}, args...)...)
}

// exitCodeError ends tnr with its code after the command has already reported
// its outcome, such as the exit status of a command run in a sandbox.
// Execute prints nothing for it and does not report it to Sentry.
type exitCodeError struct {
	code int
}

func (e *exitCodeError) Error() string    { return fmt.Sprintf("exit status %d", e.code) }
func (e *exitCodeError) UserFacing() bool { return true }
