package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/FyMatt/GoFlow-Agent/internal/session"
)

type runScreenshot struct {
	RunID      string `json:"run_id"`
	RunType    string `json:"run_type"`
	Stage      string `json:"stage,omitempty"`
	ToolName   string `json:"tool_name,omitempty"`
	URL        string `json:"url,omitempty"`
	Path       string `json:"path"`
	PreviewURL string `json:"preview_url"`
	Bytes      int64  `json:"bytes,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	CapturedAt string `json:"captured_at,omitempty"`
}

// handleRunScreenshots lists browser screenshots captured by a run so the Web
// Studio can show visual evidence inline instead of burying it in tool output.
func (s *Server) handleRunScreenshots(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONStatus(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	runID := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/run-screenshots/"))
	if runID == "" || s == nil || s.runtime == nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "run id is required"})
		return
	}
	if s.workspace == nil || strings.TrimSpace(s.workspace.Root()) == "" {
		writeJSONStatus(w, http.StatusConflict, map[string]any{"error": "workspace_required"})
		return
	}
	snapshot := s.runtime.DurableSessionSnapshot()
	screenshots := collectRunScreenshots(snapshot, runID, s.workspace.Root())
	writeJSON(w, map[string]any{"run_id": runID, "screenshots": screenshots})
}

func collectRunScreenshots(snapshot session.Snapshot, runID, workspaceRoot string) []runScreenshot {
	root, err := canonicalWorkspaceReferenceRoot(workspaceRoot)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	items := make([]runScreenshot, 0)
	addContent := func(runType, stage, toolName, capturedAt, content string) {
		for _, shot := range screenshotsFromToolContent(content) {
			absolute := strings.TrimSpace(shot.Path)
			if absolute == "" {
				continue
			}
			if !filepath.IsAbs(absolute) {
				absolute = filepath.Join(root, filepath.FromSlash(absolute))
			}
			// Resolve Windows 8.3 short names and symlinks on the screenshot
			// path too. Temp directories on hosted CI runners often use short
			// names, while the workspace root is already canonical.
			if canonical, canonicalErr := canonicalWorkspaceReferenceRoot(absolute); canonicalErr == nil {
				absolute = canonical
			}
			relative, relErr := filepath.Rel(root, absolute)
			if relErr != nil || strings.HasPrefix(relative, "..") || filepath.IsAbs(relative) {
				continue
			}
			relative = filepath.ToSlash(relative)
			if seen[relative] {
				continue
			}
			info, statErr := os.Stat(absolute)
			if statErr != nil || info.IsDir() {
				continue
			}
			seen[relative] = true
			items = append(items, runScreenshot{
				RunID:      runID,
				RunType:    runType,
				Stage:      strings.TrimSpace(firstNonEmpty(stage, shot.Stage)),
				ToolName:   strings.TrimSpace(toolName),
				URL:        shot.URL,
				Path:       relative,
				PreviewURL: "/api/workspace-file?path=" + url.QueryEscape(relative),
				Bytes:      info.Size(),
				SHA256:     shot.SHA256,
				Width:      shot.Width,
				Height:     shot.Height,
				CapturedAt: capturedAt,
			})
		}
	}
	for _, run := range snapshot.AgentRuns {
		if run.ID != runID {
			continue
		}
		if run.Result != nil {
			for _, result := range run.Result.ToolResults {
				addContent("agent", "", result.ToolName, "", result.Content)
			}
		}
		for _, event := range run.Events {
			if strings.EqualFold(event.Type, "tool_result") || strings.EqualFold(event.Type, "tool_call") {
				addContent("agent", event.TaskStage, event.ToolName, event.At, event.Content)
			}
		}
	}
	for _, run := range snapshot.WorkflowRuns {
		if run.ID != runID {
			continue
		}
		for _, stage := range run.CompletedStages {
			for _, result := range stage.Result.ToolResults {
				addContent("workflow", stage.Stage, result.ToolName, stage.CompletedAt, result.Content)
			}
		}
		for _, event := range run.Events {
			if strings.EqualFold(event.Type, "tool_result") || strings.EqualFold(event.Type, "tool_call") {
				addContent("workflow", event.Stage, event.ToolName, event.At, event.Content)
			}
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].CapturedAt != items[j].CapturedAt {
			return items[i].CapturedAt < items[j].CapturedAt
		}
		return items[i].Path < items[j].Path
	})
	return items
}

type screenshotPayload struct {
	Path   string
	URL    string
	Stage  string
	SHA256 string
	Width  int
	Height int
}

func screenshotsFromToolContent(content string) []screenshotPayload {
	content = strings.TrimSpace(content)
	if content == "" || !strings.Contains(content, "screenshot") {
		return nil
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(content), &payload); err != nil {
		return nil
	}
	raw, ok := payload["screenshot"].(map[string]any)
	if !ok {
		return nil
	}
	path, _ := raw["path"].(string)
	if strings.TrimSpace(path) == "" {
		return nil
	}
	shot := screenshotPayload{
		Path:   path,
		URL:    firstNonEmpty(stringValue(payload["final_url"]), stringValue(payload["url"])),
		Stage:  stringValue(raw["stage"]),
		SHA256: stringValue(raw["sha256"]),
	}
	if viewport, ok := payload["viewport"].(map[string]any); ok {
		shot.Width = intValue(viewport["width"])
		shot.Height = intValue(viewport["height"])
	}
	return []screenshotPayload{shot}
}

func stringValue(value any) string {
	if text, ok := value.(string); ok {
		return strings.TrimSpace(text)
	}
	return ""
}

func intValue(value any) int {
	switch typed := value.(type) {
	case int:
		return typed
	case float64:
		return int(typed)
	}
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
