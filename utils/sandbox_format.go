package utils

import (
	"fmt"
	"time"

	"github.com/Thunder-Compute/thunder-cli/api"
)

const sandboxTimeFormat = "2006-01-02 15:04"

// FormatSandboxTime formats a sandbox timestamp in local time, or "-" when t
// is nil.
func FormatSandboxTime(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return t.Local().Format(sandboxTimeFormat)
}

// FormatSandboxExpiry reports when a sandbox's time limit ends, or that it has
// none.
func FormatSandboxExpiry(sandbox api.Sandbox) string {
	if sandbox.ExpiresAt != nil {
		return FormatSandboxTime(sandbox.ExpiresAt)
	}
	if !sandbox.Lifetime.EnforceTTL {
		return "never"
	}
	if sandbox.Status == api.SandboxStatusCreated {
		return fmt.Sprintf("%s after ready", time.Duration(sandbox.Lifetime.MaxTTLSeconds)*time.Second)
	}
	return "-"
}
