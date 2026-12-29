package agent

import (
	"github.com/FyMatt/GoFlow-Agent/pkg/schema"
	"testing"
)

func TestBrowserMissingIsInfrastructureFailure(t *testing.T) {
	result := schema.ToolResult{ToolName: "web_tools/browser_snapshot", Content: `{"error":"no Chrome, Edge, or Chromium browser found; set GOFLOW_BROWSER_PATH"}`, IsError: true}
	if !workflowGraphQualityBrowserUnavailable(result) {
		t.Fatal("missing browser must be classified as an environment capability failure")
	}
	if workflowGraphQualityBrowserUnavailable(schema.ToolResult{ToolName: "file_tools/read_file", Content: "not found"}) {
		t.Fatal("ordinary missing file must not be treated as browser infrastructure")
	}
}
