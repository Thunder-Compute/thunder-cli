// Package types provides API request/response types for the Thunder Compute CLI.
// These types are copied from the monorepo to allow the CLI to be built standalone.
package types

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// InstanceStatus represents the status of a compute instance.
type InstanceStatus string

const (
	InstanceStatus_Provisioning InstanceStatus = "PROVISIONING"
	InstanceStatus_Queued       InstanceStatus = "QUEUED"
	InstanceStatus_Starting     InstanceStatus = "STARTING"
	InstanceStatus_Running      InstanceStatus = "RUNNING"
	InstanceStatus_Stopping     InstanceStatus = "STOPPING"
	InstanceStatus_Stopped      InstanceStatus = "STOPPED"
	InstanceStatus_Pending      InstanceStatus = "PENDING"
	InstanceStatus_Unknown      InstanceStatus = "UNKNOWN"
	InstanceStatus_Failed       InstanceStatus = "FAILED"
	InstanceStatus_Modifying    InstanceStatus = "MODIFYING"
	InstanceStatus_Snapshotting InstanceStatus = "SNAPPING"
	InstanceStatus_Building     InstanceStatus = "BUILDING"
	InstanceStatus_Restoring    InstanceStatus = "RESTORING"
	InstanceStatus_Migrating    InstanceStatus = "MIGRATING"
	InstanceStatus_Unreachable  InstanceStatus = "UNREACHABLE"
)

// InstanceListResponse is the API response for listing instances.
type InstanceListResponse map[string]InstanceListItem

// InstanceListItem represents a single instance in the list response.
type InstanceListItem struct {
	ID                string           `json:"id,omitempty"`
	IP                *string          `json:"ip,omitempty"`
	Name              string           `json:"name"`
	Status            string           `json:"status"`
	CreatedAt         string           `json:"createdAt"`
	UUID              string           `json:"uuid"`
	Storage           int              `json:"storage"`
	CPUCores          string           `json:"cpuCores"`
	Template          string           `json:"template"`
	GPUType           string           `json:"gpuType"`
	NumGPUs           string           `json:"numGpus"`
	Memory            string           `json:"memory"`
	Promoted          bool             `json:"promoted"`
	Port              int              `json:"port"`
	HTTPPorts         []int            `json:"httpPorts,omitempty"`
	K8s               bool             `json:"k8s"`
	ProvisioningTime  time.Time        `json:"provisioningTime,omitempty"`
	ProgressStartedAt time.Time        `json:"progressStartedAt,omitempty"`
	SnapshotSizeGB    int              `json:"snapshotSizeGB,omitempty"`
	SSHPublicKeys     []string         `json:"sshPublicKeys,omitempty"`
	LastRestart       *InstanceRestart `json:"lastRestart,omitempty"`
}

// InstanceRestart represents the most recent container restart event.
type InstanceRestart struct {
	Reason    string    `json:"reason"`
	Timestamp time.Time `json:"timestamp"`
	Message   string    `json:"message"`
	ExitCode  int32     `json:"exitCode"`
}

// GetIP returns the IP address or empty string if nil.
func (i InstanceListItem) GetIP() string {
	if i.IP == nil {
		return ""
	}
	return *i.IP
}

// UnmarshalJSON implements custom JSON unmarshaling for InstanceListItem
// to handle CPUCores field that can be either int or string.
func (i *InstanceListItem) UnmarshalJSON(data []byte) error {
	// Define a temporary struct with CPUCores as interface{} to handle both types
	type Alias InstanceListItem
	temp := struct {
		*Alias
		CPUCores interface{} `json:"cpuCores"`
	}{
		Alias: (*Alias)(i),
	}

	if err := json.Unmarshal(data, &temp); err != nil {
		return err
	}

	// Handle CPUCores field conversion
	switch v := temp.CPUCores.(type) {
	case string:
		i.CPUCores = v
	case int:
		i.CPUCores = fmt.Sprintf("%d", v)
	case float64:
		i.CPUCores = fmt.Sprintf("%.0f", v)
	case nil:
		i.CPUCores = ""
	default:
		return fmt.Errorf("unexpected type for cpuCores field: %T", v)
	}

	return nil
}

// InstanceCreateRequest represents the request body for creating an instance.
type InstanceCreateRequest struct {
	CPUCores   int    `json:"cpu_cores"`
	Template   string `json:"template"`
	GPUType    string `json:"gpu_type"`
	NumGPUs    int    `json:"num_gpus"`
	DiskSizeGB int    `json:"disk_size_gb"`
}

// InstanceCreateResponse represents the response from creating an instance.
type InstanceCreateResponse struct {
	UUID       string `json:"uuid"`
	Key        string `json:"key"`
	Identifier int    `json:"identifier"`
}

// InstanceAddKeyResponse represents the response from adding an SSH key.
type InstanceAddKeyResponse struct {
	UUID    string  `json:"uuid"`
	Key     *string `json:"key,omitempty"`
	Success bool    `json:"success"`
	Message string  `json:"message,omitempty"`
}

// InstanceModifyRequest represents the request body for modifying an instance.
type InstanceModifyRequest struct {
	CPUCores   *int    `json:"cpu_cores,omitempty"`
	GPUType    *string `json:"gpu_type,omitempty"`
	NumGPUs    *int    `json:"num_gpus,omitempty"`
	DiskSizeGB *int    `json:"disk_size_gb,omitempty"`
}

// InstanceModifyResponse represents the response from modifying an instance.
type InstanceModifyResponse struct {
	Identifier   string  `json:"identifier"`
	InstanceName string  `json:"instance_name"`
	GPUType      *string `json:"gpu_type,omitempty"`
	NumGPUs      *int    `json:"num_gpus,omitempty"`
}

// PortUpdateRequest represents an atomic batch update for forwarded HTTP ports.
type PortUpdateRequest struct {
	AddPorts    []int `json:"add_ports,omitempty"`
	RemovePorts []int `json:"remove_ports,omitempty"`
}

// PortAddResponse represents the response from forwarding a port.
type PortAddResponse struct {
	Identifier   string `json:"identifier"`
	InstanceName string `json:"instance_name"`
	HTTPPorts    []int  `json:"http_ports"`
}

// CreateSnapshotRequest represents the request to create a snapshot.
type CreateSnapshotRequest struct {
	InstanceID string `json:"instanceId"`
	Name       string `json:"name"`
}

// CreateSnapshotResponse represents the response from creating a snapshot.
type CreateSnapshotResponse struct {
	Message string `json:"message"`
}

// Snapshot represents a user snapshot.
type Snapshot struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	MinimumDiskSizeGB int    `json:"minimumDiskSizeGb"`
	Status            string `json:"status"`
	CreatedAt         int64  `json:"createdAt"`
}

// NormalizedStatus returns the API snapshot status in its canonical form.
func (s Snapshot) NormalizedStatus() string {
	status := strings.ToUpper(strings.TrimSpace(s.Status))
	if status == "" {
		return "UNKNOWN"
	}
	return status
}

// IsReady reports whether the snapshot can be used to create an instance.
func (s Snapshot) IsReady() bool {
	return s.NormalizedStatus() == "READY"
}

// ListSnapshotsResponse is the list of user snapshots.
type ListSnapshotsResponse []Snapshot

// TemplateDefaultSpecs represents the default specs for a thunder template.
type TemplateDefaultSpecs struct {
	Cores    *int    `json:"cores,omitempty"`
	GPUType  *string `json:"gpu_type,omitempty"`
	NumGPUs  *int    `json:"num_gpus,omitempty"`
	Storage  *int    `json:"storage,omitempty"`
	Template *string `json:"template,omitempty"`
}

// EnvironmentTemplate represents a thunder template for instance creation.
type EnvironmentTemplate struct {
	DisplayName         string                `json:"displayName"`
	ExtendedDescription string                `json:"extendedDescription,omitempty"`
	AutomountFolders    []string              `json:"automountFolders"`
	CleanupCommands     []string              `json:"cleanupCommands"`
	OpenPorts           []int                 `json:"openPorts"`
	StartupCommands     []string              `json:"startupCommands"`
	StartupMinutes      *int                  `json:"startupMinutes,omitempty"`
	Version             *int                  `json:"version,omitempty"`
	DefaultSpecs        *TemplateDefaultSpecs `json:"defaultSpecs,omitempty"`
	Default             *bool                 `json:"default,omitempty"`
}

// ThunderTemplatesResponse is the response from the /thunder-templates endpoint.
type ThunderTemplatesResponse map[string]EnvironmentTemplate

// CredentialType identifies the server-validated kind of bearer credential.
type CredentialType string

const (
	CredentialTypeStytchSession CredentialType = "stytch_session"
	CredentialTypeAPIToken      CredentialType = "api_token"
	CredentialTypeCLIOAuth      CredentialType = "cli_oauth"
)

// ValidateTokenResponse represents the response from token validation.
type ValidateTokenResponse struct {
	Valid          bool           `json:"valid"`
	Email          string         `json:"email,omitempty"`
	OrgName        string         `json:"org_name,omitempty"`
	CredentialType CredentialType `json:"credential_type,omitempty"`
	ExpiresAt      *time.Time     `json:"expires_at,omitempty"`
}
