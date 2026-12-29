package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectProjectProfileGo(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	profile := DetectProjectProfile(root)
	if profile.Kind != "go" || len(profile.Test) == 0 || profile.Test[0] != "go test ./..." {
		t.Fatalf("unexpected go profile: %#v", profile)
	}
}

func TestDetectProjectProfileNodeScripts(t *testing.T) {
	root := t.TempDir()
	manifest := `{"scripts":{"dev":"vite","build":"vite build","test":"vitest run","lint":"eslint ."}}`
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	profile := DetectProjectProfile(root)
	if profile.Kind != "node" || len(profile.Dev) != 1 || profile.Dev[0] != "npm run dev" || profile.Test[0] != "npm run test" {
		t.Fatalf("unexpected node profile: %#v", profile)
	}
}
