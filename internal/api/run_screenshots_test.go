package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FyMatt/GoFlow-Agent/internal/session"
	"github.com/FyMatt/GoFlow-Agent/pkg/schema"
)

func TestCollectRunScreenshotsFromWorkflowStage(t *testing.T) {
	root := t.TempDir()
	shotPath := filepath.Join(root, ".goflow", "browser-evidence", "browser-1.png")
	if err := os.MkdirAll(filepath.Dir(shotPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shotPath, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	content, _ := json.Marshal(map[string]any{
		"url":       "http://127.0.0.1:5000/archive",
		"final_url": "http://127.0.0.1:5000/archive",
		"viewport":  map[string]any{"width": 1365, "height": 900},
		"screenshot": map[string]any{
			"path":   shotPath,
			"sha256": "abc",
			"bytes":  3,
		},
	})
	snapshot := session.Snapshot{WorkflowRuns: []session.WorkflowRunSnapshot{{
		ID: "run-1",
		CompletedStages: []session.WorkflowRunStageSnapshot{{
			Stage: "verify",
			Result: schema.AgentResult{ToolResults: []schema.ToolResult{{
				ToolName: "web_tools/browser_snapshot",
				Content:  string(content),
			}}},
		}},
	}}}
	shots := collectRunScreenshots(snapshot, "run-1", root)
	if len(shots) != 1 {
		t.Fatalf("expected one screenshot, got %#v", shots)
	}
	if shots[0].Path != ".goflow/browser-evidence/browser-1.png" {
		t.Fatalf("unexpected relative screenshot path: %#v", shots[0])
	}
	if !strings.Contains(shots[0].PreviewURL, "/api/workspace-file?path=") {
		t.Fatalf("unexpected preview URL: %#v", shots[0])
	}
	if shots[0].Width != 1365 || shots[0].Stage != "verify" {
		t.Fatalf("unexpected screenshot metadata: %#v", shots[0])
	}
}

func TestCollectRunScreenshotsIgnoresPathsOutsideWorkspace(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.png")
	if err := os.WriteFile(outside, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	content := `{"screenshot":{"path":` + strconvQuote(outside) + `}}`
	snapshot := session.Snapshot{WorkflowRuns: []session.WorkflowRunSnapshot{{
		ID: "run-1",
		CompletedStages: []session.WorkflowRunStageSnapshot{{
			Stage:  "verify",
			Result: schema.AgentResult{ToolResults: []schema.ToolResult{{ToolName: "web_tools/browser_snapshot", Content: content}}},
		}},
	}}}
	if shots := collectRunScreenshots(snapshot, "run-1", root); len(shots) != 0 {
		t.Fatalf("expected outside screenshot to be ignored, got %#v", shots)
	}
}

func strconvQuote(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}
