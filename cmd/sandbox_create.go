package cmd

import (
	"context"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Thunder-Compute/thunder-cli/api"
	"github.com/Thunder-Compute/thunder-cli/tui"
	helpmenus "github.com/Thunder-Compute/thunder-cli/tui/help-menus"
)

const defaultSandboxTimeoutSeconds = 300

// sandboxRequiredFlags are the resources the API has no default for.
var sandboxRequiredFlags = []string{"cpu", "memory", "storage"}

// sandboxGPUTypes are the GPU types the sandbox API accepts.
var sandboxGPUTypes = []string{"A6000", "A100", "A100XL", "H100"}

var (
	sandboxCreateName            string
	sandboxCreateGPUType         string
	sandboxCreateGPUCount        int
	sandboxCreateCPU             int
	sandboxCreateMemory          int
	sandboxCreateStorage         int
	sandboxCreateTimeout         int
	sandboxCreateBlockNetwork    bool
	sandboxCreateEnv             []string
	sandboxCreateImageID         string
	sandboxCreateWorkspaceID     string
	sandboxCreateTimingSensitive bool
)

var sandboxCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a sandbox",
	Args:  wrapArgs(cobra.NoArgs),
	RunE: func(cmd *cobra.Command, args []string) error {
		return runSandboxCreate(cmd)
	},
}

func init() {
	sandboxCreateCmd.SetHelpFunc(wrapHelp(helpmenus.RenderSandboxCreateHelp))
	sandboxCmd.AddCommand(sandboxCreateCmd)

	flags := sandboxCreateCmd.Flags()
	flags.StringVar(&sandboxCreateName, "name", "", "Optional label for the sandbox")
	flags.StringVar(&sandboxCreateGPUType, "gpu-type", "", "GPU type: "+strings.Join(sandboxGPUTypes, ", ")+" (omit for a CPU-only sandbox)")
	flags.IntVar(&sandboxCreateGPUCount, "gpu-count", 0, "Number of GPUs (default 1 with --gpu-type)")
	flags.IntVar(&sandboxCreateCPU, "cpu", 0, "CPU count (required)")
	flags.IntVar(&sandboxCreateMemory, "memory", 0, "Memory in GiB (required)")
	flags.IntVar(&sandboxCreateStorage, "storage", 0, "Storage in GiB (required)")
	flags.IntVar(&sandboxCreateTimeout, "timeout", defaultSandboxTimeoutSeconds, "Seconds the sandbox runs once ready before it is stopped (0 for no limit)")
	flags.BoolVar(&sandboxCreateBlockNetwork, "block-network", false, "Block all outbound internet access")
	flags.StringArrayVar(&sandboxCreateEnv, "env", nil, "Environment variable KEY=VALUE (repeatable)")
	flags.StringVar(&sandboxCreateImageID, "image-id", "", "Ready container image to run (omit for a plain VM)")
	flags.StringVar(&sandboxCreateWorkspaceID, "workspace-id", "", "Workspace to create the sandbox in (default main)")
	flags.BoolVar(&sandboxCreateTimingSensitive, "timing-sensitive", false, "Pass the GPUs through whole for precise GPU timing (requires --image-id)")
}

func runSandboxCreate(cmd *cobra.Command) error {
	req, err := sandboxStartRequestFromFlags(cmd)
	if err != nil {
		return err
	}
	interactive := tui.IsInteractive() && !JSONOutput

	client, err := getAuthenticatedClient()
	if err != nil {
		return err
	}
	var specs api.SandboxSpecs
	if err := tui.RunWithBusySpinner("Fetching sandbox specs...", os.Stdout, func() error {
		var e error
		specs, e = client.GetSandboxSpecs(context.Background())
		return e
	}); err != nil {
		return fmt.Errorf("failed to fetch sandbox specs: %w", err)
	}

	if err := validateSandboxSpec(req.Spec, specs); err != nil {
		return err
	}

	var started *api.SandboxStartResponse
	start := func() error {
		var e error
		started, e = client.StartSandbox(context.Background(), req)
		return e
	}
	if interactive {
		err = tui.RunProgress("Creating sandbox...", start, nil)
	} else {
		fmt.Fprintln(os.Stderr, "Creating sandbox...")
		err = start()
	}
	if err != nil {
		return fmt.Errorf("failed to create sandbox: %w", err)
	}

	if JSONOutput {
		printJSON(started)
		return nil
	}
	PrintSuccessSimple("Sandbox created and starting")
	fmt.Println("ID: " + started.ID)
	return nil
}

// sandboxStartRequestFromFlags builds the start request from the flags and
// checks what can be checked without the configured specs.
func sandboxStartRequestFromFlags(cmd *cobra.Command) (api.SandboxStartRequest, error) {
	var req api.SandboxStartRequest

	var missing []string
	for _, flag := range sandboxRequiredFlags {
		if !cmd.Flags().Changed(flag) {
			missing = append(missing, "--"+flag)
		}
	}
	if len(missing) > 0 {
		return req, usageErr("missing required flag(s): %s", strings.Join(missing, ", "))
	}

	gpuType := strings.ToUpper(strings.TrimSpace(sandboxCreateGPUType))
	gpuCount := sandboxCreateGPUCount
	switch {
	case gpuType == "" && cmd.Flags().Changed("gpu-count"):
		return req, usageErr("--gpu-count requires --gpu-type")
	case gpuType != "" && !slices.Contains(sandboxGPUTypes, gpuType):
		return req, usageErr("unsupported GPU type %q; supported GPU types: %s", sandboxCreateGPUType, strings.Join(sandboxGPUTypes, ", "))
	case gpuType != "" && !cmd.Flags().Changed("gpu-count"):
		gpuCount = 1
	case gpuType != "" && gpuCount < 1:
		return req, usageErr("--gpu-count must be at least 1")
	}
	for _, resource := range []struct {
		flag  string
		value int
	}{{"cpu", sandboxCreateCPU}, {"memory", sandboxCreateMemory}, {"storage", sandboxCreateStorage}} {
		if resource.value < 1 {
			return req, usageErr("--%s must be at least 1", resource.flag)
		}
	}
	if sandboxCreateTimeout < 0 || int64(sandboxCreateTimeout) > math.MaxUint32 {
		return req, usageErr("--timeout must be between 0 and %d seconds", uint32(math.MaxUint32))
	}
	imageID, err := optionalIDFlag(cmd, "image-id", sandboxCreateImageID)
	if err != nil {
		return req, err
	}
	workspaceID, err := optionalIDFlag(cmd, "workspace-id", sandboxCreateWorkspaceID)
	if err != nil {
		return req, err
	}
	if sandboxCreateTimingSensitive && imageID == "" {
		return req, usageErr("--timing-sensitive requires --image-id")
	}

	env := map[string]string{}
	for _, entry := range sandboxCreateEnv {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || key == "" {
			return req, usageErr("--env must be KEY=VALUE (got %q)", entry)
		}
		env[key] = value
	}
	if len(env) == 0 {
		env = nil
	}

	internetAccess := "open"
	if sandboxCreateBlockNetwork {
		internetAccess = "closed"
	}

	req = api.SandboxStartRequest{
		WorkspaceID: workspaceID,
		ImageID:     imageID,
		Name:        sandboxCreateName,
		Spec: api.SandboxResourceSpec{
			CPUCount:   uint32(sandboxCreateCPU),
			MemoryGiB:  uint32(sandboxCreateMemory),
			StorageGiB: uint32(sandboxCreateStorage),
			GPUType:    gpuType,
			GPUCount:   uint32(gpuCount),
		},
		Env: env,
		Lifetime: api.SandboxLifetime{
			EnforceTTL:    sandboxCreateTimeout > 0,
			MaxTTLSeconds: uint32(sandboxCreateTimeout),
		},
		NetworkPolicy:   api.SandboxNetworkPolicy{InternetAccess: internetAccess},
		TimingSensitive: sandboxCreateTimingSensitive,
	}
	return req, nil
}

// validateSandboxSpec checks requested against the configured specs, so that
// a mistake names the supported specs or the allowed range.
func validateSandboxSpec(requested api.SandboxResourceSpec, specs api.SandboxSpecs) error {
	if len(specs) == 0 {
		return usageErr("no sandbox specs are configured")
	}
	key := "cpu_x0"
	if requested.GPUType != "" {
		key = fmt.Sprintf("%s_x%d", strings.ToLower(requested.GPUType), requested.GPUCount)
	}
	configured, ok := specs[key]
	if !ok {
		return usageErr("sandbox spec %s is not offered; supported specs: %s", key, strings.Join(sortedSandboxSpecKeys(specs), ", "))
	}
	for _, resource := range []struct {
		flag      string
		value     uint32
		supported api.SandboxResourceRange
	}{
		{"cpu", requested.CPUCount, configured.CPUs},
		{"memory", requested.MemoryGiB, configured.MemoryGiB},
		{"storage", requested.StorageGiB, configured.StorageGiB},
	} {
		if resource.value < resource.supported.Min || resource.value > resource.supported.Max {
			return usageErr("--%s %d is outside the range for %s: %d to %d", resource.flag, resource.value, key, resource.supported.Min, resource.supported.Max)
		}
	}
	return nil
}
