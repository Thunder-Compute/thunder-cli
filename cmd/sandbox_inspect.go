package cmd

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	helpmenus "github.com/Thunder-Compute/thunder-cli/tui/help-menus"
	"github.com/Thunder-Compute/thunder-cli/utils"
)

var sandboxImagesCmd = &cobra.Command{
	Use:   "images",
	Short: "List prepared sandbox images",
	Args:  wrapArgs(cobra.NoArgs),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		cmd.SetContext(ctx)
		client, err := getAuthenticatedClient()
		if err != nil {
			return err
		}
		workspaceID, err := sandboxWorkspace(cmd, client)
		if err != nil {
			return err
		}
		images, err := client.ListSandboxImages(ctx, workspaceID)
		if err != nil {
			return fmt.Errorf("failed to list sandbox images: %w", err)
		}
		if JSONOutput {
			printJSON(images)
			return nil
		}
		if len(images) == 0 {
			fmt.Println("No images found. Prepare an image with the Python SDK's Image.from_registry() or Image.from_dockerfile() and Client.resolve_image().")
			return nil
		}
		for _, image := range images {
			mode := image.Mode
			if mode == "" {
				mode = "container"
			}
			fmt.Printf("%s\n  %s | %s | %s\n", image.ID, image.DisplayName, image.State, mode)
			if image.Failure != "" {
				fmt.Printf("  %s\n", image.Failure)
			}
		}
		fmt.Printf("Use a READY container image with: tnr sandbox create --workspace %s --image-id <id>\n", utils.ShellQuote(workspaceID))
		return nil
	},
}

var sandboxLogsCmd = &cobra.Command{
	Use:   "logs <sandbox_id>",
	Short: "Show sandbox lifecycle logs (not command output)",
	Args:  wrapArgs(cobra.ExactArgs(1)),
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateSandboxID(args[0]); err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		client, err := getAuthenticatedClient()
		if err != nil {
			return err
		}
		logs, err := client.ListSandboxLogs(ctx, args[0])
		if err != nil {
			return fmt.Errorf("failed to fetch sandbox logs: %w", err)
		}
		if JSONOutput {
			printJSON(logs)
			return nil
		}
		if len(logs) == 0 {
			fmt.Println("No lifecycle logs found.")
			return nil
		}
		for _, log := range logs {
			fmt.Printf("%s  %s", log.Timestamp.Format(time.RFC3339), log.Event)
			if log.Data.Phase != "" {
				fmt.Printf(" [%s]", log.Data.Phase)
			}
			if log.Data.Message != "" {
				fmt.Printf("  %s", log.Data.Message)
			}
			fmt.Println()
		}
		return nil
	},
}

func init() {
	sandboxImagesCmd.Flags().String("workspace", "", "Workspace name or ID (defaults to TNR_WORKSPACE, then main)")
	sandboxImagesCmd.SetHelpFunc(wrapHelp(helpmenus.RenderSandboxImagesHelp))
	sandboxLogsCmd.SetHelpFunc(wrapHelp(helpmenus.RenderSandboxLogsHelp))
	sandboxCmd.AddCommand(sandboxImagesCmd, sandboxLogsCmd)
}
