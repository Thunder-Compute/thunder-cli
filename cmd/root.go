package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/Thunder-Compute/thunder-cli/internal/clierr"
	"github.com/Thunder-Compute/thunder-cli/internal/outputmode"
	"github.com/Thunder-Compute/thunder-cli/internal/tty"

	"github.com/Thunder-Compute/thunder-cli/api"
	"github.com/Thunder-Compute/thunder-cli/internal/autoupdate"
	"github.com/Thunder-Compute/thunder-cli/internal/pastdue"
	"github.com/Thunder-Compute/thunder-cli/internal/updatepolicy"
	"github.com/Thunder-Compute/thunder-cli/internal/version"
	"github.com/Thunder-Compute/thunder-cli/tui"
	helpmenus "github.com/Thunder-Compute/thunder-cli/tui/help-menus"
	"github.com/Thunder-Compute/thunder-cli/utils"
)

// Global flags for non-interactive / automation mode.
var (
	JSONOutput bool
	YesFlag    bool
)

// rootCmd represents the base command when called without any subcommands
var rootCmd = &cobra.Command{
	Use:           "tnr",
	Short:         "Thunder Compute CLI",
	Long:          "tnr is the command-line interface for Thunder Compute.\nUse it to manage and connect to your Thunder Compute instances.",
	SilenceErrors: true,
	Args:          wrapArgs(cobra.NoArgs),
	RunE: func(cmd *cobra.Command, args []string) error {
		if v, err := cmd.Flags().GetBool("version"); err == nil && v {
			printVersion(cmd)
			return nil
		}
		return cmd.Help()
	},
}

func versionTemplate() string {
	return fmt.Sprintf("tnr version %s\n", version.BuildVersion)
}

func printVersion(cmd *cobra.Command) {
	if JSONOutput {
		printJSON(map[string]string{"version": version.BuildVersion})
		return
	}
	fmt.Fprint(cmd.OutOrStdout(), versionTemplate())
}

// Execute adds all child commands to the root command and sets flags appropriately.
// Returns the process exit code; main is responsible for os.Exit so deferred tty
// restore runs on every path (os.Exit skips defers).
func Execute() int {
	requestedJSON := outputmode.JSONRequested(os.Args[1:])
	JSONOutput = requestedJSON
	tui.SetNonInteractive(JSONOutput)

	// Heal an inherited-broken tty (e.g. left in raw mode by a previous tnr
	// process that was SIGKILL'd) before snapshotting. Detect-and-heal only
	// touches the tty when canonical cooked-mode bits are missing, so users
	// with custom termios setups are unaffected. No-op on Windows.
	tty.Heal()
	// Snapshot tty state on entry so a panic or error-return from any subcommand
	// (typically a Bubble Tea TUI that put the terminal in raw mode and didn't
	// get a chance to restore it) doesn't strand the user's shell.
	restoreTTY := tty.Snapshot()
	defer restoreTTY()
	defer func() {
		if r := recover(); r != nil {
			restoreTTY()
			panic(r)
		}
	}()

	// Classify cancellation before Cobra's automatic usage output.
	silenceUsage := rootCmd.SilenceUsage
	rootCmd.SilenceUsage = true
	c, err := rootCmd.ExecuteC()
	rootCmd.SilenceUsage = silenceUsage
	if err != nil {
		// pflag may overwrite a pre-detected true value while rejecting an
		// invalid --json value. Error rendering still needs to honor the user's
		// request for structured output.
		JSONOutput = requestedJSON
		tui.SetNonInteractive(JSONOutput)
		var exitErr *exitCodeError
		if errors.As(err, &exitErr) {
			return exitErr.code
		}
		if errors.Is(err, tui.ErrCancelled) {
			return 0
		}
		if errors.Is(err, context.Canceled) {
			var submissionErr *reportSubmissionError
			if JSONOutput || errors.As(err, &submissionErr) {
				PrintError(err)
			}
			return 130
		}
		if !silenceUsage && c != nil && !c.SilenceUsage && c.CalledAs() != "" {
			rootCmd.Println(c.UsageString())
		}
		if !isUserError(err) {
			sentry.WithScope(func(scope *sentry.Scope) {
				scope.SetTag("source", "catch_all")
				if c != nil {
					scope.SetTag("command", c.Name())
				}
				sentry.CaptureException(err)
			})
			sentry.Flush(2 * time.Second)
		}
		PrintError(err)
		return 1
	}
	return 0
}

var userErrorSubstrings = []string{
	// Cobra internals (no hook to wrap these at source)
	"unknown command",
	"unknown shorthand flag",
	"unknown flag",
	"flag needs an argument",
	"invalid argument",
	// OS/exec and net/http stdlib errors
	"no such file or directory",
	"executable file not found",
	"invalid header field value",
	"could not open a new TTY",
	"authentication timeout",
}

func isCancellationOrTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return false
}

func isUserError(err error) bool {
	if err == nil {
		return false
	}
	if clierr.IsUserFacing(err) {
		return true
	}
	if errors.Is(err, utils.ErrSSHUnreachable) {
		return true
	}
	// A persistent auth failure that survived key regeneration means the
	// instance's sshd genuinely won't serve a freshly added key — a broken-node
	// condition the user resolves by recreating the instance, not a CLI bug.
	if errors.Is(err, utils.ErrPersistentAuthFailure) {
		return true
	}
	// Cached SSH key exists but the OS denied the read (Windows NTFS ACLs,
	// antivirus). A local environment issue on the user's machine, not a CLI bug.
	if errors.Is(err, utils.ErrKeyUnreadable) {
		return true
	}
	var notExistErr *pflag.NotExistError
	if errors.As(err, &notExistErr) {
		return true
	}
	var valueReqErr *pflag.ValueRequiredError
	if errors.As(err, &valueReqErr) {
		return true
	}
	var invalidValErr *pflag.InvalidValueError
	if errors.As(err, &invalidValErr) {
		return true
	}
	var invalidSyntaxErr *pflag.InvalidSyntaxError
	if errors.As(err, &invalidSyntaxErr) {
		return true
	}
	// Transport-level HTTP failures (DNS, conn refused, TLS, EOF, reset):
	// classified at the api.Client boundary. Never a CLI bug.
	if errors.Is(err, api.ErrTransport) {
		return true
	}
	if isCancellationOrTimeout(err) {
		return true
	}
	// API 4xx responses are always user errors (auth, validation, not found, etc.).
	// Server errors (5xx) are captured separately in doRequest.
	var apiErr *api.APIError
	if errors.As(err, &apiErr) {
		return true
	}
	msg := err.Error()
	for _, sub := range userErrorSubstrings {
		if strings.Contains(msg, sub) {
			return true
		}
	}
	return false
}

func init() {
	tui.InitCommonStyles(os.Stdout)
	if rootCmd.Flags().Lookup("version") == nil {
		rootCmd.Flags().BoolP("version", "v", false, "Show version information")
	}

	rootCmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return fmt.Errorf("%w: %w", ErrUsage, err)
	})

	rootCmd.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		tui.SetNonInteractive(JSONOutput)
		checkIfUpdateNeeded(cmd)
		kickoffSubscriptionCheck(cmd)
		showCachedSubscriptionWarning(cmd)
		return nil
	}

	rootCmd.SetHelpFunc(wrapHelp(helpmenus.RenderRootHelp))

	completionCmd := &cobra.Command{
		Use:   "completion [shell]",
		Short: "Generate the autocompletion script for tnr for the specified shell",
		Args:  wrapArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCompletion("bash")
		},
	}

	completionCmd.SetHelpFunc(wrapHelp(helpmenus.RenderCompletionHelp))

	completionCmd.AddCommand(&cobra.Command{
		Use:   "bash",
		Short: "Generate the autocompletion script for bash",
		Args:  wrapArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCompletion("bash")
		},
	})

	completionCmd.AddCommand(&cobra.Command{
		Use:   "zsh",
		Short: "Generate the autocompletion script for zsh",
		Args:  wrapArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCompletion("zsh")
		},
	})

	completionCmd.AddCommand(&cobra.Command{
		Use:   "fish",
		Short: "Generate the autocompletion script for fish",
		Args:  wrapArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCompletion("fish")
		},
	})

	completionCmd.AddCommand(&cobra.Command{
		Use:   "powershell",
		Short: "Generate the autocompletion script for powershell",
		Args:  wrapArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCompletion("powershell")
		},
	})

	rootCmd.AddCommand(completionCmd)

	// Here you will define your flags and configuration settings.
	// Cobra supports persistent flags, which, if defined here,
	// will be global for your application.

	// rootCmd.PersistentFlags().StringVar(&cfgFile, "config", "", "config file (default is $HOME/.thunder-cli-draft.yaml)")

	rootCmd.PersistentFlags().BoolVar(&JSONOutput, "json", false, "Output in JSON format (non-interactive)")
	rootCmd.PersistentFlags().BoolVarP(&YesFlag, "yes", "y", false, "Skip confirmation prompts")

	// Cobra also supports local flags, which will only run
	// when this action is called directly.
	rootCmd.Flags().BoolP("toggle", "t", false, "Help message for toggle")
}

func runCompletion(shell string) error {
	var output bytes.Buffer
	var destination io.Writer = os.Stdout
	if JSONOutput {
		destination = &output
	}

	var err error
	switch shell {
	case "bash":
		err = rootCmd.GenBashCompletionV2(destination, true)
	case "zsh":
		err = rootCmd.GenZshCompletion(destination)
	case "fish":
		err = rootCmd.GenFishCompletion(destination, true)
	case "powershell":
		err = rootCmd.GenPowerShellCompletion(destination)
	default:
		return usageErr("unsupported completion shell %q", shell)
	}
	if err != nil {
		return fmt.Errorf("failed to generate %s completion: %w", shell, err)
	}
	if JSONOutput {
		printJSON(map[string]string{"shell": shell, "script": output.String()})
	}
	return nil
}

func checkIfUpdateNeeded(cmd *cobra.Command) {
	if shouldSkipUpdateCheck(cmd) {
		return
	}

	if os.Getenv("TNR_NO_SELFUPDATE") == "1" {
		return
	}

	ctx := context.Background()

	// Apply any previously staged Windows update before checking again.
	if err := autoupdate.FinalizeWindowsSwap(); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: failed to finalize staged Windows update: %v\n", err)
	}

	policyResult, err := updatepolicy.Check(ctx, version.BuildVersion, false)
	if err != nil {
		// Update checks hit external services (GitHub API). Any failure —
		// timeouts, 5xx, network errors — is not actionable from Sentry.
		fmt.Fprintf(os.Stderr, "Warning: update check failed: %v\n", err)
		return
	}

	if !policyResult.Mandatory && !policyResult.Optional {
		return
	}

	if policyResult.Mandatory {
		handleMandatoryUpdate(ctx, policyResult, false)
		return
	}

	handleOptionalUpdate(ctx, policyResult)
}

func handleMandatoryUpdate(parentCtx context.Context, res updatepolicy.Result, manual bool) {
	displayCurrent := displayVersion(res.CurrentVersion)
	displayMin := displayVersion(res.MinVersion)
	fmt.Fprintf(os.Stderr, "⚠ Update required: current %s, minimum %s.\n", displayCurrent, displayMin)

	binPath, _ := getCurrentBinaryPath()
	if binPath != "" && autoupdate.IsPMManaged(binPath) {
		pm := detectPackageManager(binPath)
		switch pm {
		case "homebrew":
			fmt.Fprintln(os.Stderr, "This installation is managed by Homebrew. Please run 'brew update' and then 'brew upgrade tnr' to update.")
		case "scoop":
			fmt.Fprintln(os.Stderr, "This installation is managed by Scoop. Please run 'scoop update tnr' to update.")
		case "winget":
			fmt.Fprintln(os.Stderr, "This installation is managed by Windows Package Manager. Please run 'winget upgrade Thunder.tnr' to update.")
		default:
			fmt.Fprintln(os.Stderr, "This installation is managed by a package manager. Please upgrade using brew/winget/scoop or reinstall the latest release.")
		}
		os.Exit(1)
	}

	if manual {
		fmt.Fprintln(os.Stderr, "Installing update...")
	} else {
		fmt.Fprintln(os.Stderr, "Attempting automatic update, you may be prompted for your system password...")
	}
	updateCtx, cancel := context.WithTimeout(parentCtx, 5*time.Minute)
	defer cancel()

	if err := runSelfUpdate(updateCtx, res); err != nil {
		// Capture update failures to Sentry
		sentry.WithScope(func(scope *sentry.Scope) {
			scope.SetTag("operation", "mandatory_update")
			scope.SetTag("current_version", res.CurrentVersion)
			scope.SetTag("target_version", res.LatestVersion)
			scope.SetLevel(sentry.LevelError)
			sentry.CaptureException(err)
		})
		if manual {
			fmt.Fprintf(os.Stderr, "Update failed: %v\n", err)
		} else {
			fmt.Fprintf(os.Stderr, "Automatic update failed: %v\n", err)
		}
		fmt.Fprintf(os.Stderr, "Download the latest version from GitHub: https://github.com/Thunder-Compute/thunder-cli/releases/tag/%s and reinstall the CLI.\n", releaseTag(res))
		os.Exit(1)
	}

	// Try to finalize the update immediately if possible (Windows only, when already elevated or writable)
	binPath, _ = getCurrentBinaryPath()
	if binPath != "" {
		shouldReexec, err := autoupdate.TryFinalizeStagedUpdateImmediately(parentCtx, binPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Update staged successfully. Please re-run your command to complete the update.")
			os.Exit(0)
		}
		if shouldReexec {
			fmt.Fprintf(os.Stderr, "Updated tnr to %s.\n", displayVersion(res.LatestVersion))
			os.Exit(0)
		}
	}

	fmt.Fprintf(os.Stderr, "Updated tnr to %s.\n", displayVersion(res.LatestVersion))
	os.Exit(0)
}

func handleOptionalUpdate(parentCtx context.Context, res updatepolicy.Result) {
	binPath, _ := getCurrentBinaryPath()
	if binPath != "" && autoupdate.IsPMManaged(binPath) {
		pm := detectPackageManager(binPath)
		switch pm {
		case "homebrew":
			fmt.Printf("⚠ Update available: %s → %s. For Homebrew, run 'brew update' and then 'brew upgrade tnr'.\n",
				displayVersion(res.CurrentVersion), displayVersion(res.LatestVersion))
		case "scoop":
			fmt.Printf("⚠ Update available: %s → %s. For Scoop, run 'scoop update tnr'.\n",
				displayVersion(res.CurrentVersion), displayVersion(res.LatestVersion))
		case "winget":
			fmt.Printf("⚠ Update available: %s → %s. For Windows Package Manager, run 'winget upgrade Thunder.tnr'.\n",
				displayVersion(res.CurrentVersion), displayVersion(res.LatestVersion))
		default:
			fmt.Printf("⚠ Update available: %s → %s. Update via your package manager (e.g. brew upgrade tnr).\n",
				displayVersion(res.CurrentVersion), displayVersion(res.LatestVersion))
		}
		return
	}

	lastAttempt, err := updatepolicy.ReadOptionalUpdateAttempt(res.LatestVersion)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: unable to read optional update cache: %v\n", err)
	}
	if !lastAttempt.IsZero() && time.Since(lastAttempt) < updatepolicy.OptionalUpdateTTL {
		fmt.Printf("Update available: %s → %s. Automatic update skipped (last attempt %s). Run 'tnr update' to retry now.\n",
			displayVersion(res.CurrentVersion), displayVersion(res.LatestVersion), lastAttempt.Format(time.RFC1123))
		return
	}

	if !res.ChecksumUnavailable {
		fmt.Printf("Automatically updating to %s. Please wait...\n", displayVersion(res.LatestVersion))
	}

	updateCtx, cancel := context.WithTimeout(parentCtx, 5*time.Minute)
	defer cancel()

	updateErr := runSelfUpdate(updateCtx, res)
	if updateErr != nil {
		if !res.ChecksumUnavailable {
			if err := updatepolicy.WriteOptionalUpdateAttempt(res.LatestVersion, time.Now()); err != nil {
				fmt.Fprintf(os.Stderr, "Warning: failed to record optional update attempt: %v\n", err)
			}
		}
		sentry.WithScope(func(scope *sentry.Scope) {
			scope.SetTag("operation", "optional_update")
			scope.SetTag("current_version", res.CurrentVersion)
			scope.SetTag("target_version", res.LatestVersion)
			scope.SetLevel(sentry.LevelWarning)
			sentry.CaptureException(updateErr)
		})
		fmt.Fprintf(os.Stderr, "Warning: optional update failed: %v\n", updateErr)
		fmt.Fprintln(os.Stderr, "Run 'tnr update' to retry now. Continuing with your command.")
		return
	}
	fmt.Printf("Updated tnr to %s. Please re-run your command.\n", displayVersion(res.LatestVersion))
	os.Exit(0)
}

func runSelfUpdate(ctx context.Context, res updatepolicy.Result) error {
	// Refuse before downloading anything. autoupdate.PerformUpdate enforces this
	// again on the archive itself; this is here so the user gets a message that
	// names the real problem rather than a checksum error after a 100MB download.
	if res.ChecksumUnavailable {
		return fmt.Errorf(
			"cannot verify the %s release archive, so it will not be installed: %w",
			displayVersion(res.LatestVersion), res.ChecksumError,
		)
	}

	source := autoupdate.Source{
		Version:     res.LatestVersion,
		ReleaseTag:  releaseTag(res),
		AssetURL:    res.AssetURL,
		Checksum:    res.ExpectedSHA256,
		ChecksumURL: res.ChecksumURL,
	}
	if err := autoupdate.PerformUpdate(ctx, source); err != nil {
		if errors.Is(err, autoupdate.ErrChecksumMismatch) {
			if cacheErr := updatepolicy.ClearChecksumCache(res.LatestVersion); cacheErr != nil {
				fmt.Fprintf(os.Stderr, "Warning: failed to clear cached checksum: %v\n", cacheErr)
			}
		}
		return err
	}
	if err := updatepolicy.ClearOptionalUpdateAttempt(); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: failed to clear optional update cache: %v\n", err)
	}
	return nil
}

func releaseTag(res updatepolicy.Result) string {
	tag := res.LatestTag
	if tag == "" {
		tag = res.LatestVersion
	}
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return ""
	}
	if !strings.HasPrefix(tag, "v") && !strings.HasPrefix(tag, "V") {
		tag = "v" + tag
	}
	return tag
}

func displayVersion(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "unknown"
	}
	if strings.HasPrefix(v, "v") || strings.HasPrefix(v, "V") {
		return v
	}
	return "v" + v
}

func getCurrentBinaryPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

func detectPackageManager(binPath string) string {
	p := strings.ToLower(binPath)
	if strings.Contains(p, "/opt/homebrew/") || strings.Contains(p, "/usr/local/cellar/") {
		return "homebrew"
	}
	if strings.Contains(p, "\\scoop\\apps\\") {
		return "scoop"
	}
	if strings.Contains(p, "windowsapps") {
		return "winget"
	}
	return ""
}

// kickoffSubscriptionCheck launches a fire-and-forget refresh of the
// subscription-status cache so subsequent commands can surface a past_due
// warning. Never blocks the current command and silently no-ops when no auth
// is configured. Skipped under --json so scripted output stays clean.
func kickoffSubscriptionCheck(cmd *cobra.Command) {
	if shouldSkipSubscriptionCheck(cmd) {
		return
	}
	cfg, err := LoadConfig()
	if err != nil || cfg == nil || cfg.Token == "" {
		return
	}
	go refreshSubscriptionStatus(context.Background(), cfg)
}

func refreshSubscriptionStatus(ctx context.Context, cfg *Config) {
	apiURL, err := authenticatedAPIURL(cfg)
	if err != nil {
		return
	}
	// The CLI can exit mid-request, so background checks must not rotate refresh tokens.
	client := api.NewClient(cfg.Token, apiURL)
	pastdue.Refresh(ctx, client)
}

func showCachedSubscriptionWarning(cmd *cobra.Command) {
	if shouldSkipSubscriptionCheck(cmd) {
		return
	}
	if msg := pastdue.CachedWarning(); msg != "" {
		fmt.Fprintln(os.Stderr, tui.ErrorStyle().Render("⚠ Warning: "+msg))
	}
}

func shouldSkipSubscriptionCheck(cmd *cobra.Command) bool {
	if JSONOutput {
		return true
	}
	if cmd == nil {
		return true
	}
	for current := cmd; current != nil; current = current.Parent() {
		switch current.Name() {
		case "help", "completion", "version", "login", "logout", "report":
			return true
		}
	}
	if helpFlag := cmd.Flags().Lookup("help"); helpFlag != nil && helpFlag.Changed {
		return true
	}
	if versionFlag := cmd.Flags().Lookup("version"); versionFlag != nil && versionFlag.Changed {
		return true
	}
	return false
}

func shouldSkipUpdateCheck(cmd *cobra.Command) bool {
	if JSONOutput {
		return true
	}
	if cmd == nil {
		return false
	}

	for current := cmd; current != nil; current = current.Parent() {
		switch current.Name() {
		case "help", "completion", "version":
			return true
		}

		if current.Annotations != nil && current.Annotations["skipUpdateCheck"] == "true" {
			return true
		}
	}

	if helpFlag := cmd.Flags().Lookup("help"); helpFlag != nil && helpFlag.Changed {
		return true
	}
	if versionFlag := cmd.Flags().Lookup("version"); versionFlag != nil && versionFlag.Changed {
		return true
	}

	return false
}
