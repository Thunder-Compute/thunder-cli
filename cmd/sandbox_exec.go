package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	termx "github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/Thunder-Compute/thunder-cli/api"
	"github.com/Thunder-Compute/thunder-cli/internal/clierr"
	helpmenus "github.com/Thunder-Compute/thunder-cli/tui/help-menus"
	"github.com/Thunder-Compute/thunder-cli/utils"
)

// sandboxContainerName is the container a sandbox started from an image runs
// its workload in.
const sandboxContainerName = "thunder-sandbox"

var sandboxExecTimeout int
var sandboxExecPTY bool

var sandboxExecCmd = &cobra.Command{
	Use:   "exec <sandbox_id> -- <command> [args...]",
	Short: "Run a command in a sandbox",
	// Standard error carries the remote command's output, so keep usage off it.
	SilenceUsage: true,
	Args: wrapArgs(func(cmd *cobra.Command, args []string) error {
		if len(args) < 2 {
			return fmt.Errorf("requires a sandbox ID and a command, as in: tnr sandbox exec <sandbox_id> -- <command>")
		}
		if dash := cmd.ArgsLenAtDash(); dash != -1 && dash != 1 {
			return fmt.Errorf("put '--' between the sandbox ID and the command")
		}
		return nil
	}),
	RunE: func(cmd *cobra.Command, args []string) error {
		return runSandboxExec(args[0], args[1:])
	},
}

func init() {
	sandboxExecCmd.SetHelpFunc(wrapHelp(helpmenus.RenderSandboxExecHelp))
	sandboxCmd.AddCommand(sandboxExecCmd)
	sandboxExecCmd.Flags().IntVar(&sandboxExecTimeout, "timeout", 0, "Seconds to wait for the command before giving up (0 for no limit)")
	sandboxExecCmd.Flags().BoolVar(&sandboxExecPTY, "pty", false, "Allocate an interactive terminal (requires a terminal; unavailable with --json)")
}

func runSandboxExec(id string, command []string) error {
	if sandboxExecPTY && (JSONOutput || !termx.IsTerminal(os.Stdin.Fd()) || !termx.IsTerminal(os.Stdout.Fd())) {
		return usageErr("--pty requires a terminal on stdin and stdout and cannot be combined with --json")
	}
	if err := validateSandboxID(id); err != nil {
		return err
	}
	duration, err := sandboxTimeoutDuration(sandboxExecTimeout)
	if err != nil {
		return err
	}

	client, err := getAuthenticatedClient()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if sandboxExecTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, duration)
		defer cancel()
	}

	sandbox, err := client.GetSandbox(ctx, id)
	if err != nil {
		return sandboxExecError(ctx, fmt.Errorf("failed to fetch sandbox: %w", err))
	}
	if sandbox.Status != api.SandboxStatusReady {
		return usageErr("sandbox %s is %s; commands can only run in a ready sandbox", id, sandbox.Status)
	}
	if sandbox.SSH == nil {
		return clierr.Mark(fmt.Errorf("sandbox %s is ready but has no SSH endpoint; try again shortly", id))
	}
	if sandbox.SSH.ProxyJump != nil {
		return usageErr("sandbox %s is reached through a jump host, which 'tnr sandbox exec' does not support yet", id)
	}

	// Certificates are per workspace, so the certificate is for the sandbox's own.
	issue := func(ctx context.Context, publicKey string) (string, time.Time, error) {
		resp, err := client.CreateSandboxSSHCertificate(ctx, sandbox.WorkspaceID, publicKey)
		if err != nil {
			return "", time.Time{}, fmt.Errorf("failed to get a sandbox SSH certificate: %w", err)
		}
		return resp.SSHCertificate, resp.ExpiresAt, nil
	}

	var stdin io.Reader
	if sandboxExecPTY || !termx.IsTerminal(os.Stdin.Fd()) {
		stdin = os.Stdin
	}
	stdout, stderr := io.Writer(os.Stdout), io.Writer(os.Stderr)
	var capturedOut, capturedErr bytes.Buffer
	if JSONOutput {
		stdout, stderr = &capturedOut, &capturedErr
	}

	address := net.JoinHostPort(sandbox.SSH.Host, strconv.Itoa(int(sandbox.SSH.Port)))
	remoteCommand := sandboxRemoteCommand(*sandbox, command, sandboxExecPTY)
	var exitCode int
	// A cached certificate can be unexpired and still refused, for example one
	// issued by another environment, so a refusal earns one fresh certificate.
	for _, renew := range []bool{false, true} {
		signer, err := utils.SandboxSigner(ctx, sandbox.WorkspaceID, issue, renew)
		if err != nil {
			return sandboxExecError(ctx, err)
		}
		exitCode, err = utils.RunSandboxCommand(ctx, address, sandbox.SSH.User, signer, remoteCommand, stdin, stdout, stderr, sandboxExecPTY)
		if err == nil {
			break
		}
		if !renew && utils.IsAuthError(err) {
			continue
		}
		return reportSandboxExecFailure(ctx, err, capturedOut.String(), capturedErr.String())
	}

	if JSONOutput {
		printJSON(map[string]any{
			"exit_code": exitCode,
			"stdout":    capturedOut.String(),
			"stderr":    capturedErr.String(),
		})
	}
	if exitCode != 0 {
		return &exitCodeError{code: exitCode}
	}
	return nil
}

// reportSandboxExecFailure preserves partial output and uses a null exit code
// because a lost connection or local timeout cannot establish a remote result.
func reportSandboxExecFailure(ctx context.Context, err error, stdout, stderr string) error {
	sent := errors.Is(err, utils.ErrSandboxCommandInterrupted)
	err = sandboxExecError(ctx, err)
	code := 1
	if ctx.Err() == context.Canceled {
		code = 130
	}
	if sent {
		err = clierr.Mark(fmt.Errorf("%w; the remote command may still be running; this CLI cannot reattach to it", err))
	}
	if JSONOutput {
		printJSON(map[string]any{
			"error":     err.Error(),
			"exit_code": nil,
			"stdout":    stdout,
			"stderr":    stderr,
		})
		return &exitCodeError{code: code}
	}
	if sent {
		PrintError(err)
		return &exitCodeError{code: code}
	}
	return err
}

// sandboxRemoteCommand quotes command for the sandbox's shell, running it in
// the sandbox's container when it was started from an image.
func sandboxRemoteCommand(sandbox api.Sandbox, command []string, pty bool) string {
	if sandbox.RunsInContainer() {
		prefix := []string{"sudo", "--non-interactive", "docker", "exec", "--interactive"}
		if pty {
			prefix = append(prefix, "--tty")
		}
		command = append(append(prefix, sandboxContainerName), command...)
	}
	quoted := make([]string, len(command))
	for i, arg := range command {
		quoted[i] = utils.ShellQuote(arg)
	}
	return strings.Join(quoted, " ")
}

// sandboxExecError names the timeout when --timeout ran out, and whether the
// command had started by then. An interruption before that stays
// context.Canceled so tnr exits with 130 and prints nothing.
func sandboxExecError(ctx context.Context, err error) error {
	sent := errors.Is(err, utils.ErrSandboxCommandInterrupted)
	switch {
	case ctx.Err() == context.DeadlineExceeded && sent:
		return clierr.Mark(fmt.Errorf("the command did not finish within %d seconds", sandboxExecTimeout))
	case ctx.Err() == context.DeadlineExceeded:
		return clierr.Mark(fmt.Errorf("timed out after %d seconds before the command started", sandboxExecTimeout))
	case ctx.Err() != nil && !sent:
		return ctx.Err()
	}
	return err
}
