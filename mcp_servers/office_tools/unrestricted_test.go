package main

import (
	"path/filepath"
	"testing"
)

func TestUnrestrictedModeAllowsOfficePathsOutsideWorkspace(t *testing.T) {
	previous := workspaceRoot
	workspaceRoot = t.TempDir()
	t.Cleanup(func() { workspaceRoot = previous })
	t.Setenv("GOFLOW_UNRESTRICTED", "1")
	outside := filepath.Join(t.TempDir(), "report.docx")
	got, err := resolveWorkspacePath(outside)
	if err != nil {
		t.Fatalf("outside office path rejected: %v", err)
	}
	if filepath.Clean(got) != filepath.Clean(outside) {
		t.Fatalf("resolved path = %q, want %q", got, outside)
	}
}
