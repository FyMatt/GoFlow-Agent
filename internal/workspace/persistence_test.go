package workspace

import (
	"path/filepath"
	"testing"
)

func TestConfirmationPersistsPerWorkspaceRoot(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(t.TempDir(), "project-a")
	other := filepath.Join(t.TempDir(), "project-b")
	if IsConfirmed(home, root) {
		t.Fatal("new workspace must start unconfirmed")
	}
	if err := SetConfirmed(home, root, true); err != nil {
		t.Fatalf("SetConfirmed true: %v", err)
	}
	if !IsConfirmed(home, root) {
		t.Fatal("confirmed root must survive reload")
	}
	if IsConfirmed(home, other) {
		t.Fatal("confirmation must not leak to a different workspace root")
	}
	if err := SetConfirmed(home, root, false); err != nil {
		t.Fatalf("SetConfirmed false: %v", err)
	}
	if IsConfirmed(home, root) {
		t.Fatal("cleared confirmation must not survive reload")
	}
}
