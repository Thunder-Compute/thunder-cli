package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// SandboxImage describes an image already prepared by the SDK or console.
type SandboxImage struct {
	WorkspaceID string    `json:"workspace_id,omitempty"`
	ID          string    `json:"id"`
	DisplayName string    `json:"display_name,omitempty"`
	SourceType  string    `json:"source_type"`
	State       string    `json:"state"`
	Mode        string    `json:"mode,omitempty"`
	SizeBytes   int64     `json:"size_bytes,omitempty"`
	FailureCode string    `json:"failure_code,omitempty"`
	Failure     string    `json:"failure,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (c *Client) ListSandboxImages(ctx context.Context, workspaceID string) ([]SandboxImage, error) {
	images := []SandboxImage{}
	query := url.Values{"workspace_id": {workspaceID}}
	if err := c.doRequest(ctx, http.MethodGet, "/v1/sandbox-images?"+query.Encode(), nil, &images); err != nil {
		return nil, err
	}
	if images == nil {
		images = []SandboxImage{}
	}
	return images, nil
}

// ListSandboxLogs returns lifecycle events, not command stdout/stderr. The
// sandbox ID determines the workspace, just as it does for GetSandbox.
func (c *Client) ListSandboxLogs(ctx context.Context, id string) ([]SandboxLog, error) {
	logs := []SandboxLog{}
	query := url.Values{"limit": {fmt.Sprint(sandboxListPageSize)}}
	for {
		var page struct {
			Logs          []SandboxLog `json:"logs"`
			NextPageToken string       `json:"next_page_token"`
		}
		if err := c.doRequest(ctx, http.MethodGet, "/v1/sandboxes/"+url.PathEscape(id)+"/logs?"+query.Encode(), nil, &page); err != nil {
			return nil, err
		}
		logs = append(logs, page.Logs...)
		if page.NextPageToken == "" {
			return logs, nil
		}
		query.Set("page_token", page.NextPageToken)
	}
}
