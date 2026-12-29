package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUnrestrictedModeAllowsAbsolutePathsOutsideWorkspace(t *testing.T) {
	previous := unrestrictedMode
	unrestrictedMode = true
	t.Cleanup(func() { unrestrictedMode = previous })
	workspace := t.TempDir()
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "outside.txt")
	if err := os.WriteFile(outsideFile, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := resolveWorkspacePath(outsideFile, workspace)
	if err != nil {
		t.Fatalf("absolute outside path rejected: %v", err)
	}
	if filepath.Clean(got) != filepath.Clean(outsideFile) {
		t.Fatalf("resolved path = %q, want %q", got, outsideFile)
	}
	relativeTarget, err := resolveWorkspacePath("inside.txt", workspace)
	if err != nil || filepath.Dir(relativeTarget) != filepath.Clean(workspace) {
		t.Fatalf("relative path should still resolve from workspace: %q %v", relativeTarget, err)
	}
}
