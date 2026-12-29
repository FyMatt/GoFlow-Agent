package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectPreviewPlanStatic(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("<html></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan, ok := DetectPreviewPlan(root)
	if !ok || plan.Port != 5173 || plan.URL != "http://127.0.0.1:5173" {
		t.Fatalf("unexpected preview plan: %#v ok=%v", plan, ok)
	}
}
