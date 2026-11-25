package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// The sandbox types below are copied from services/pkg/thundertypes/sandboxes.go.

const (
	SandboxStatusCreated  = "created"
	SandboxStatusReady    = "ready"
	SandboxStatusFinished = "finished"
	SandboxStatusFailed   = "failed"
)

type SandboxResourceSpec struct {
	CPUCount   uint32 `json:"cpu_count"`
	MemoryGiB  uint32 `json:"memory_gib"`
	StorageGiB uint32 `json:"storage_gib"`
	GPUType    string `json:"gpu_type,omitempty"`
	GPUCount   uint32 `json:"gpu_count,omitempty"`
}

// Summary describes the resources in one short line, such as
// "1x A6000, 4 CPU, 32 GiB RAM, 50 GiB disk".
func (s SandboxResourceSpec) Summary() string {
	summary := fmt.Sprintf("%d CPU, %d GiB RAM, %d GiB disk", s.CPUCount, s.MemoryGiB, s.StorageGiB)
	if s.GPUType != "" {
		summary = fmt.Sprintf("%dx %s, %s", s.GPUCount, s.GPUType, summary)
	}
	return summary
}

type SandboxNetworkPolicy struct {
	InternetAccess  string   `json:"internet_access"`
	CIDRAllowlist   []string `json:"cidr_allowlist,omitempty"`
	DomainAllowlist []string `json:"domain_allowlist,omitempty"`
}

type SandboxLifetime struct {
	EnforceTTL      bool   `json:"enforce_ttl"`
	MaxTTLSeconds   uint32 `json:"max_ttl_seconds,omitempty"`
	MaxGraceSeconds uint32 `json:"max_grace_seconds,omitempty"`
}

// MainWorkspaceID is the workspace the API uses when a request names none.
const MainWorkspaceID = "main"

// IsMainWorkspace reports whether workspaceID, empty meaning unset, is the
// main workspace.
func IsMainWorkspace(workspaceID string) bool {
	return workspaceID == "" || workspaceID == MainWorkspaceID
}

// SandboxStartRequest creates a sandbox in WorkspaceID, or in the main
// workspace when it is empty. An empty ImageID starts a plain VM without a
// container. TimingSensitive passes the GPUs through whole instead of
// virtualizing them, and needs an ImageID. The CLI never sends client
// capabilities, so the API never routes its sandboxes through a jump host.
type SandboxStartRequest struct {
	WorkspaceID     string               `json:"workspace_id,omitempty"`
	ImageID         string               `json:"image_id,omitempty"`
	Name            string               `json:"name,omitempty"`
	Spec            SandboxResourceSpec  `json:"spec"`
	Env             map[string]string    `json:"env,omitempty"`
	Lifetime        SandboxLifetime      `json:"lifetime"`
	NetworkPolicy   SandboxNetworkPolicy `json:"network_policy"`
	TimingSensitive bool                 `json:"timing_sensitive,omitempty"`
}

type SandboxStartResponse struct {
	WorkspaceID string `json:"workspace_id"`
	ID          string `json:"id"`
	Name        string `json:"name"`
}

type SandboxSSHJump struct {
	Host    string `json:"host"`
	Port    uint32 `json:"port"`
	User    string `json:"user"`
	HostKey string `json:"host_key"`
}

type SandboxSSHConnection struct {
	ProxyJump *SandboxSSHJump `json:"proxy_jump,omitempty"`
	Host      string          `json:"host"`
	Port      uint32          `json:"port"`
	User      string          `json:"user"`
}

type SandboxLogData struct {
	Phase    string `json:"phase,omitempty"`
	NodeName string `json:"node_name,omitempty"`
	Message  string `json:"message,omitempty"`
}

type SandboxLog struct {
	WorkspaceID string         `json:"workspace_id"`
	ID          string         `json:"id"`
	SandboxID   string         `json:"sandbox_id"`
	Event       string         `json:"event"`
	Timestamp   time.Time      `json:"timestamp"`
	Data        SandboxLogData `json:"data"`
}

// Sandbox is the API's representation of one sandbox.
type Sandbox struct {
	WorkspaceID                    string                `json:"workspace_id"`
	Queued                         bool                  `json:"queued"`
	TimingSensitive                bool                  `json:"timing_sensitive,omitempty"`
	NetworkPolicyGeneration        *uint32               `json:"network_policy_generation,omitempty"`
	DesiredNetworkPolicyGeneration *uint32               `json:"desired_network_policy_generation,omitempty"`
	ID                             string                `json:"id"`
	Name                           string                `json:"name"`
	ImageID                        string                `json:"image_id,omitempty"`
	VM                             bool                  `json:"vm"`
	GatedFeatures                  map[string]any        `json:"gatedFeatures,omitempty"`
	Status                         string                `json:"status"`
	Spec                           SandboxResourceSpec   `json:"spec"`
	NetworkPolicy                  SandboxNetworkPolicy  `json:"network_policy"`
	Lifetime                       SandboxLifetime       `json:"lifetime"`
	CreatedAt                      time.Time             `json:"created_at"`
	ReadyAt                        *time.Time            `json:"ready_at,omitempty"`
	StoppedAt                      *time.Time            `json:"stopped_at,omitempty"`
	ExpiresAt                      *time.Time            `json:"expires_at,omitempty"`
	SSH                            *SandboxSSHConnection `json:"ssh,omitempty"`
	FailureCode                    string                `json:"failure_code,omitempty"`
	Failure                        string                `json:"failure,omitempty"`
	Logs                           []SandboxLog          `json:"logs"`
}

// RunsInContainer reports whether commands must be run through docker exec:
// a sandbox started from a container image reaches SSH in a guest beside its
// container, unless it boots its image as the whole VM.
func (s Sandbox) RunsInContainer() bool {
	return s.ImageID != "" && !s.VM
}

type sandboxListResponse struct {
	Sandboxes     []Sandbox `json:"sandboxes"`
	NextPageToken string    `json:"next_page_token,omitempty"`
}

// SandboxStopResponse reports a stopped sandbox. ID is filled in by the client
// because the API answers with the name only.
type SandboxStopResponse struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	StoppedAt *time.Time `json:"stopped_at,omitempty"`
}

type SandboxSSHCertificateResponse struct {
	SSHCertificate string    `json:"ssh_certificate"`
	SSHCAPublicKey string    `json:"ssh_ca_public_key"`
	Principal      string    `json:"principal"`
	ExpiresAt      time.Time `json:"expires_at"`
}

const sandboxListPageSize = 100

func (c *Client) StartSandbox(ctx context.Context, req SandboxStartRequest) (*SandboxStartResponse, error) {
	var resp SandboxStartResponse
	if err := c.doRequest(ctx, http.MethodPost, "/v1/sandboxes/start", req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// ListSandboxes returns every sandbox in workspaceID (the main workspace when
// empty) with the given status filter ("active", "all" or a single status),
// following the API's pages to the end.
func (c *Client) ListSandboxes(ctx context.Context, workspaceID, status string) ([]Sandbox, error) {
	sandboxes := []Sandbox{}
	pageToken := ""
	for {
		query := url.Values{"limit": {fmt.Sprint(sandboxListPageSize)}}
		if workspaceID != "" {
			query.Set("workspace_id", workspaceID)
		}
		if status != "" {
			query.Set("status", status)
		}
		if pageToken != "" {
			query.Set("page_token", pageToken)
		}
		var page sandboxListResponse
		if err := c.doRequest(ctx, http.MethodGet, "/v1/sandboxes?"+query.Encode(), nil, &page); err != nil {
			return nil, err
		}
		sandboxes = append(sandboxes, page.Sandboxes...)
		if page.NextPageToken == "" {
			return sandboxes, nil
		}
		pageToken = page.NextPageToken
	}
}

func (c *Client) GetSandbox(ctx context.Context, id string) (*Sandbox, error) {
	var sandbox Sandbox
	if err := c.doRequest(ctx, http.MethodGet, "/v1/sandboxes/"+url.PathEscape(id), nil, &sandbox); err != nil {
		return nil, err
	}
	return &sandbox, nil
}

// WaitSandboxReady uses bounded server-side waits, falling back to polling
// when the API predates the wait endpoint. ctx bounds the entire operation.
// A terminal sandbox is returned so the caller can report its failure reason.
func (c *Client) WaitSandboxReady(ctx context.Context, id string) (*Sandbox, error) {
	poll := false
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var sandbox *Sandbox
		var err error
		if !poll {
			sandbox = new(Sandbox)
			err = c.doRequest(ctx, http.MethodGet, "/v1/sandboxes/"+url.PathEscape(id)+"/wait?timeout_seconds=10", nil, sandbox)
			var apiErr *APIError
			if errors.As(err, &apiErr) {
				if apiErr.StatusCode == http.StatusRequestTimeout && apiErr.Code == "sandbox_wait_timeout" {
					continue
				}
				poll = apiErr.StatusCode == http.StatusNotFound
			}
		}
		if poll {
			sandbox, err = c.GetSandbox(ctx, id)
		}
		if err != nil {
			return nil, err
		}
		if sandbox.Status != SandboxStatusCreated {
			return sandbox, nil
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func (c *Client) StopSandbox(ctx context.Context, id string) (*SandboxStopResponse, error) {
	var resp SandboxStopResponse
	if err := c.doRequest(ctx, http.MethodPost, "/v1/sandboxes/"+url.PathEscape(id)+"/stop", nil, &resp); err != nil {
		return nil, err
	}
	resp.ID = id
	return &resp, nil
}

// CreateSandboxSSHCertificate signs publicKey into a certificate that every
// sandbox in workspaceID accepts. The workspace is only named for a workspace
// other than main, as the Python SDK does.
func (c *Client) CreateSandboxSSHCertificate(ctx context.Context, workspaceID, publicKey string) (*SandboxSSHCertificateResponse, error) {
	var resp SandboxSSHCertificateResponse
	body := map[string]string{"ssh_public_key": strings.TrimSpace(publicKey)}
	if !IsMainWorkspace(workspaceID) {
		body["workspace_id"] = workspaceID
	}
	if err := c.doRequest(ctx, http.MethodPost, "/v1/sandboxes/ssh-certificate", body, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}
