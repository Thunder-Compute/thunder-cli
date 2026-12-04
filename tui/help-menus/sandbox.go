package helpmenus

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

// sandboxHelp describes one sandbox help page. Usage, commands and options
// are label and description pairs; examples are comment and command pairs.
type sandboxHelp struct {
	title    string
	subtitle string
	usage    [][2]string
	commands [][2]string
	options  [][2]string
	examples [][2]string
	notes    []string
}

func renderSandboxHelp(page sandboxHelp) {
	InitHelpStyles(os.Stdout)

	var output strings.Builder
	output.WriteString(HeaderStyle.Render(HelpHeader(page.title, page.subtitle)))

	section := func(name string) {
		output.WriteString(SectionStyle.Render("● " + name))
		output.WriteString("\n\n")
	}

	section("USAGE")
	for _, usage := range page.usage {
		output.WriteString("  ")
		if usage[0] != "" {
			output.WriteString(CommandStyle.Render(usage[0]))
			output.WriteString("   ")
		}
		output.WriteString(DescStyle.Render(usage[1]))
		output.WriteString("\n")
	}
	output.WriteString("\n")

	if len(page.commands) > 0 {
		section("COMMANDS")
		for _, command := range page.commands {
			output.WriteString("  ")
			output.WriteString(CommandStyle.Render(command[0]))
			output.WriteString("   ")
			output.WriteString(DescStyle.Render(command[1]))
			output.WriteString("\n")
		}
		output.WriteString("\n")
	}

	if len(page.options) > 0 {
		section("OPTIONS")
		for _, option := range page.options {
			output.WriteString("  ")
			output.WriteString(FlagStyle.Render(option[0]))
			output.WriteString("\n    ")
			output.WriteString(DescStyle.Render(option[1]))
			output.WriteString("\n")
		}
		output.WriteString("\n")
	}

	if len(page.examples) > 0 {
		section("EXAMPLES")
		for _, example := range page.examples {
			output.WriteString("  ")
			output.WriteString(ExampleStyle.Render("# " + example[0]))
			output.WriteString("\n  ")
			output.WriteString(CommandTextStyle.Render(example[1]))
			output.WriteString("\n\n")
		}
	}

	if len(page.notes) > 0 {
		section("NOTES")
		for _, note := range page.notes {
			output.WriteString("  ")
			output.WriteString(DescStyle.Render("• " + note))
			output.WriteString("\n")
		}
		output.WriteString("\n")
	}

	fmt.Fprint(os.Stdout, output.String())
}

func RenderSandboxHelp(cmd *cobra.Command) {
	renderSandboxHelp(sandboxHelp{
		title:    "SANDBOX COMMAND",
		subtitle: "Manage Thunder Compute sandboxes",
		usage:    [][2]string{{"", "tnr sandbox <command>"}},
		commands: [][2]string{
			{"create", "Create a sandbox"},
			{"list", "List sandboxes"},
			{"wait-until-ready", "Wait until a sandbox is ready"},
			{"terminate", "Terminate a sandbox"},
			{"exec", "Run a command in a sandbox"},
			{"images", "List prepared sandbox images"},
			{"logs", "Show lifecycle logs (not command output)"},
		},
		notes: []string{
			"Sandboxes are addressed by their sbx- ID; names are only labels",
			"Run 'tnr sandbox <command> --help' for details on a specific command",
		},
	})
}

func RenderSandboxCreateHelp(cmd *cobra.Command) {
	renderSandboxHelp(sandboxHelp{
		title:    "SANDBOX CREATE COMMAND",
		subtitle: "Create a sandbox and return while it starts",
		usage:    [][2]string{{"", "tnr sandbox create [flags]"}},
		options: [][2]string{
			{"--cpu", "CPU count (default 4)"},
			{"--memory", "Memory in GiB (default 32)"},
			{"--storage", "Storage in GiB (default 50)"},
			{"--gpu-type", "A6000, A100, A100XL or H100; omit for a CPU-only sandbox"},
			{"--gpu-count", "Number of GPUs (default 1 with --gpu-type)"},
			{"--name", "Optional label for the sandbox"},
			{"--timeout", "Seconds it runs once ready before it is terminated (default 300, 0 for no limit)"},
			{"--block-network", "Block all outbound internet access"},
			{"--env", "Environment variable KEY=VALUE (repeatable)"},
			{"--image-id", "Ready container image from 'tnr sandbox images'; omit for a plain VM"},
			{"--workspace", "Workspace name or ID (defaults to TNR_WORKSPACE, then main)"},
			{"--timing-sensitive", "Pass the GPUs through whole for precise GPU timing; requires --image-id"},
		},
		examples: [][2]string{
			{"A CPU-only sandbox", "tnr sandbox create"},
			{"One A6000 for an hour, without internet access", "tnr sandbox create --gpu-type A6000 --timeout 3600 --block-network"},
			{"A sandbox running a container image in another workspace", "tnr sandbox create --image-id <image_id> --workspace research"},
			{"A GPU benchmark that depends on timing", "tnr sandbox create --gpu-type A6000 --image-id <image_id> --timing-sensitive"},
		},
		notes: []string{
			"Resource defaults match the Python SDK: 4 CPUs, 32 GiB memory and 50 GiB storage; tnr never prompts",
			"Resources must fit a configured sandbox spec; the API refuses a request that does not",
			"The sandbox is still starting when tnr returns; use 'tnr sandbox wait-until-ready <sandbox_id>' before running commands",
		},
	})
}

func RenderSandboxListHelp(cmd *cobra.Command) {
	renderSandboxHelp(sandboxHelp{
		title:    "SANDBOX LIST COMMAND",
		subtitle: "List and monitor your sandboxes",
		usage:    [][2]string{{"", "tnr sandbox list [--status <status>] [--workspace <name_or_id>] [--watch]"}},
		options: [][2]string{
			{"--status", "active (default), all, created, ready, finished or failed"},
			{"--workspace", "Workspace name or ID (defaults to TNR_WORKSPACE, then main)"},
			{"--watch", "Monitor until Q; requires a terminal and cannot be combined with --json"},
		},
		examples: [][2]string{
			{"Display them once and exit", "tnr sandbox list"},
			{"Monitor running and starting sandboxes until you press Q", "tnr sandbox list --watch"},
			{"List every sandbox, including terminated ones", "tnr sandbox list --status all"},
			{"List the active sandboxes in another workspace", "tnr sandbox list --workspace research"},
		},
	})
}

func RenderSandboxTerminateHelp(cmd *cobra.Command) {
	renderSandboxHelp(sandboxHelp{
		title:    "SANDBOX TERMINATE COMMAND",
		subtitle: "Terminate a sandbox",
		usage: [][2]string{
			{"Interactive", "tnr sandbox terminate [--workspace <name_or_id>]"},
			{"Non-interactive", "tnr sandbox terminate <sandbox_id> --yes"},
		},
		options: [][2]string{
			{"--workspace", "Workspace name or ID for the picker (defaults to TNR_WORKSPACE, then main)"},
		},
		examples: [][2]string{
			{"Choose an active sandbox from a list", "tnr sandbox terminate"},
			{"Terminate one sandbox without a prompt", "tnr sandbox terminate sbx-0123456789abcdef --yes"},
		},
		notes: []string{
			"Termination is immediate and cannot be undone",
			"Without a terminal, give the sandbox ID and --yes",
			"A sandbox ID selects its own workspace, independently of --workspace or TNR_WORKSPACE",
		},
	})
}

func RenderSandboxWaitHelp(cmd *cobra.Command) {
	renderSandboxHelp(sandboxHelp{
		title:    "SANDBOX WAIT-UNTIL-READY COMMAND",
		subtitle: "Wait until a sandbox is ready, like the SDK's wait_until_ready()",
		usage:    [][2]string{{"", "tnr sandbox wait-until-ready <sandbox_id> [--timeout <seconds>]"}},
		options: [][2]string{
			{"--timeout", "Seconds to wait for readiness (default 300, 0 for no limit)"},
		},
		examples: [][2]string{
			{"Wait before running a command", "tnr sandbox wait-until-ready sbx-0123456789abcdef && tnr sandbox exec sbx-0123456789abcdef -- nvidia-smi"},
		},
		notes: []string{
			"Exits successfully when ready, or with an error if startup fails or the wait times out",
			"Waits for sandbox initialization, not application health",
			"Timeout and cancellation stop waiting; they do not terminate the sandbox or change its lifetime",
			"With --json, returns the ready sandbox record",
		},
	})
}

func RenderSandboxExecHelp(cmd *cobra.Command) {
	renderSandboxHelp(sandboxHelp{
		title:    "SANDBOX EXEC COMMAND",
		subtitle: "Run a command in a sandbox",
		usage:    [][2]string{{"", "tnr sandbox exec <sandbox_id> -- <command> [args...]"}},
		options: [][2]string{
			{"--timeout", "Seconds to wait for the command before giving up (default 0, no limit)"},
			{"--pty", "Interactive terminal, like SDK exec(pty=True); requires terminal stdin/stdout and cannot use --json"},
		},
		examples: [][2]string{
			{"Check the GPU", "tnr sandbox exec sbx-0123456789abcdef -- nvidia-smi"},
			{"Run a shell pipeline", "tnr sandbox exec sbx-0123456789abcdef -- sh -c 'ls / | wc -l'"},
			{"Feed a script on stdin", "tnr sandbox exec sbx-0123456789abcdef -- python3 - < train.py"},
			{"Open an interactive shell", "tnr sandbox exec --pty sbx-0123456789abcdef -- sh"},
		},
		notes: []string{
			"tnr exits with the command's exit code",
			"Output streams as it is produced; with --json it is collected into one object with exit_code, stdout and stderr",
			"On timeout or interruption, the remote command may still be running; this CLI cannot reattach to it",
			"JSON failures preserve captured stdout and stderr, with error and a null exit_code when the remote result is unknown",
			"Without --pty, piped input is forwarded and stdout/stderr remain separate; --pty merges output into the terminal",
			"In an interactive terminal, Ctrl+C interrupts the remote foreground command; exit leaves the shell",
			"In a sandbox created with --image-id, the command runs inside its container",
			"Works in any workspace you can use; tnr gets an SSH certificate for the sandbox's own workspace",
		},
	})
}

func RenderSandboxImagesHelp(cmd *cobra.Command) {
	renderSandboxHelp(sandboxHelp{
		title:    "SANDBOX IMAGES COMMAND",
		subtitle: "Discover prepared images for sandbox creation",
		usage:    [][2]string{{"", "tnr sandbox images [--workspace <name_or_id>] [--json]"}},
		options:  [][2]string{{"--workspace", "Workspace name or ID (defaults to TNR_WORKSPACE, then main)"}},
		examples: [][2]string{{"Find images in a workspace", "tnr sandbox images --workspace research"}, {"Use a READY container image", "tnr sandbox create --image-id <id> --workspace research"}},
		notes:    []string{"IDs are printed in full so they can be copied into --image-id", "Prepare new images using the Python SDK's Image.from_registry() or Image.from_dockerfile(), then Client.resolve_image(); see the CLI README for an example", "BUILDING and FAILED images cannot be used; VM-root images are listed but CLI creation currently supports container images"},
	})
}

func RenderSandboxLogsHelp(cmd *cobra.Command) {
	renderSandboxHelp(sandboxHelp{
		title:    "SANDBOX LOGS COMMAND",
		subtitle: "Inspect sandbox startup and termination events",
		usage:    [][2]string{{"", "tnr sandbox logs <sandbox_id> [--json]"}},
		examples: [][2]string{{"Diagnose a sandbox that failed to become ready", "tnr sandbox logs sbx-0123456789abcdef"}},
		notes:    []string{"Prints all available lifecycle events once; these are not command stdout/stderr", "The sandbox ID selects its workspace, independently of TNR_WORKSPACE", "Command output streams through exec; durable process recovery is available through the Python SDK"},
	})
}
