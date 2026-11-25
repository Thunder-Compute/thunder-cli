package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Thunder-Compute/thunder-cli/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSandboxWorkspaceAndDefaults(t *testing.T) {
	for _, tc := range []struct {
		name, env, workspace string
		args                 []string
		lookups              int32
	}{
		{"SDK defaults", "", "main", []string{"create"}, 0},
		{"environment name", "Research", "ws-research", []string{"create"}, 1},
		{"flag overrides environment", "other", "ws-research", []string{"create", "--workspace", "research"}, 1},
		{"explicit main overrides environment", "research", "main", []string{"create", "--workspace", "main"}, 0},
		{"list by ID", "", "ws-research", []string{"list", "--workspace", "ws-research"}, 0},
		{"list environment", "research", "ws-research", []string{"list"}, 1},
		{"terminate ID ignores environment", "missing", "", []string{"terminate", "sbx-qa", "--yes"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var lookups, operations atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/v1/workspaces":
					lookups.Add(1)
					_, _ = io.WriteString(w, `[{"id":"main","name":"main"},{"id":"ws-research","name":"Research"}]`)
				case "/v1/sandboxes/start":
					operations.Add(1)
					var request api.SandboxStartRequest
					require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
					assert.Equal(t, tc.workspace, request.WorkspaceID)
					assert.Equal(t, api.SandboxResourceSpec{CPUCount: 4, MemoryGiB: 32, StorageGiB: 50}, request.Spec)
					assert.Equal(t, api.SandboxLifetime{EnforceTTL: true, MaxTTLSeconds: 300}, request.Lifetime)
					_, _ = io.WriteString(w, `{"id":"sbx-qa","name":"qa"}`)
				case "/v1/sandboxes":
					operations.Add(1)
					assert.Equal(t, tc.workspace, r.URL.Query().Get("workspace_id"))
					_, _ = io.WriteString(w, `{"sandboxes":[]}`)
				case "/v1/sandboxes/sbx-qa/stop":
					operations.Add(1)
					assert.Equal(t, http.MethodPost, r.Method)
					_, _ = io.WriteString(w, `{"name":"qa"}`)
				default:
					t.Errorf("unexpected request: %s", r.URL)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			args := append([]string{"sandbox"}, tc.args...)
			result := runCLI(t, map[string]string{"TNR_API_TOKEN": "test-token", "TNR_API_URL": server.URL, "TNR_WORKSPACE": tc.env}, append(args, "--json")...)
			require.Equal(t, 0, result.exitCode, "%s\n%s", result.stdout, result.stderr)
			assert.Equal(t, tc.lookups, lookups.Load())
			assert.Equal(t, int32(1), operations.Load())
		})
	}
}

func TestSandboxInspectionScopeAndPagination(t *testing.T) {
	imageID := strings.Repeat("a", 64)
	var imageRequests, logRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		switch r.URL.Path {
		case "/v1/workspaces":
			_, _ = io.WriteString(w, `[{"id":"ws-research","name":"Research"}]`)
		case "/v1/sandbox-images":
			imageRequests.Add(1)
			assert.Equal(t, "ws-research", r.URL.Query().Get("workspace_id"))
			_ = json.NewEncoder(w).Encode([]api.SandboxImage{{ID: imageID, State: "READY", WorkspaceID: "ws-research"}})
		case "/v1/sandboxes/sbx-qa/logs":
			logRequests.Add(1)
			assert.Empty(t, r.URL.Query().Get("workspace_id"))
			assert.Equal(t, "100", r.URL.Query().Get("limit"))
			if r.URL.Query().Get("page_token") == "" {
				_, _ = io.WriteString(w, `{"logs":[{"id":"one","event":"created"}],"next_page_token":"next"}`)
			} else {
				assert.Equal(t, "next", r.URL.Query().Get("page_token"))
				_, _ = io.WriteString(w, `{"logs":[{"id":"two","event":"ready"}]}`)
			}
		default:
			t.Errorf("unexpected request: %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	env := map[string]string{"TNR_API_TOKEN": "test-token", "TNR_API_URL": server.URL, "TNR_WORKSPACE": "Research"}
	result := runCLI(t, env, "sandbox", "images", "--json")
	require.Equal(t, 0, result.exitCode, result.stderr)
	var images []api.SandboxImage
	decodeSingleJSONDocument(t, result.stdout, &images)
	require.Len(t, images, 1)
	assert.Equal(t, imageID, images[0].ID)
	env["TNR_WORKSPACE"] = "does-not-exist"
	result = runCLI(t, env, "sandbox", "logs", "sbx-qa", "--json")
	require.Equal(t, 0, result.exitCode, result.stderr)
	var logs []api.SandboxLog
	decodeSingleJSONDocument(t, result.stdout, &logs)
	require.Len(t, logs, 2)
	assert.Equal(t, "one", logs[0].ID)
	assert.Equal(t, "two", logs[1].ID)
	assert.Equal(t, int32(1), imageRequests.Load())
	assert.Equal(t, int32(2), logRequests.Load())
}

func TestSandboxPTYRejectsJSONBeforeAuthentication(t *testing.T) {
	result := runCLI(t, nil, "sandbox", "exec", "--pty", "--json", "sbx-qa", "--", "sh")
	require.Equal(t, 1, result.exitCode)
	var response map[string]any
	decodeSingleJSONDocument(t, result.stdout, &response)
	assert.Contains(t, response["error"], "--pty requires a terminal")
}

func TestSandboxRejectsInvalidResourceAndTimeoutBounds(t *testing.T) {
	if strconv.IntSize < 64 {
		t.Skip("flag parser already rejects these values on 32-bit platforms")
	}
	for _, args := range [][]string{
		{"create", "--cpu", "4294967300"},
		{"create", "--memory", "4294967328"},
		{"create", "--storage", "4294967346"},
		{"create", "--gpu-count", "4294967297", "--gpu-type", "A6000"},
		{"exec", "--timeout", "9223372037", "sbx-qa", "--", "true"},
		{"wait-until-ready", "--timeout", "9223372037", "sbx-qa"},
	} {
		t.Run(args[0]+args[1], func(t *testing.T) {
			result := runCLI(t, nil, append([]string{"--json", "sandbox"}, args...)...)
			require.Equal(t, 1, result.exitCode)
			var response map[string]any
			decodeSingleJSONDocument(t, result.stdout, &response)
			assert.Contains(t, response["error"], args[1])
			assert.NotContains(t, response["error"], "login")
		})
	}
}

func TestSandboxWaitOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   string
		fallback bool
		timeout  bool
		wantExit int
	}{
		{name: "ready after wait window", status: "ready"},
		{name: "poll older API", status: "ready", fallback: true},
		{name: "startup failed", status: "failed", wantExit: 1},
		{name: "terminated before ready", status: "finished", wantExit: 1},
		{name: "timeout leaves sandbox alone", timeout: true, wantExit: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				count := requests.Add(1)
				if tc.timeout {
					<-r.Context().Done()
					return
				}
				if count == 1 {
					assert.Equal(t, "/v1/sandboxes/sbx-qa/wait", r.URL.Path)
					assert.Equal(t, "10", r.URL.Query().Get("timeout_seconds"))
					if tc.fallback {
						http.NotFound(w, r)
					} else {
						w.WriteHeader(http.StatusRequestTimeout)
						_, _ = io.WriteString(w, `{"error":"sandbox_wait_timeout","message":"still starting"}`)
					}
					return
				}
				if tc.fallback {
					assert.Equal(t, "/v1/sandboxes/sbx-qa", r.URL.Path)
				}
				_ = json.NewEncoder(w).Encode(api.Sandbox{ID: "sbx-qa", Status: tc.status, Failure: "startup detail"})
			}))
			defer server.Close()
			result := runCLI(t, map[string]string{"TNR_API_TOKEN": "test-token", "TNR_API_URL": server.URL}, "sandbox", "wait-until-ready", "sbx-qa", "--timeout", "1", "--json")
			require.Equal(t, tc.wantExit, result.exitCode, "%s\n%s", result.stdout, result.stderr)
			var response map[string]any
			decodeSingleJSONDocument(t, result.stdout, &response)
			switch {
			case tc.timeout:
				assert.Contains(t, response["error"], "waiting does not terminate the sandbox")
			case tc.wantExit != 0:
				assert.Contains(t, response["error"], tc.status)
				assert.Contains(t, response["error"], "startup detail")
			default:
				assert.Equal(t, "ready", response["status"])
				assert.Equal(t, "sbx-qa", response["id"])
			}
		})
	}
}
