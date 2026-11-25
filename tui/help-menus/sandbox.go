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
			{"stop", "Stop a sandbox"},
			{"exec", "Run a command in a sandbox"},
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
		usage:    [][2]string{{"", "tnr sandbox create --cpu <count> --memory <GiB> --storage <GiB> [flags]"}},
		options: [][2]string{
			{"--cpu", "CPU count (required)"},
			{"--memory", "Memory in GiB (required)"},
			{"--storage", "Storage in GiB (required)"},
			{"--gpu-type", "A6000, A100, A100XL or H100; omit for a CPU-only sandbox"},
			{"--gpu-count", "Number of GPUs (default 1 with --gpu-type)"},
			{"--name", "Optional label for the sandbox"},
			{"--timeout", "Seconds it runs once ready before it is stopped (default 300, 0 for no limit)"},
			{"--block-network", "Block all outbound internet access"},
			{"--env", "Environment variable KEY=VALUE (repeatable)"},
			{"--image-id", "Ready container image to run commands in; omit for a plain VM"},
			{"--workspace-id", "Workspace to create the sandbox in (default main)"},
			{"--timing-sensitive", "Pass the GPUs through whole for precise GPU timing; requires --image-id"},
		},
		examples: [][2]string{
			{"A CPU-only sandbox", "tnr sandbox create --cpu 4 --memory 32 --storage 50"},
			{"One A6000 for an hour, without internet access", "tnr sandbox create --cpu 4 --memory 32 --storage 50 --gpu-type A6000 --timeout 3600 --block-network"},
			{"A sandbox running a container image in another workspace", "tnr sandbox create --cpu 4 --memory 32 --storage 50 --image-id <image_id> --workspace-id <workspace_id>"},
			{"A GPU benchmark that depends on timing", "tnr sandbox create --cpu 4 --memory 32 --storage 50 --gpu-type A6000 --image-id <image_id> --timing-sensitive"},
		},
		notes: []string{
			"--cpu, --memory and --storage are required; every other flag is optional, and tnr never prompts",
			"Resources must fit a configured sandbox spec; a request that does not is refused with the supported specs or range",
			"The sandbox is still starting when tnr returns; watch it with 'tnr sandbox list' and run commands once it is ready",
		},
	})
}

func RenderSandboxListHelp(cmd *cobra.Command) {
	renderSandboxHelp(sandboxHelp{
		title:    "SANDBOX LIST COMMAND",
		subtitle: "List and monitor your sandboxes",
		usage:    [][2]string{{"", "tnr sandbox list [--status <status>] [--workspace-id <workspace_id>] [--no-wait]"}},
		options: [][2]string{
			{"--status", "active (default), all, created, ready, finished or failed"},
			{"--workspace-id", "Workspace to list (default main)"},
			{"--no-wait", "Display the list once and exit without monitoring"},
		},
		examples: [][2]string{
			{"Monitor running and starting sandboxes until you press Q", "tnr sandbox list"},
			{"Display them once and exit", "tnr sandbox list --no-wait"},
			{"List every sandbox, including stopped ones", "tnr sandbox list --status all"},
			{"List the active sandboxes in another workspace", "tnr sandbox list --workspace-id <workspace_id>"},
		},
	})
}

func RenderSandboxStopHelp(cmd *cobra.Command) {
	renderSandboxHelp(sandboxHelp{
		title:    "SANDBOX STOP COMMAND",
		subtitle: "Stop a sandbox",
		usage: [][2]string{
			{"Interactive", "tnr sandbox stop"},
			{"Non-interactive", "tnr sandbox stop <sandbox_id> --yes"},
		},
		examples: [][2]string{
			{"Choose an active sandbox from a list", "tnr sandbox stop"},
			{"Stop one sandbox without a prompt", "tnr sandbox stop sbx-0123456789abcdef --yes"},
		},
		notes: []string{
			"Stopping is immediate and cannot be undone",
			"Without a terminal, give the sandbox ID and --yes",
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
		},
		examples: [][2]string{
			{"Check the GPU", "tnr sandbox exec sbx-0123456789abcdef -- nvidia-smi"},
			{"Run a shell pipeline", "tnr sandbox exec sbx-0123456789abcdef -- sh -c 'ls / | wc -l'"},
			{"Feed a script on stdin", "tnr sandbox exec sbx-0123456789abcdef -- python3 - < train.py"},
		},
		notes: []string{
			"tnr exits with the command's exit code",
			"Output streams as it is produced; with --json it is collected into one object with exit_code, stdout and stderr",
			"Standard input is forwarded when it is not a terminal; there is no interactive terminal",
			"In a sandbox created with --image-id, the command runs inside its container",
			"Works in any workspace you can use; tnr gets an SSH certificate for the sandbox's own workspace",
		},
	})
}
