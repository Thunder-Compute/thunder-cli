package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/Thunder-Compute/thunder-cli/internal/clierr"
)

type Workspace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ResolveWorkspace accepts the same names and IDs as the sandbox SDK.
// Main and ws- IDs need no discovery request.
func (c *Client) ResolveWorkspace(ctx context.Context, reference string) (string, error) {
	reference = strings.TrimSpace(reference)
	if reference == "" || strings.EqualFold(reference, MainWorkspaceID) {
		return MainWorkspaceID, nil
	}
	if strings.HasPrefix(strings.ToLower(reference), "ws-") {
		return reference, nil
	}
	var workspaces []Workspace
	if err := c.doRequest(ctx, http.MethodGet, "/v1/workspaces", nil, &workspaces); err != nil {
		return "", fmt.Errorf("failed to list workspaces: %w", err)
	}
	names := make([]string, 0, len(workspaces))
	for _, workspace := range workspaces {
		if strings.EqualFold(workspace.Name, reference) || strings.EqualFold(workspace.ID, reference) {
			return workspace.ID, nil
		}
		names = append(names, workspace.Name)
	}
	available := strings.Join(names, ", ")
	if available == "" {
		available = "none"
	}
	return "", clierr.Mark(fmt.Errorf("no workspace named %q is available to this credential; available workspaces: %s", reference, available))
}
