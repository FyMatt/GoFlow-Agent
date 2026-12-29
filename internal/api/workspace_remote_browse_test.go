package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/FyMatt/GoFlow-Agent/internal/workspace"
)

func TestWorkspaceBrowseAllowsRemoteBrowserFallback(t *testing.T) {
	runtimeRef := newAPITestRuntime(t)
	root := filepath.Join(t.TempDir(), "ubuntu-root")
	if err := os.MkdirAll(filepath.Join(root, "project-a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "project-b"), 0o755); err != nil {
		t.Fatal(err)
	}
	workspaceState := workspace.New(root, true)
	server := NewServerWithWorkspace(runtimeRef, workspaceState)

	request := httptest.NewRequest(http.MethodGet, "/api/workspace/browse?path="+url.QueryEscape(root), nil)
	request.RemoteAddr = "192.168.253.10:54321"
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("remote directory browse must be available for workspace switching, got %d body=%s", response.Code, response.Body.String())
	}
	var body struct {
		Path    string              `json:"path"`
		Entries []map[string]string `json:"entries"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Path != root || len(body.Entries) != 2 {
		t.Fatalf("unexpected remote browse response: %#v", body)
	}
}
