package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/FyMatt/GoFlow-Agent/internal/agent"
	"github.com/FyMatt/GoFlow-Agent/internal/session"
	"github.com/FyMatt/GoFlow-Agent/pkg/schema"
)

func (s *Server) handleAgentRunCollection(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	runs := s.sessionSnapshotWithApprovalRisk().AgentRuns
	query := agentRunCollectionQueryFromRequest(r)
	if !agentRunCollectionWantsEnvelope(r, query) {
		writeJSON(w, runs)
		return
	}
	writeJSON(w, agentRunCollectionResponseFor(runs, query))
}

func (s *Server) handleAgentRunItem(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/agent-runs/"), "/"), "/")
	if len(parts) == 0 || strings.TrimSpace(parts[0]) == "" {
		http.NotFound(w, r)
		return
	}
	run, ok := agentRunByID(s.sessionSnapshotWithApprovalRisk().AgentRuns, parts[0])
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodPost {
		s.handleAgentRunAction(w, r, run, parts)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	switch {
	case len(parts) == 1:
		if workflowRunQueryBool(firstWorkflowRunQueryValue(r.URL.Query().Get("summary"), r.URL.Query().Get("compact"))) {
			writeJSON(w, summarizeAgentRunForAPI(run))
			return
		}
		writeJSON(w, s.runtime.HydrateAgentRun(run))
	case len(parts) == 2 && parts[1] == "events":
		writeJSON(w, s.agentRunEventsForQuery(run.Events, agentRunQueryWithDefaultWindow(r, run.Events, 100)))
	case len(parts) == 2 && parts[1] == "timeline":
		writeJSON(w, s.agentRunTimeline(run, agentRunQueryWithDefaultWindow(r, run.Events, 100)))
	case len(parts) == 2 && parts[1] == "context":
		writeJSON(w, agentRunContext(run))
	case len(parts) == 2 && parts[1] == "artifacts":
		writeJSON(w, s.agentRunArtifactsResponse(run, workflowRunArtifactQueryFromRequest(r)))
	case len(parts) == 3 && parts[1] == "events" && parts[2] == "stream":
		s.handleAgentRunEventsStream(w, r, run.ID)
	case len(parts) == 2 && parts[1] == "replay":
		writeJSON(w, s.agentRunReplay(run, agentRunQueryWithDefaultWindow(r, run.Events, 100)))
	case len(parts) == 2 && parts[1] == "diffs":
		writeJSON(w, s.agentRunDiffResponse(run, agentRunQueryFromRequest(r)))
	case len(parts) == 2 && parts[1] == "export":
		s.handleAgentRunExport(w, r, run)
	case len(parts) == 2 && parts[1] == "actions":
		actions := s.agentRunActions(run)
		if runActionsWantsEnvelope(r) {
			writeJSON(w, agentRunActionDiscoveryFor(run, actions))
			return
		}
		writeJSON(w, actions)
	default:
		http.NotFound(w, r)
	}
}

type agentRunBackgroundResponse struct {
	RunID       string                    `json:"run_id"`
	Status      string                    `json:"status,omitempty"`
	Action      string                    `json:"action,omitempty"`
	RetryOf     string                    `json:"retry_of,omitempty"`
	EventsURL   string                    `json:"events_url,omitempty"`
	TimelineURL string                    `json:"timeline_url,omitempty"`
	ReplayURL   string                    `json:"replay_url,omitempty"`
	ActionsURL  string                    `json:"actions_url,omitempty"`
	DiffsURL    string                    `json:"diffs_url,omitempty"`
	CancelURL   string                    `json:"cancel_url,omitempty"`
	Run         *session.AgentRunSnapshot `json:"run,omitempty"`
}

type agentRunReplay struct {
	Run      session.AgentRunSnapshot        `json:"run"`
	Events   []session.AgentRunEventSnapshot `json:"events,omitempty"`
	Timeline []agentRunTimelineItem          `json:"timeline,omitempty"`
	Diffs    []runDiffItem                   `json:"diffs,omitempty"`
	Actions  []agentRunAction                `json:"actions,omitempty"`
	Filters  agentRunQuery                   `json:"filters,omitempty"`
}

type agentRunTimelineItem struct {
	At          string `json:"at,omitempty"`
	Kind        string `json:"kind"`
	Type        string `json:"type,omitempty"`
	Status      string `json:"status,omitempty"`
	AgentID     string `json:"agent_id,omitempty"`
	Mode        string `json:"mode,omitempty"`
	ToolName    string `json:"tool_name,omitempty"`
	ToolCallID  string `json:"tool_call_id,omitempty"`
	Title       string `json:"title,omitempty"`
	Summary     string `json:"summary,omitempty"`
	Content     string `json:"content,omitempty"`
	IsError     bool   `json:"is_error,omitempty"`
	NeedsAction bool   `json:"needs_action,omitempty"`
	Suspended   bool   `json:"suspended,omitempty"`
}

type agentRunAction struct {
	Name               string                  `json:"name"`
	Kind               string                  `json:"kind,omitempty"`
	Label              string                  `json:"label,omitempty"`
	Method             string                  `json:"method,omitempty"`
	Path               string                  `json:"path,omitempty"`
	StreamPath         string                  `json:"stream_path,omitempty"`
	EventsPath         string                  `json:"events_path,omitempty"`
	Available          bool                    `json:"available"`
	Durable            bool                    `json:"durable,omitempty"`
	Background         bool                    `json:"background,omitempty"`
	SupportsBackground bool                    `json:"supports_background,omitempty"`
	SupportsStream     bool                    `json:"supports_stream,omitempty"`
	AcceptsBody        bool                    `json:"accepts_body,omitempty"`
	RequiresBody       bool                    `json:"requires_body,omitempty"`
	BodySchema         map[string]any          `json:"body_schema,omitempty"`
	Choices            []agentRunReplyChoice   `json:"choices,omitempty"`
	Destructive        bool                    `json:"destructive,omitempty"`
	Reason             string                  `json:"reason,omitempty"`
	ChangeCount        int                     `json:"change_count,omitempty"`
	RecoveryID         string                  `json:"recovery_id,omitempty"`
	WorkspaceMode      string                  `json:"workspace_mode,omitempty"`
	Risk               *schema.ToolRiskProfile `json:"risk,omitempty"`
}

type agentRunReplyChoice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type runActionDiscoveryMeta struct {
	Schema                    string `json:"schema"`
	SchemaVersion             int    `json:"schema_version"`
	MinSupportedSchemaVersion int    `json:"min_supported_schema_version"`
}

type runActionCounts struct {
	Total       int `json:"total"`
	Available   int `json:"available"`
	Unavailable int `json:"unavailable"`
	Destructive int `json:"destructive"`
	NeedsBody   int `json:"needs_body"`
	WithRisk    int `json:"with_risk"`
}

type agentRunActionDiscovery struct {
	Meta          runActionDiscoveryMeta `json:"meta"`
	RunID         string                 `json:"run_id"`
	Status        string                 `json:"status,omitempty"`
	NeedsAction   bool                   `json:"needs_action"`
	EventsPath    string                 `json:"events_path,omitempty"`
	TimelinePath  string                 `json:"timeline_path,omitempty"`
	ReplayPath    string                 `json:"replay_path,omitempty"`
	ActionsPath   string                 `json:"actions_path,omitempty"`
	Recommended   string                 `json:"recommended_action,omitempty"`
	Counts        runActionCounts        `json:"counts"`
	Actions       []agentRunAction       `json:"actions"`
	SupportsRetry bool                   `json:"supports_retry"`
}

type agentRunActionRequest struct {
	Background bool `json:"background,omitempty"`
}

type agentRunQuery struct {
	EventType       string `json:"event_type,omitempty"`
	AgentID         string `json:"agent_id,omitempty"`
	ToolName        string `json:"tool_name,omitempty"`
	Query           string `json:"query,omitempty"`
	Limit           int    `json:"limit,omitempty"`
	Since           int    `json:"since,omitempty"`
	ErrorsOnly      bool   `json:"errors_only,omitempty"`
	NeedsActionOnly bool   `json:"needs_action_only,omitempty"`
	SuspendedOnly   bool   `json:"suspended_only,omitempty"`
	IncludeContent  bool   `json:"include_content,omitempty"`
}

type agentRunCollectionResponse struct {
	Runs    []session.AgentRunSnapshot  `json:"runs"`
	Filters agentRunCollectionQuery     `json:"filters,omitempty"`
	Counts  agentRunCollectionRunCounts `json:"counts"`
}

type agentRunCollectionQuery struct {
	AgentID         string `json:"agent_id,omitempty"`
	Mode            string `json:"mode,omitempty"`
	Status          string `json:"status,omitempty"`
	ToolName        string `json:"tool_name,omitempty"`
	Query           string `json:"query,omitempty"`
	RetryOf         string `json:"retry_of,omitempty"`
	Limit           int    `json:"limit,omitempty"`
	ActiveOnly      bool   `json:"active_only,omitempty"`
	TerminalOnly    bool   `json:"terminal_only,omitempty"`
	NeedsActionOnly bool   `json:"needs_action_only,omitempty"`
	ErrorsOnly      bool   `json:"errors_only,omitempty"`
	Summary         bool   `json:"summary,omitempty"`
}

type agentRunCollectionRunCounts struct {
	Total       int `json:"total"`
	Matched     int `json:"matched"`
	Returned    int `json:"returned"`
	Active      int `json:"active"`
	Terminal    int `json:"terminal"`
	NeedsAction int `json:"needs_action"`
	Errors      int `json:"errors"`
}

func (s *Server) agentRunReplay(run session.AgentRunSnapshot, query agentRunQuery) agentRunReplay {
	if query.IncludeContent {
		run = s.runtime.HydrateAgentRun(run)
	}
	return agentRunReplay{
		Run:      run,
		Events:   s.agentRunEventsForQuery(run.Events, query),
		Timeline: s.agentRunTimeline(run, query),
		Diffs:    s.agentRunDiffs(run, query),
		Actions:  s.agentRunActions(run),
		Filters:  query,
	}
}

func agentRunCollectionResponseFor(runs []session.AgentRunSnapshot, query agentRunCollectionQuery) agentRunCollectionResponse {
	counts := agentRunCollectionRunCounts{Total: len(runs)}
	matched := make([]session.AgentRunSnapshot, 0, len(runs))
	for _, run := range runs {
		if agentRunCollectionRunActive(run) {
			counts.Active++
		}
		if agentRunCollectionRunTerminal(run) {
			counts.Terminal++
		}
		if agentRunCollectionRunNeedsAction(run) {
			counts.NeedsAction++
		}
		if agentRunCollectionRunHasError(run) {
			counts.Errors++
		}
		if !agentRunCollectionRunMatches(run, query) {
			continue
		}
		counts.Matched++
		if query.Limit > 0 && len(matched) >= query.Limit {
			continue
		}
		matched = append(matched, run)
	}
	counts.Returned = len(matched)
	if query.Summary {
		matched = summarizeAgentRunsForAPI(matched)
	}
	return agentRunCollectionResponse{Runs: matched, Filters: query, Counts: counts}
}

func agentRunCollectionQueryFromRequest(r *http.Request) agentRunCollectionQuery {
	if r == nil || r.URL == nil {
		return agentRunCollectionQuery{}
	}
	values := r.URL.Query()
	limit, _ := strconv.Atoi(strings.TrimSpace(values.Get("limit")))
	if limit < 0 {
		limit = 0
	}
	if limit > 500 {
		limit = 500
	}
	return agentRunCollectionQuery{
		AgentID:         strings.TrimSpace(firstWorkflowRunQueryValue(values.Get("agent_id"), values.Get("agent"))),
		Mode:            strings.TrimSpace(values.Get("mode")),
		Status:          normalizeWorkflowRunQueryToken(values.Get("status")),
		ToolName:        strings.TrimSpace(firstWorkflowRunQueryValue(values.Get("tool_name"), values.Get("tool"))),
		Query:           strings.TrimSpace(firstWorkflowRunQueryValue(values.Get("q"), values.Get("query"), values.Get("search"))),
		RetryOf:         strings.TrimSpace(firstWorkflowRunQueryValue(values.Get("retry_of"), values.Get("retryOf"))),
		Limit:           limit,
		ActiveOnly:      workflowRunQueryBool(firstWorkflowRunQueryValue(values.Get("active"), values.Get("running"))),
		TerminalOnly:    workflowRunQueryBool(firstWorkflowRunQueryValue(values.Get("terminal"), values.Get("done"))),
		NeedsActionOnly: workflowRunQueryBool(values.Get("needs_action")) || workflowRunQueryBool(values.Get("pending")),
		ErrorsOnly:      workflowRunQueryBool(values.Get("errors_only")) || workflowRunQueryBool(values.Get("error")),
		Summary:         workflowRunQueryBool(values.Get("summary")),
	}
}

func agentRunCollectionWantsEnvelope(r *http.Request, query agentRunCollectionQuery) bool {
	if r == nil || r.URL == nil {
		return false
	}
	values := r.URL.Query()
	if workflowRunQueryBool(firstWorkflowRunQueryValue(values.Get("envelope"), values.Get("summary"), values.Get("counts"))) {
		return true
	}
	query.Summary = false
	return query != (agentRunCollectionQuery{})
}

func agentRunCollectionRunMatches(run session.AgentRunSnapshot, query agentRunCollectionQuery) bool {
	if query.AgentID != "" && !strings.EqualFold(strings.TrimSpace(run.AgentID), query.AgentID) {
		return false
	}
	if query.Mode != "" && !strings.EqualFold(strings.TrimSpace(run.Mode), query.Mode) {
		return false
	}
	if query.Status != "" && normalizeWorkflowRunQueryToken(run.Status) != query.Status {
		return false
	}
	if query.ToolName != "" && !agentRunCollectionRunHasTool(run, query.ToolName) {
		return false
	}
	if query.RetryOf != "" && !strings.EqualFold(strings.TrimSpace(run.RetryOf), query.RetryOf) {
		return false
	}
	if query.ActiveOnly && !agentRunCollectionRunActive(run) {
		return false
	}
	if query.TerminalOnly && !agentRunCollectionRunTerminal(run) {
		return false
	}
	if query.NeedsActionOnly && !agentRunCollectionRunNeedsAction(run) {
		return false
	}
	if query.ErrorsOnly && !agentRunCollectionRunHasError(run) {
		return false
	}
	if query.Query != "" && !agentRunCollectionRunSearchMatch(run, query.Query) {
		return false
	}
	return true
}

func agentRunCollectionRunActive(run session.AgentRunSnapshot) bool {
	switch normalizeWorkflowRunQueryToken(run.Status) {
	case "running", "cancelling", "awaiting_tool_approval", "paused_need_more_budget":
		return true
	default:
		return false
	}
}

func agentRunCollectionRunTerminal(run session.AgentRunSnapshot) bool {
	switch normalizeWorkflowRunQueryToken(run.Status) {
	case "completed", "failed", "cancelled", "canceled", "denied":
		return true
	default:
		return false
	}
}

func agentRunCollectionRunNeedsAction(run session.AgentRunSnapshot) bool {
	switch normalizeWorkflowRunQueryToken(run.Status) {
	case "completed", "failed", "cancelled", "canceled", "denied":
		return false
	}
	if strings.EqualFold(strings.TrimSpace(run.Status), "awaiting_tool_approval") {
		return true
	}
	if strings.TrimSpace(run.PendingCallID) != "" || len(run.PendingApprovals) > 0 {
		return true
	}
	for _, event := range run.Events {
		if event.NeedsAction || event.Suspended || event.Incomplete {
			return true
		}
	}
	if run.Result != nil && run.Result.Incomplete {
		return true
	}
	return false
}

func agentRunCollectionRunHasError(run session.AgentRunSnapshot) bool {
	switch normalizeWorkflowRunQueryToken(run.Status) {
	case "failed", "denied":
		return true
	}
	if strings.TrimSpace(run.Error) != "" {
		return true
	}
	for _, event := range run.Events {
		if agentRunEventIsBlockingError(event) {
			return true
		}
	}
	if run.Result != nil {
		for _, result := range run.Result.ToolResults {
			if agentRunToolResultIsBlockingError(result) {
				return true
			}
		}
	}
	return false
}

// Approval suspension is a durable control-flow state, not a failed tool call.
// A suspended result may be replayed after approval, so it must not make a
// completed run look failed. Explicit denial remains a blocking error.
func agentRunEventIsBlockingError(event session.AgentRunEventSnapshot) bool {
	return event.IsError && !event.Suspended && !event.NeedsAction &&
		!agentRunEventIsRecoverableApprovalContextError(event.Content)
}

func agentRunToolResultIsBlockingError(result schema.ToolResult) bool {
	if runDeliveryPolicyInterventionText(result.Content) {
		return false
	}
	if !result.Denied && runDeliveryExploratoryReadMiss(result.ToolName, result.Content) {
		return false
	}
	return (result.IsError || result.Denied) && !(result.Suspended && !result.Denied)
}

func agentRunCollectionRunHasTool(run session.AgentRunSnapshot, toolName string) bool {
	toolName = strings.TrimSpace(toolName)
	if toolName == "" {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(run.PendingTool), toolName) {
		return true
	}
	for _, event := range run.Events {
		if strings.EqualFold(strings.TrimSpace(event.ToolName), toolName) {
			return true
		}
	}
	if run.Result != nil {
		for _, result := range run.Result.ToolResults {
			if strings.EqualFold(strings.TrimSpace(result.ToolName), toolName) {
				return true
			}
		}
	}
	return false
}

func agentRunCollectionRunSearchMatch(run session.AgentRunSnapshot, query string) bool {
	if workflowRunSearchMatch(query, run.ID, run.Status, run.Request, run.Output, run.Error, run.AgentID, run.Mode, run.PendingTool, run.PendingCallID) {
		return true
	}
	for _, event := range run.Events {
		if agentRunEventContains(event, query) {
			return true
		}
	}
	if run.Result != nil {
		if workflowRunSearchMatch(query, run.Result.Output, run.Result.AgentID, run.Result.Mode) {
			return true
		}
		for _, result := range run.Result.ToolResults {
			if workflowRunSearchMatch(query, result.ToolName, result.CallID, result.Content) {
				return true
			}
		}
		if run.Result.MatchedSkill != nil && workflowRunSearchMatch(query, run.Result.MatchedSkill.Name, run.Result.MatchedSkill.Description) {
			return true
		}
	}
	return false
}

func (s *Server) handleAgentRunExport(w http.ResponseWriter, r *http.Request, run session.AgentRunSnapshot) {
	query := agentRunQueryFromRequest(r)
	replay := s.agentRunReplay(run, query)
	format := strings.ToLower(strings.TrimSpace(firstWorkflowRunQueryValue(r.URL.Query().Get("format"), r.URL.Query().Get("type"))))
	if format == "" {
		format = "json"
	}
	switch format {
	case "json":
		data, err := json.MarshalIndent(replay, "", "  ")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", agentRunExportDisposition(run, "json"))
		_, _ = w.Write(append(data, '\n'))
	case "md", "markdown":
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", agentRunExportDisposition(run, "md"))
		_, _ = w.Write([]byte(renderAgentRunMarkdownExport(replay, query)))
	default:
		http.Error(w, "unsupported agent run export format: "+format, http.StatusBadRequest)
	}
}

func agentRunExportDisposition(run session.AgentRunSnapshot, ext string) string {
	name := normalizeWorkflowRunExportName(firstWorkflowRunQueryValue(run.AgentID, "agent-run"))
	if name == "" {
		name = "agent-run"
	}
	id := normalizeWorkflowRunExportName(run.ID)
	if id != "" {
		name += "-" + id
	}
	return fmt.Sprintf(`attachment; filename="%s.%s"`, name, ext)
}

func renderAgentRunMarkdownExport(replay agentRunReplay, query agentRunQuery) string {
	run := replay.Run
	var builder strings.Builder
	builder.WriteString("# Agent Run Report\n\n")
	workflowRunMarkdownKV(&builder, "Run ID", run.ID)
	workflowRunMarkdownKV(&builder, "Status", run.Status)
	workflowRunMarkdownKV(&builder, "Agent", run.AgentID)
	workflowRunMarkdownKV(&builder, "Mode", run.Mode)
	workflowRunMarkdownKV(&builder, "Attempt", strconv.Itoa(run.Attempt))
	workflowRunMarkdownKV(&builder, "Started", run.StartedAt)
	workflowRunMarkdownKV(&builder, "Updated", run.UpdatedAt)
	workflowRunMarkdownKV(&builder, "Completed", run.CompletedAt)
	if strings.TrimSpace(run.RetryOf) != "" {
		workflowRunMarkdownKV(&builder, "Retry Of", run.RetryOf)
	}
	writeResourcePinsMarkdown(&builder, run.ResourcePins)
	if strings.TrimSpace(run.Request) != "" {
		builder.WriteString("\n## Request\n\n")
		builder.WriteString(workflowRunMarkdownCode(run.Request, "text"))
	}
	if strings.TrimSpace(run.Output) != "" {
		builder.WriteString("\n## Output\n\n")
		builder.WriteString(workflowRunMarkdownCode(run.Output, "text"))
	}
	if strings.TrimSpace(run.Error) != "" {
		builder.WriteString("\n## Error\n\n")
		builder.WriteString(workflowRunMarkdownCode(run.Error, "text"))
	}
	if prompt, output, cached := agentRunTokenTotals(run); prompt > 0 || output > 0 || cached > 0 {
		builder.WriteString("\n## Token Usage\n\n")
		workflowRunMarkdownKV(&builder, "Prompt Tokens", strconv.Itoa(prompt))
		workflowRunMarkdownKV(&builder, "Output Tokens", strconv.Itoa(output))
		workflowRunMarkdownKV(&builder, "Cached Tokens", strconv.Itoa(cached))
		workflowRunMarkdownKV(&builder, "Total Tokens", strconv.Itoa(prompt+output))
	}
	if run.Result != nil {
		if run.Result.MatchedSkill != nil && strings.TrimSpace(run.Result.MatchedSkill.Name) != "" {
			builder.WriteString("\n## Matched Skill\n\n")
			workflowRunMarkdownKV(&builder, "Name", run.Result.MatchedSkill.Name)
			workflowRunMarkdownKV(&builder, "Description", run.Result.MatchedSkill.Description)
		}
		if len(run.Result.ToolResults) > 0 {
			builder.WriteString("\n## Tool Results\n\n")
			for _, result := range run.Result.ToolResults {
				builder.WriteString("### ")
				builder.WriteString(workflowRunMarkdownInline(firstWorkflowRunQueryValue(result.ToolName, "tool")))
				builder.WriteString("\n\n")
				workflowRunMarkdownKV(&builder, "Call ID", result.CallID)
				workflowRunMarkdownKV(&builder, "Error", strconv.FormatBool(result.IsError))
				if result.Denied {
					workflowRunMarkdownKV(&builder, "Denied", "true")
				}
				if result.Suspended {
					workflowRunMarkdownKV(&builder, "Suspended", "true")
				}
				if query.IncludeContent && strings.TrimSpace(result.Content) != "" {
					builder.WriteString("\n")
					builder.WriteString(workflowRunMarkdownCode(result.Content, "text"))
				}
				builder.WriteString("\n")
			}
		}
		agentRunMarkdownJSONSection(&builder, "Structured Sections", run.Result.Structured)
		agentRunMarkdownJSONSection(&builder, "Findings", run.Result.Findings)
		agentRunMarkdownJSONSection(&builder, "Changes", run.Result.Changes)
		agentRunMarkdownJSONSection(&builder, "Verification", run.Result.Verification)
		agentRunMarkdownJSONSection(&builder, "Audit Trail", run.Result.AuditTrail)
	}
	if len(replay.Events) > 0 {
		builder.WriteString("\n## Events\n\n")
		for _, event := range replay.Events {
			title := firstWorkflowRunQueryValue(event.Type, "event")
			builder.WriteString("### ")
			builder.WriteString(workflowRunMarkdownInline(title))
			if event.Seq > 0 {
				builder.WriteString(" #")
				builder.WriteString(strconv.Itoa(event.Seq))
			}
			builder.WriteString("\n\n")
			workflowRunMarkdownKV(&builder, "At", event.At)
			workflowRunMarkdownKV(&builder, "Agent", event.AgentID)
			workflowRunMarkdownKV(&builder, "Mode", event.Mode)
			workflowRunMarkdownKV(&builder, "Tool", event.ToolName)
			workflowRunMarkdownKV(&builder, "Tool Call", event.ToolCallID)
			if event.IsError {
				workflowRunMarkdownKV(&builder, "Error", "true")
			}
			if event.NeedsAction || event.Suspended {
				workflowRunMarkdownKV(&builder, "Needs Action", "true")
			}
			content := strings.TrimSpace(firstWorkflowRunQueryValue(event.Content, event.ArgumentsSummary, event.TaskStage))
			if content != "" && query.IncludeContent {
				builder.WriteString("\n")
				builder.WriteString(workflowRunMarkdownCode(content, "text"))
			}
			builder.WriteString("\n")
		}
	}
	if len(replay.Timeline) > 0 {
		builder.WriteString("\n## Timeline\n\n")
		for _, item := range replay.Timeline {
			builder.WriteString("- ")
			builder.WriteString(workflowRunMarkdownInline(firstWorkflowRunQueryValue(item.At, "unknown time")))
			builder.WriteString(" ")
			builder.WriteString(workflowRunMarkdownInline(firstWorkflowRunQueryValue(item.Kind, "item")))
			if strings.TrimSpace(item.Type) != "" {
				builder.WriteString("/")
				builder.WriteString(workflowRunMarkdownInline(item.Type))
			}
			if strings.TrimSpace(item.Summary) != "" {
				builder.WriteString(": ")
				builder.WriteString(workflowRunMarkdownInline(item.Summary))
			}
			builder.WriteString("\n")
		}
	}
	if query != (agentRunQuery{}) {
		builder.WriteString("\n## Filters\n\n")
		if data, err := json.MarshalIndent(query, "", "  "); err == nil {
			builder.WriteString(workflowRunMarkdownCode(string(data), "json"))
		}
	}
	return builder.String()
}

func agentRunTokenTotals(run session.AgentRunSnapshot) (int, int, int) {
	var prompt, output, cached int
	for _, event := range run.Events {
		prompt += event.PromptTokens
		output += event.OutputTokens
		cached += event.CachedTokens
	}
	if prompt == 0 && output == 0 && cached == 0 && run.Result != nil {
		for _, audit := range run.Result.AuditTrail {
			prompt += audit.PromptTokens
			output += audit.OutputTokens
			cached += audit.CachedTokens
		}
	}
	return prompt, output, cached
}

func agentRunMarkdownJSONSection(builder *strings.Builder, title string, value any) {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil || string(data) == "null" || string(data) == "[]" || string(data) == "{}" {
		return
	}
	builder.WriteString("\n## ")
	builder.WriteString(workflowRunMarkdownInline(title))
	builder.WriteString("\n\n")
	builder.WriteString(workflowRunMarkdownCode(string(data), "json"))
}

func (s *Server) agentRunActions(run session.AgentRunSnapshot) []agentRunAction {
	id := strings.TrimSpace(run.ID)
	if id == "" {
		return nil
	}
	eventsPath := agentRunEventsStreamPath(id)
	pendingRisk := s.agentRunPendingApprovalRisk(run)
	actions := make([]agentRunAction, 0, 6)
	status := strings.ToLower(strings.TrimSpace(run.Status))
	approvalResumable := false
	if agentRunStatusCancellable(status) {
		actions = append(actions, agentRunAction{
			Name:        "cancel",
			Label:       "取消任务",
			Method:      http.MethodPost,
			Path:        "/api/agent-runs/" + id + "/cancel",
			EventsPath:  eventsPath,
			Available:   true,
			Durable:     true,
			Background:  true,
			Destructive: true,
		})
	}
	if strings.EqualFold(status, "awaiting_tool_approval") {
		// Rehydrate persisted approval context before deciding whether the
		// action is available. This covers worker restarts and short races
		// between the run snapshot and the in-memory approval store.
		s.runtime.RestoreAgentRunApproval(id)
		// RestoreAgentRunApproval can normalize a stale snapshot by deriving
		// PendingApprovals from ResumeContext.SuspendedCalls. Re-read the run
		// before calculating action availability so callers do not get a
		// misleading retry action during that short persistence race.
		if restored, ok := s.runtime.AgentRun(id); ok {
			run = restored
			pendingRisk = s.agentRunPendingApprovalRisk(run)
		}
		callID := s.agentRunPendingApprovalCallID(run)
		resumable := agentRunHasPersistedPendingApproval(run, callID) && s.agentRunToolApprovalResumable(callID)
		approvalResumable = resumable
		resumeReason := agentRunToolApprovalActionReason(resumable)
		approveAvailable := resumable
		approveReason := resumeReason
		if approveAvailable {
			approveAvailable, approveReason = s.agentRunToolApprovalAllowed(callID, approveReason)
		}
		if taskScopeAvailable, taskScopeReason := s.agentRunTaskScopeApprovalAvailable(run); approveAvailable && taskScopeAvailable {
			actions = append(actions, agentRunAction{
				Name:       "approve_task_scope",
				Label:      "批准本任务的工作区操作",
				Method:     http.MethodPost,
				Path:       agentRunActionPath(id, "approve_task_scope"),
				StreamPath: agentRunActionStreamPath(id, "approve_task_scope"),
				EventsPath: eventsPath,
				Available:  true,
				Durable:    true,
				Background: true,
				Reason:     taskScopeReason,
				Risk:       pendingRisk,
			})
		}
		rememberAvailable, rememberReason := s.agentRunRememberToolApprovalAvailable(callID, approveAvailable, approveReason)
		if len(run.PendingApprovals) > 1 {
			allResumable := s.agentRunToolApprovalsResumable(run)
			allResumeReason := agentRunToolApprovalActionReason(allResumable)
			approveAllAvailable := allResumable
			approveAllReason := allResumeReason
			if approveAllAvailable {
				approveAllAvailable, approveAllReason = s.agentRunToolApprovalsAllowed(run, approveAllReason)
			}
			rememberAllAvailable, rememberAllReason := s.agentRunRememberToolApprovalsAvailable(run, approveAllAvailable, approveAllReason)
			for _, item := range []struct {
				name      string
				label     string
				available bool
				reason    string
			}{
				{name: "approve_all_tools", label: "批准全部工具", available: approveAllAvailable, reason: approveAllReason},
				{name: "approve_remember_all_tools", label: "批准全部并记住", available: rememberAllAvailable, reason: rememberAllReason},
				{name: "deny_all_tools", label: "拒绝全部工具", available: allResumable, reason: allResumeReason},
			} {
				actions = append(actions, agentRunAction{
					Name:       item.name,
					Label:      item.label,
					Method:     http.MethodPost,
					Path:       agentRunActionPath(id, item.name),
					StreamPath: agentRunActionStreamPath(id, item.name),
					EventsPath: eventsPath,
					Available:  item.available,
					Durable:    item.available,
					Background: true,
					Reason:     item.reason,
					Risk:       pendingRisk,
				})
			}
		}
		for _, item := range []struct {
			name      string
			label     string
			available bool
			reason    string
		}{
			{name: "approve_tool", label: "批准工具", available: approveAvailable, reason: approveReason},
			{name: "approve_remember_tool", label: "批准并记住", available: rememberAvailable, reason: rememberReason},
			{name: "deny_tool", label: "拒绝工具", available: resumable, reason: resumeReason},
		} {
			actions = append(actions, agentRunAction{
				Name:       item.name,
				Label:      item.label,
				Method:     http.MethodPost,
				Path:       agentRunActionPath(id, item.name),
				StreamPath: agentRunActionStreamPath(id, item.name),
				EventsPath: eventsPath,
				Available:  item.available,
				Durable:    item.available,
				Background: true,
				Reason:     item.reason,
				Risk:       pendingRisk,
			})
		}
	}
	if status == "paused_need_more_budget" && !agentRunContinuationAvailable(run) {
		if rebuilt, ok := s.runtime.RebuildIncompleteAgentRunContinuation(id); ok {
			run = rebuilt
		}
	}
	_, workerActive := s.agentRunCancelFunc(id)
	if status == "paused_need_more_budget" && !workerActive {
		available := agentRunContinuationAvailable(run)
		reason := "已保存完整对话、工具结果和任务暂存区，可在同一次运行中继续完成未完成实现且不重放已完成工具"
		if !available {
			reason = "旧运行缺少可恢复对话上下文，只能取消或重新运行"
		}
		actions = append(actions, agentRunAction{
			Name:       "continue_output",
			Label:      "继续执行",
			Method:     http.MethodPost,
			Path:       agentRunActionPath(id, "continue_output"),
			EventsPath: eventsPath,
			Available:  available,
			Durable:    available,
			Background: true,
			Reason:     reason,
		})
	}
	if agentRunStatusRetryable(status) && strings.TrimSpace(run.Request) != "" && !approvalResumable && !workerActive {
		actions = append(actions, agentRunAction{
			Name:       "retry",
			Label:      "重新运行",
			Method:     http.MethodPost,
			Path:       "/api/agent-runs/" + id + "/retry",
			EventsPath: eventsPath,
			Available:  true,
			Durable:    true,
			Background: true,
			Reason:     agentRunRetryActionReason(status),
		})
	}
	if action, ok := s.agentRunStagedChangesAction(run); ok {
		actions = append(actions, action)
	}
	if action, ok := s.agentRunDiscardStagedChangesAction(run); ok {
		actions = append(actions, action)
	}
	if strings.EqualFold(status, "completed") && strings.TrimSpace(run.Output) != "" {
		actions = append(actions, agentRunAction{
			Name: "reply", Kind: "conversation", Label: "继续对话", Method: http.MethodPost,
			Path: "/api/agent-runs/" + id + "/reply", EventsPath: eventsPath,
			Available: true, Durable: true, Background: true, AcceptsBody: true, RequiresBody: true,
			BodySchema: map[string]any{"type": "object", "additionalProperties": false, "required": []string{"input"}, "properties": map[string]any{"input": map[string]any{"type": "string", "description": "继续对话的用户输入"}}},
			Choices:    runReplyChoices(run.Output),
		})
	}
	return normalizeAgentRunActions(actions)
}

func normalizeAgentRunActions(actions []agentRunAction) []agentRunAction {
	if len(actions) == 0 {
		return actions
	}
	out := make([]agentRunAction, len(actions))
	for i, action := range actions {
		out[i] = action
		out[i].Kind = agentRunActionKind(action.Name)
		out[i].SupportsBackground = action.Background || strings.TrimSpace(action.EventsPath) != ""
		out[i].SupportsStream = strings.TrimSpace(action.StreamPath) != ""
		out[i].AcceptsBody = agentRunActionAcceptsBody(action.Name)
		out[i].RequiresBody = false
		if out[i].AcceptsBody {
			out[i].BodySchema = agentRunActionBodySchema(action.Name)
		}
		if out[i].Risk != nil {
			risk := copySchemaToolRiskProfile(*out[i].Risk)
			out[i].Risk = &risk
		}
	}
	return out
}

func agentRunActionKind(name string) string {
	switch strings.TrimSpace(name) {
	case "cancel":
		return "lifecycle"
	case "retry":
		return "retry"
	case "continue_output":
		return "continuation"
	case "apply_staged_changes", "discard_staged_changes":
		return "delivery"
	case "restore_staged_changes":
		return "recovery"
	case "approve_task_scope", "approve_tool", "approve_remember_tool", "approve_all_tools", "approve_remember_all_tools", "deny_tool", "deny_all_tools":
		return "tool_approval"
	default:
		return "action"
	}
}

func agentRunActionAcceptsBody(name string) bool {
	switch strings.TrimSpace(name) {
	case "retry", "continue_output", "approve_task_scope", "approve_tool", "approve_remember_tool", "approve_all_tools", "approve_remember_all_tools", "deny_tool", "deny_all_tools":
		return true
	default:
		return false
	}
}

func agentRunActionBodySchema(name string) map[string]any {
	schema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"background": map[string]any{
				"type":        "boolean",
				"description": "Run the action in the background and reconnect through events_path.",
				"default":     true,
			},
		},
	}
	return schema
}

func runActionsWantsEnvelope(r *http.Request) bool {
	if r == nil || r.URL == nil {
		return false
	}
	values := r.URL.Query()
	return workflowRunQueryBool(values.Get("envelope")) ||
		workflowRunQueryBool(values.Get("meta")) ||
		workflowRunQueryBool(values.Get("metadata"))
}

func runActionDiscoveryMetaForActions() runActionDiscoveryMeta {
	return runActionDiscoveryMeta{
		Schema:                    "goflow.run_actions",
		SchemaVersion:             1,
		MinSupportedSchemaVersion: 1,
	}
}

func agentRunActionDiscoveryFor(run session.AgentRunSnapshot, actions []agentRunAction) agentRunActionDiscovery {
	id := strings.TrimSpace(run.ID)
	return agentRunActionDiscovery{
		Meta:          runActionDiscoveryMetaForActions(),
		RunID:         id,
		Status:        strings.TrimSpace(run.Status),
		NeedsAction:   agentRunCollectionRunNeedsAction(run) || agentRunActionIsAvailable(actions, "apply_staged_changes"),
		EventsPath:    agentRunEventsStreamPath(id),
		TimelinePath:  "/api/agent-runs/" + id + "/timeline",
		ReplayPath:    "/api/agent-runs/" + id + "/replay",
		ActionsPath:   "/api/agent-runs/" + id + "/actions",
		Recommended:   recommendedAgentRunAction(actions),
		Counts:        agentRunActionCounts(actions),
		Actions:       actions,
		SupportsRetry: agentRunActionExists(actions, "retry"),
	}
}

func agentRunActionExists(actions []agentRunAction, name string) bool {
	for _, action := range actions {
		if action.Name == name {
			return true
		}
	}
	return false
}

func agentRunActionIsAvailable(actions []agentRunAction, name string) bool {
	for _, action := range actions {
		if action.Name == name && action.Available {
			return true
		}
	}
	return false
}

func agentRunActionCounts(actions []agentRunAction) runActionCounts {
	counts := runActionCounts{Total: len(actions)}
	for _, action := range actions {
		if action.Available {
			counts.Available++
		} else {
			counts.Unavailable++
		}
		if action.Destructive {
			counts.Destructive++
		}
		if action.RequiresBody {
			counts.NeedsBody++
		}
		if action.Risk != nil {
			counts.WithRisk++
		}
	}
	return counts
}

func recommendedAgentRunAction(actions []agentRunAction) string {
	for _, name := range []string{"approve_task_scope", "approve_tool", "approve_all_tools", "apply_staged_changes", "continue_output", "deny_tool", "retry", "cancel"} {
		for _, action := range actions {
			if action.Name == name && action.Available {
				return name
			}
		}
	}
	return ""
}

func (s *Server) agentRunPendingApprovalRisk(run session.AgentRunSnapshot) *schema.ToolRiskProfile {
	for _, pending := range run.PendingApprovals {
		if pending.Risk != nil {
			risk := copySchemaToolRiskProfile(*pending.Risk)
			return &risk
		}
		if strings.TrimSpace(pending.ToolName) != "" {
			return s.toolRiskProfileForName(pending.ToolName)
		}
	}
	if strings.TrimSpace(run.PendingTool) != "" {
		return s.toolRiskProfileForName(run.PendingTool)
	}
	return nil
}

func (s *Server) handleAgentRunAction(w http.ResponseWriter, r *http.Request, run session.AgentRunSnapshot, parts []string) {
	if len(parts) < 2 {
		http.NotFound(w, r)
		return
	}
	action := normalizeAgentRunActionPath(parts[1])
	switch action {
	case "continue_output", "retry", "approve_task_scope", "approve_tool", "approve_remember_tool", "approve_all_tools", "approve_remember_all_tools":
		if !s.requireResourcePinsCurrent(w, run.ResourcePins) {
			return
		}
	}
	stream := len(parts) == 3 && parts[2] == "stream"
	switch action {
	case "cancel":
		s.handleAgentRunCancel(w, run)
	case "continue_output":
		s.handleAgentRunContinueOutput(w, r, run)
	case "retry":
		s.handleAgentRunRetry(w, r, run)
	case "reply":
		s.handleAgentRunReply(w, r, run)
	case "reply_options":
		writeJSON(w, map[string]any{"choices": runReplyChoices(run.Output)})
	case "apply_staged_changes":
		s.handleAgentRunApplyStagedChanges(w, run)
	case "restore_staged_changes":
		s.handleAgentRunRestoreStagedChanges(w, run)
	case "discard_staged_changes":
		s.handleAgentRunDiscardStagedChanges(w, run)
	case "approve_task_scope", "approve_tool", "approve_remember_tool", "deny_tool", "approve_all_tools", "approve_remember_all_tools", "deny_all_tools":
		s.handleAgentRunToolApproval(w, r, run, action, stream)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleAgentRunCancel(w http.ResponseWriter, run session.AgentRunSnapshot) {
	if !agentRunStatusCancellable(run.Status) {
		http.Error(w, "agent run is not active or paused", http.StatusConflict)
		return
	}
	if cancel, ok := s.agentRunCancelFunc(run.ID); ok {
		updated, _ := s.runtime.RequestAgentRunCancel(run.ID, "agent run cancellation requested")
		cancel()
		writeJSON(w, updated)
		return
	}
	updated, ok := s.runtime.CancelAgentRunAndApprovals(run.ID, "agent run cancelled while paused")
	if !ok {
		http.Error(w, "agent run not found", http.StatusNotFound)
		return
	}
	writeJSON(w, updated)
}

func agentRunContinuationAvailable(run session.AgentRunSnapshot) bool {
	if !strings.EqualFold(strings.TrimSpace(run.Status), "paused_need_more_budget") || run.ResumeContext == nil {
		return false
	}
	context := run.ResumeContext
	return (len(context.Messages) > 0 || context.MessagesCount > 0 || strings.TrimSpace(context.MessagesArtifactRef) != "") &&
		(len(context.CollectedResults) > 0 || context.CollectedResultCount > 0 || strings.TrimSpace(context.CollectedResultsArtifactRef) != "")
}

func runReplyChoices(output string) []agentRunReplyChoice {
	re := regexp.MustCompile(`(?m)^\s*(?:[-*]\s+)?(?:\*\*)?([A-Z])(?:\*\*)?\s*[：:.、]\s*(.+)$`)
	seen := map[string]bool{}
	var out []agentRunReplyChoice
	for _, match := range re.FindAllStringSubmatch(output, -1) {
		if len(match) < 3 || seen[match[1]] {
			continue
		}
		seen[match[1]] = true
		label := strings.TrimSpace(match[2])
		if len([]rune(label)) > 80 {
			label = string([]rune(label)[:80])
		}
		out = append(out, agentRunReplyChoice{Value: match[1], Label: match[1] + "：" + label})
		if len(out) >= 8 {
			break
		}
	}
	return out
}

func (s *Server) handleAgentRunReply(w http.ResponseWriter, r *http.Request, run session.AgentRunSnapshot) {
	if strings.EqualFold(strings.TrimSpace(run.Mode), "chat") {
		_ = s.runtime.SetMode("chat")
	}
	var body struct {
		Input string `json:"input"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "invalid reply input"})
		return
	}
	reply := strings.TrimSpace(body.Input)
	if reply == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "reply input is required"})
		return
	}
	sessionID := strings.TrimSpace(run.SessionID)
	if sessionID == "" {
		sessionID = strings.TrimSpace(run.ID)
	}
	history := ""
	for _, previous := range s.runtime.AgentRuns() {
		if !strings.EqualFold(strings.TrimSpace(previous.SessionID), sessionID) && !strings.EqualFold(previous.ID, sessionID) {
			continue
		}
		if strings.TrimSpace(previous.Request) == "" {
			continue
		}
		history += "用户：" + strings.TrimSpace(previous.Request) + "\n助手：" + strings.TrimSpace(previous.Output) + "\n\n"
		if len(history) > 24000 {
			break
		}
	}
	if history == "" {
		history = "用户：" + strings.TrimSpace(run.Request) + "\n助手：" + strings.TrimSpace(run.Output) + "\n\n"
	}
	input := "继续同一会话任务，直接执行，不要重新询问方案，也不要声称当前没有文件或命令工具。\n\n会话历史：\n" + history + "用户回复：\n" + reply + "\n\n请实际使用 file_tools/write_file、file_tools/read_file 和 command_tools/run_command 完成落地与验证；不要只输出代码片段。"
	controls := agent.RunControls{PermissionMode: run.PermissionMode}
	result, err := s.startAgentBackgroundWithSelectionAndRetryTargetAttachments(input, "chat", "", "", run.TargetID, "", nil, controls, "reply")
	if err != nil {
		writeJSONStatus(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if result.RunID != "" {
		_ = s.runtime.SetAgentRunSessionID(result.RunID, sessionID)
	}
	writeJSON(w, result)
}

func (s *Server) handleAgentRunContinueOutput(w http.ResponseWriter, r *http.Request, run session.AgentRunSnapshot) {
	if !agentRunContinuationAvailable(run) {
		http.Error(w, "agent run has no resumable continuation context", http.StatusConflict)
		return
	}
	var req agentRunActionRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	accepted, err := s.startAgentRunBackgroundAction(run.ID, "continue_output", func(ctx context.Context) error {
		ctx = agent.WithAgentRunID(ctx, run.ID)
		ctx = agent.WithAgentTarget(ctx, run.AgentID)
		ctx = agent.WithExecutionTarget(ctx, run.TargetID)
		ctx = agent.WithTaskAttachments(ctx, run.Attachments)
		ctx = agent.WithRunControls(ctx, agent.RunControls{ReasoningEffort: run.ReasoningEffort, PermissionMode: run.PermissionMode})
		if _, ok := s.runtime.BeginAgentRunContinuation(run.ID); !ok {
			return fmt.Errorf("agent run could not enter continuation state")
		}
		record := s.recordAgentRunEvents(run.ID, nil)
		result, resumeErr := s.runtime.ResumeInterruptedAgentRun(ctx, run.ID, record)
		if resumeErr != nil {
			if errors.Is(resumeErr, context.Canceled) {
				s.runtime.CancelAgentRun(run.ID, "agent run cancelled")
				return resumeErr
			}
			s.runtime.FailAgentRun(run.ID, resumeErr.Error())
			return resumeErr
		}
		_ = record(schema.StreamEvent{Type: schema.StreamEventFinalMessage, Content: result.Output, AgentID: result.AgentID, Mode: result.Mode})
		s.runtime.CompleteAgentRun(run.ID, agentRunStatusForResult(result), result)
		return nil
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	_ = req
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(accepted)
}

func (s *Server) handleAgentRunRetry(w http.ResponseWriter, r *http.Request, run session.AgentRunSnapshot) {
	if strings.TrimSpace(run.Request) == "" {
		http.Error(w, "agent run cannot be retried without request", http.StatusBadRequest)
		return
	}
	if agentRunStatusActive(run.Status) {
		activeStatus := strings.ToLower(strings.TrimSpace(run.Status))
		if activeStatus != "paused_need_more_budget" {
			http.Error(w, "agent run is still active", http.StatusConflict)
			return
		}
	}
	if !s.ensureWorkspaceConfirmedForRun(w, run.Request) {
		return
	}
	var req agentRunActionRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	accepted, err := s.startAgentBackgroundWithSelectionAndRetry(run.Request, run.AgentID, "", "", run.ID, "retry")
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	_ = req
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(accepted)
}

func (s *Server) handleAgentRunToolApproval(w http.ResponseWriter, r *http.Request, run session.AgentRunSnapshot, action string, stream bool) {
	s.runtime.RestoreAgentRunApproval(run.ID)
	if refreshed, ok := s.runtime.AgentRun(run.ID); ok {
		run = refreshed
	}
	if !strings.EqualFold(strings.TrimSpace(run.Status), "awaiting_tool_approval") {
		http.Error(w, "agent run is not awaiting tool approval", http.StatusConflict)
		return
	}
	callID := s.agentRunPendingApprovalCallID(run)
	if callID == "" {
		http.Error(w, "agent run has no pending tool approval call id", http.StatusConflict)
		return
	}
	if agentRunToolApprovalAllAction(action) {
		if !s.agentRunToolApprovalsResumable(run) {
			http.Error(w, agentRunToolApprovalActionReason(false), http.StatusConflict)
			return
		}
	} else if !s.agentRunToolApprovalResumable(callID) {
		http.Error(w, agentRunToolApprovalActionReason(false), http.StatusConflict)
		return
	}
	if stream {
		writer, ok := newSSEWriter(w)
		if !ok {
			return
		}
		if err := s.runAgentRunToolApprovalAction(r.Context(), run.ID, callID, action, writer.write); err != nil {
			_ = writer.write(schema.StreamEvent{Type: schema.StreamEventError, Content: err.Error(), IsError: true})
		}
		return
	}
	var req agentRunActionRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	if req.Background {
		accepted, err := s.startAgentRunBackgroundAction(run.ID, action, func(ctx context.Context) error {
			return s.runAgentRunToolApprovalActionLocked(ctx, run.ID, callID, action, nil)
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(accepted)
		return
	}
	if err := s.runAgentRunToolApprovalAction(r.Context(), run.ID, callID, action, nil); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if updated, ok := s.runtime.AgentRun(run.ID); ok {
		writeJSON(w, s.agentRunWithApprovalRisk(updated))
		return
	}
	http.NotFound(w, r)
}

func (s *Server) runAgentRunToolApprovalAction(ctx context.Context, runID, callID, action string, handler func(schema.StreamEvent) error) error {
	s.agentExecMu.Lock()
	defer s.agentExecMu.Unlock()
	return s.runAgentRunToolApprovalActionLocked(ctx, runID, callID, action, handler)
}

func (s *Server) runAgentRunToolApprovalActionLocked(ctx context.Context, runID, callID, action string, handler func(schema.StreamEvent) error) error {
	ctx = agent.WithAgentRunID(ctx, runID)
	if run, ok := s.runtime.AgentRun(runID); ok {
		ctx = agent.WithExecutionTarget(ctx, run.TargetID)
	}
	record := s.recordAgentRunEvents(runID, handler)
	if action == "approve_task_scope" {
		if run, ok := s.runtime.AgentRun(runID); ok && len(run.PendingApprovals) > 1 {
			return s.runAgentRunToolApprovalAllAction(ctx, runID, action, record)
		}
	}
	if agentRunToolApprovalAllAction(action) {
		return s.runAgentRunToolApprovalAllAction(ctx, runID, action, record)
	}
	if !s.agentRunToolApprovalResumable(callID) {
		return fmt.Errorf("%s", agentRunToolApprovalActionReason(false))
	}
	var (
		result schema.ToolResult
		err    error
	)
	switch action {
	case "approve_task_scope":
		result, err = s.runtime.ApproveToolCallForAgentTask(ctx, callID)
	case "approve_tool":
		result, err = s.runtime.ApproveToolCall(ctx, callID)
	case "approve_remember_tool":
		result, err = s.runtime.ApproveToolCallAndRemember(ctx, callID)
	case "deny_tool":
		result, err = s.runtime.DenyToolCall(callID)
	default:
		return fmt.Errorf("unknown agent run tool approval action")
	}
	if err != nil {
		s.runtime.FailAgentRun(runID, err.Error())
		return err
	}
	if err := record(result.WithStreamEvent(schema.StreamEvent{Type: schema.StreamEventToolResult, ToolName: result.ToolName, ToolCallID: result.CallID, Content: result.Content, IsError: result.IsError, Suspended: result.Suspended})); err != nil {
		return err
	}
	s.runtime.MarkAgentRunApprovalResuming(runID)
	resumeResult, resumed, err := s.runtime.ResumeApprovedOrdinaryToolCall(ctx, callID, record)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			s.runtime.CancelAgentRun(runID, "agent run cancelled")
			return err
		}
		s.runtime.FailAgentRun(runID, err.Error())
		return err
	}
	if resumed {
		_ = record(schema.StreamEvent{Type: schema.StreamEventFinalMessage, Content: resumeResult.Output, AgentID: resumeResult.AgentID, Mode: resumeResult.Mode})
		s.runtime.CompleteAgentRun(runID, agentRunStatusForResult(resumeResult), resumeResult)
	}
	return nil
}

func (s *Server) runAgentRunToolApprovalAllAction(ctx context.Context, runID, action string, record func(schema.StreamEvent) error) error {
	run, ok := s.runtime.AgentRun(runID)
	if !ok {
		return fmt.Errorf("agent run not found: %s", runID)
	}
	if len(run.PendingApprovals) == 0 && strings.TrimSpace(run.PendingCallID) != "" {
		run.PendingApprovals = []session.PendingApprovalSnapshot{{CallID: run.PendingCallID, ToolName: run.PendingTool, AgentID: run.PendingAgentID, AgentRunID: runID}}
	}
	if len(run.PendingApprovals) == 0 {
		return fmt.Errorf("agent run has no pending tool approvals")
	}
	callIDs := s.agentRunPendingApprovalCallIDs(run)
	if !s.runtime.OrdinaryToolApprovalsResumable(callIDs) {
		return fmt.Errorf("%s", agentRunToolApprovalActionReason(false))
	}
	if action == "approve_task_scope" {
		if available, reason := s.agentRunTaskScopeApprovalAvailable(run); !available {
			return fmt.Errorf("%s", reason)
		}
	}
	var lastCallID string
	taskScopeGranted := false
	for _, pending := range run.PendingApprovals {
		callID := strings.TrimSpace(pending.CallID)
		if callID == "" {
			continue
		}
		lastCallID = callID
		var (
			result schema.ToolResult
			err    error
		)
		switch action {
		case "approve_task_scope":
			if !taskScopeGranted {
				result, err = s.runtime.ApproveToolCallForAgentTask(ctx, callID)
				taskScopeGranted = err == nil
			} else {
				result, err = s.runtime.ApproveToolCall(ctx, callID)
			}
		case "approve_all_tools":
			// Approve all means "stop asking for this run": remember the scope
			// when policy allows it, and fall back to a one-time approval for
			// tools whose risk policy forbids remembering.
			result, err = s.runtime.ApproveToolCallAndRemember(ctx, callID)
			if err != nil {
				result, err = s.runtime.ApproveToolCall(ctx, callID)
			}
		case "approve_remember_all_tools":
			result, err = s.runtime.ApproveToolCallAndRemember(ctx, callID)
		case "deny_all_tools":
			result, err = s.runtime.DenyToolCall(callID)
		default:
			return fmt.Errorf("unknown agent run tool approval action")
		}
		if err != nil {
			s.runtime.FailAgentRun(runID, err.Error())
			return err
		}
		if err := record(result.WithStreamEvent(schema.StreamEvent{Type: schema.StreamEventToolResult, ToolName: result.ToolName, ToolCallID: result.CallID, Content: result.Content, IsError: result.IsError, Suspended: result.Suspended})); err != nil {
			return err
		}
	}
	if strings.TrimSpace(lastCallID) == "" {
		return fmt.Errorf("agent run has no pending tool approval call id")
	}
	s.runtime.MarkAgentRunApprovalResuming(runID)
	resumeResult, resumed, err := s.runtime.ResumeApprovedOrdinaryToolCall(ctx, lastCallID, record)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			s.runtime.CancelAgentRun(runID, "agent run cancelled")
			return err
		}
		s.runtime.FailAgentRun(runID, err.Error())
		return err
	}
	if resumed {
		_ = record(schema.StreamEvent{Type: schema.StreamEventFinalMessage, Content: resumeResult.Output, AgentID: resumeResult.AgentID, Mode: resumeResult.Mode})
		s.runtime.CompleteAgentRun(runID, agentRunStatusForResult(resumeResult), resumeResult)
	}
	return nil
}

func (s *Server) agentRunTaskScopeApprovalAvailable(run session.AgentRunSnapshot) (bool, string) {
	callIDs := s.agentRunPendingApprovalCallIDs(run)
	if len(callIDs) == 0 {
		return false, "pending approval is not available"
	}
	reason := ""
	for _, callID := range callIDs {
		available, itemReason := s.runtime.CanApproveAgentTaskScope(callID)
		if !available {
			return false, itemReason
		}
		if reason == "" {
			reason = itemReason
		}
	}
	return true, reason
}

func (s *Server) handleAgentRunEventsStream(w http.ResponseWriter, r *http.Request, runID string) {
	writer, ok := newSSEWriter(w)
	if !ok {
		return
	}
	if err := writer.writeRetry(durableRunSSERetryMillis); err != nil {
		return
	}
	query := agentRunQueryFromRequest(r)
	lastSeq := query.Since
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	heartbeat := time.NewTicker(durableRunSSEHeartbeatInterval)
	defer heartbeat.Stop()

	for {
		run, exists := agentRunByID(s.sessionSnapshotWithApprovalRisk().AgentRuns, runID)
		if !exists {
			_ = writer.writeNamedJSON("agent_run_error", map[string]string{"error": "agent run not found"})
			return
		}
		query.Since = lastSeq
		events := agentRunEventsForQuery(run.Events, query)
		for _, event := range events {
			if event.Seq > lastSeq {
				lastSeq = event.Seq
			}
			if err := writer.writeAgentRunEvent(event); err != nil {
				return
			}
		}
		if agentRunStatusStreamComplete(run.Status) {
			_ = writer.writeNamedJSON("agent_run_snapshot", s.agentRunWithApprovalRisk(run))
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			if err := writer.writeComment("goflow-heartbeat"); err != nil {
				return
			}
		case <-ticker.C:
		}
	}
}

func (s *Server) startAgentBackground(input, action string) (agentRunBackgroundResponse, error) {
	return s.startAgentBackgroundWithSelection(input, "", "", "", action)
}

func (s *Server) startAgentBackgroundWithRetry(input, retryOf, action string) (agentRunBackgroundResponse, error) {
	return s.startAgentBackgroundWithSelectionAndRetry(input, "", "", "", retryOf, action)
}

func (s *Server) startAgentBackgroundWithSelection(input, agentID, skillName, toolName, action string) (agentRunBackgroundResponse, error) {
	return s.startAgentBackgroundWithSelectionAndTarget(input, agentID, skillName, toolName, "", action)
}

func (s *Server) startAgentBackgroundWithSelectionAndRetry(input, agentID, skillName, toolName, retryOf, action string) (agentRunBackgroundResponse, error) {
	return s.startAgentBackgroundWithSelectionAndRetryTarget(input, agentID, skillName, toolName, "", retryOf, action)
}

func (s *Server) startAgentBackgroundWithSelectionAndTarget(input, agentID, skillName, toolName, targetID, action string) (agentRunBackgroundResponse, error) {
	return s.startAgentBackgroundWithSelectionAndRetryTarget(input, agentID, skillName, toolName, targetID, "", action)
}

func (s *Server) startAgentBackgroundWithSelectionTargetAndAttachments(input, agentID, skillName, toolName, targetID string, attachments []schema.AttachmentRef, action string) (agentRunBackgroundResponse, error) {
	return s.startAgentBackgroundWithSelectionAndRetryTargetAttachments(input, agentID, skillName, toolName, targetID, "", attachments, agent.RunControls{}, action)
}

func (s *Server) startAgentBackgroundWithSelectionTargetAttachmentsAndControls(input, agentID, skillName, toolName, targetID string, attachments []schema.AttachmentRef, controls agent.RunControls, action string, routingPins ...[]session.ResourcePin) (agentRunBackgroundResponse, error) {
	return s.startAgentBackgroundWithSelectionAndRetryTargetAttachments(input, agentID, skillName, toolName, targetID, "", attachments, controls, action, routingPins...)
}

func (s *Server) startAgentBackgroundWithSelectionAndRetryTarget(input, agentID, skillName, toolName, targetID, retryOf, action string) (agentRunBackgroundResponse, error) {
	return s.startAgentBackgroundWithSelectionAndRetryTargetAttachments(input, agentID, skillName, toolName, targetID, retryOf, nil, agent.RunControls{}, action)
}

func (s *Server) startAgentBackgroundWithSelectionAndRetryTargetAttachments(input, agentID, skillName, toolName, targetID, retryOf string, attachments []schema.AttachmentRef, controls agent.RunControls, action string, routingPins ...[]session.ResourcePin) (agentRunBackgroundResponse, error) {
	if !s.agentExecMu.TryLock() {
		return agentRunBackgroundResponse{}, fmt.Errorf("another agent run is already active")
	}
	if strings.TrimSpace(agentID) != "" {
		if err := s.runtime.SetActiveAgent(strings.TrimSpace(agentID)); err != nil {
			s.agentExecMu.Unlock()
			return agentRunBackgroundResponse{}, err
		}
	}
	pins := s.agentTaskResourcePins(agentID, skillName, toolName)
	if len(routingPins) > 0 && len(routingPins[0]) > 0 {
		pins = session.CopyResourcePins(routingPins[0])
	}
	if strings.TrimSpace(retryOf) != "" {
		if previous, ok := s.runtime.AgentRun(retryOf); ok {
			if len(previous.ResourcePins) > 0 {
				pins = session.CopyResourcePins(previous.ResourcePins)
			}
			if strings.TrimSpace(targetID) == "" {
				targetID = previous.TargetID
			}
			if len(attachments) == 0 {
				attachments = append([]schema.AttachmentRef(nil), previous.Attachments...)
			}
			if strings.TrimSpace(controls.ReasoningEffort) == "" {
				controls.ReasoningEffort = previous.ReasoningEffort
			}
			if strings.TrimSpace(controls.PermissionMode) == "" {
				controls.PermissionMode = previous.PermissionMode
			}
		}
	}
	controls.ReasoningEffort = agent.NormalizeRunReasoningEffort(controls.ReasoningEffort)
	controls.PermissionMode = agent.NormalizeRunPermissionMode(controls.PermissionMode)
	runID := s.runtime.StartAgentRunWithOptions(input, session.AgentRunStartOptions{RetryOf: retryOf, AgentID: s.runtime.ActiveAgent(), TargetID: targetID, ResourcePins: pins, Attachments: attachments, ReasoningEffort: controls.ReasoningEffort, PermissionMode: controls.PermissionMode})
	if strings.TrimSpace(runID) == "" {
		s.agentExecMu.Unlock()
		return agentRunBackgroundResponse{}, fmt.Errorf("agent run could not be started")
	}
	ctx, cancel := context.WithCancel(context.Background())
	ctx = agent.WithAgentRunID(ctx, runID)
	executionAgent := strings.TrimSpace(s.runtime.ActiveAgent())
	if strings.TrimSpace(agentID) != "" {
		executionAgent = strings.TrimSpace(agentID)
	}
	ctx = agent.WithAgentTarget(ctx, executionAgent)
	ctx = agent.WithAgentSkill(ctx, skillName)
	ctx = agent.WithExecutionTarget(ctx, targetID)
	ctx = agent.WithTaskAttachments(ctx, attachments)
	ctx = agent.WithRunControls(ctx, controls)
	activeToken := s.registerActiveAgentRun(runID, cancel)
	go func() {
		defer s.agentExecMu.Unlock()
		defer s.unregisterActiveAgentRun(runID, activeToken)
		defer cancel()
		record := s.recordAgentRunEvents(runID, nil)
		expanded, err := s.expandAtReferences(ctx, input, record)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				s.runtime.CancelAgentRun(runID, "agent run cancelled")
				return
			}
			s.runtime.FailAgentRun(runID, err.Error())
			return
		}
		result, err := s.runtime.RunStream(ctx, expanded, record)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				s.runtime.CancelAgentRun(runID, "agent run cancelled")
				return
			}
			s.runtime.FailAgentRun(runID, err.Error())
			return
		}
		if action == "reply" {
			result.Mode = "chat"
		}
		s.runtime.CompleteAgentRun(runID, agentRunStatusForResult(result), result)
	}()
	return s.agentRunBackgroundResponse(runID, action, retryOf), nil
}

func (s *Server) startAgentRunBackgroundAction(runID, action string, run func(context.Context) error) (agentRunBackgroundResponse, error) {
	if !s.tryLockSettlingAgentRun(runID, settlingRunActionTimeout) {
		return agentRunBackgroundResponse{}, fmt.Errorf("another agent run is already active")
	}
	ctx, cancel := context.WithCancel(context.Background())
	activeToken := s.registerActiveAgentRun(runID, cancel)
	go func() {
		defer s.agentExecMu.Unlock()
		defer s.unregisterActiveAgentRun(runID, activeToken)
		defer cancel()
		if err := run(ctx); err != nil && !errors.Is(err, context.Canceled) && !agentRunEventIsRecoverableApprovalContextError(err.Error()) {
			s.runtime.AppendAgentRunEvent(runID, session.AgentRunEventSnapshot{
				Type:    string(schema.StreamEventError),
				Content: err.Error(),
				IsError: true,
			})
		}
	}()
	return s.agentRunBackgroundResponse(runID, action, ""), nil
}

// settlingRunActionTimeout covers the short interval in which a worker has
// already exposed a durable approval state but is still compacting and
// externalizing the completed turn. Approval actions for that same run wait
// for the worker; other runs remain excluded by the execution mutex.
const settlingRunActionTimeout = 30 * time.Second

func (s *Server) tryLockSettlingAgentRun(runID string, timeout time.Duration) bool {
	if s.agentExecMu.TryLock() {
		return true
	}
	if !s.agentRunCanSettle(runID) {
		return false
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		if s.agentExecMu.TryLock() {
			return true
		}
		if !s.agentRunCanSettle(runID) {
			return false
		}
	}
	return false
}

func (s *Server) agentRunCanSettle(runID string) bool {
	if strings.TrimSpace(runID) == "" {
		return false
	}
	s.activeAgentMu.Lock()
	defer s.activeAgentMu.Unlock()
	if len(s.activeAgentRuns) == 0 {
		return true
	}
	_, sameRunActive := s.activeAgentRuns[runID]
	return sameRunActive
}

func (s *Server) agentRunBackgroundResponse(runID, action, retryOf string) agentRunBackgroundResponse {
	base := "/api/agent-runs/" + strings.TrimSpace(runID)
	resp := agentRunBackgroundResponse{
		RunID:       strings.TrimSpace(runID),
		Status:      "running",
		Action:      strings.TrimSpace(action),
		RetryOf:     strings.TrimSpace(retryOf),
		EventsURL:   base + "/events/stream",
		TimelineURL: base + "/timeline",
		ReplayURL:   base + "/replay",
		ActionsURL:  base + "/actions",
		DiffsURL:    base + "/diffs",
		CancelURL:   base + "/cancel",
	}
	if run, ok := s.runtime.AgentRun(runID); ok {
		run = s.agentRunWithApprovalRisk(run)
		resp.Status = run.Status
		resp.Run = &run
	}
	return resp
}

func (s *Server) recordAgentRunEvents(runID string, handler func(event schema.StreamEvent) error) func(event schema.StreamEvent) error {
	if strings.TrimSpace(runID) == "" {
		return handler
	}
	return func(event schema.StreamEvent) error {
		event = s.streamEventWithRisk(event)
		if strings.TrimSpace(event.RunID) == "" {
			event.RunID = runID
		}
		s.runtime.AppendAgentRunEvent(runID, agentRunEventSnapshot(event))
		if handler == nil {
			return nil
		}
		return handler(event)
	}
}

func agentRunEventSnapshot(event schema.StreamEvent) session.AgentRunEventSnapshot {
	return session.AgentRunEventSnapshot{
		Type:                string(event.Type),
		Content:             event.Content,
		ToolName:            event.ToolName,
		ToolCallID:          event.ToolCallID,
		DurationMs:          event.DurationMs,
		ToolResultSummary:   event.ToolResultSummary,
		ArtifactRef:         event.ArtifactRef,
		ArtifactHash:        event.ArtifactHash,
		ToolResultBytes:     event.ToolResultContentBytes,
		ToolResultStored:    event.ToolResultStoredBytes,
		ToolResultTruncated: event.ToolResultTruncated,
		ArtifactRetention:   event.ArtifactRetention,
		Redaction:           event.Redaction,
		ArgumentsSummary:    event.ArgumentsSummary,
		ArgumentsHash:       event.ArgumentsHash,
		AgentID:             event.AgentID,
		Mode:                event.Mode,
		IsError:             event.IsError,
		NeedsAction:         event.NeedsAction,
		Suspended:           event.Suspended,
		TaskStage:           event.TaskStage,
		PromptTokens:        event.PromptTokens,
		OutputTokens:        event.OutputTokens,
		CachedTokens:        event.CachedTokens,
		OutputKind:          event.OutputKind,
		CacheHitRate:        event.CacheHitRate,
		Reason:              event.Reason,
		Severity:            event.Severity,
		BudgetScope:         event.BudgetScope,
		ContractCheck:       event.ContractCheck,
		SourceRef:           event.SourceRef,
		StopReason:          event.StopReason,
		ContinuationCount:   event.ContinuationCount,
		Incomplete:          event.Incomplete,
		PromptBudget:        event.PromptBudget,
		Risk:                event.Risk,
	}
}

func (s *Server) registerActiveAgentRun(runID string, cancel context.CancelFunc) *activeAgentRunToken {
	if strings.TrimSpace(runID) == "" || cancel == nil {
		return nil
	}
	token := &activeAgentRunToken{marker: 1}
	s.activeAgentMu.Lock()
	defer s.activeAgentMu.Unlock()
	if s.activeAgentRuns == nil {
		s.activeAgentRuns = make(map[string]activeAgentRun)
	}
	s.activeAgentRuns[runID] = activeAgentRun{cancel: cancel, token: token}
	return token
}

func (s *Server) unregisterActiveAgentRun(runID string, token *activeAgentRunToken) {
	if strings.TrimSpace(runID) == "" || token == nil {
		return
	}
	s.activeAgentMu.Lock()
	defer s.activeAgentMu.Unlock()
	if active, ok := s.activeAgentRuns[runID]; ok && active.token == token {
		delete(s.activeAgentRuns, runID)
	}
}

func (s *Server) agentRunCancelFunc(runID string) (context.CancelFunc, bool) {
	if strings.TrimSpace(runID) == "" {
		return nil, false
	}
	s.activeAgentMu.Lock()
	defer s.activeAgentMu.Unlock()
	active, ok := s.activeAgentRuns[runID]
	return active.cancel, ok
}

func agentRunByID(runs []session.AgentRunSnapshot, id string) (session.AgentRunSnapshot, bool) {
	for _, run := range runs {
		if run.ID == id {
			return run, true
		}
	}
	return session.AgentRunSnapshot{}, false
}

func agentRunEventsStreamPath(runID string) string {
	return "/api/agent-runs/" + strings.TrimSpace(runID) + "/events/stream"
}

func agentRunActionPath(runID, action string) string {
	return "/api/agent-runs/" + strings.TrimSpace(runID) + "/" + agentRunActionPathSegment(action)
}

func agentRunActionStreamPath(runID, action string) string {
	return agentRunActionPath(runID, action) + "/stream"
}

func agentRunActionPathSegment(action string) string {
	switch strings.TrimSpace(action) {
	case "approve_task_scope":
		return "approve-task"
	case "approve_tool":
		return "approve-tool"
	case "approve_remember_tool":
		return "approve-remember-tool"
	case "deny_tool":
		return "deny-tool"
	case "approve_all_tools":
		return "approve-tools"
	case "approve_remember_all_tools":
		return "approve-remember-tools"
	case "deny_all_tools":
		return "deny-tools"
	case "apply_staged_changes":
		return "apply-staged-changes"
	case "restore_staged_changes":
		return "restore-staged-changes"
	case "discard_staged_changes":
		return "discard-staged-changes"
	default:
		return strings.TrimSpace(action)
	}
}

func normalizeAgentRunActionPath(action string) string {
	switch strings.TrimSpace(action) {
	case "approve-task":
		return "approve_task_scope"
	case "approve-tool":
		return "approve_tool"
	case "approve-remember-tool":
		return "approve_remember_tool"
	case "deny-tool":
		return "deny_tool"
	case "approve-tools":
		return "approve_all_tools"
	case "approve-remember-tools":
		return "approve_remember_all_tools"
	case "deny-tools":
		return "deny_all_tools"
	case "apply-staged-changes":
		return "apply_staged_changes"
	case "restore-staged-changes":
		return "restore_staged_changes"
	case "discard-staged-changes":
		return "discard_staged_changes"
	case "continue-output", "continue":
		return "continue_output"
	default:
		return strings.TrimSpace(action)
	}
}

func agentRunStatusForResult(result schema.AgentResult) string {
	if result.Incomplete {
		return "paused_need_more_budget"
	}
	suspended := false
	denied := false
	succeededAfterDenial := false
	for _, toolResult := range result.ToolResults {
		if toolResult.Suspended {
			suspended = true
			continue
		}
		if toolResult.Denied {
			denied = true
			continue
		}
		if denied && !toolResult.IsError {
			succeededAfterDenial = true
		}
	}
	// A run that is waiting for another approval is not a denial, even when an
	// earlier call in the same run was denied.
	if suspended {
		return "awaiting_tool_approval"
	}
	// A denial decides the run status unless the run later completed work. This
	// covers policy rejections (terminal) while not overwriting a run that was
	// approved on retry and then executed successfully.
	if denied && !succeededAfterDenial {
		return "denied"
	}
	return "completed"
}

func agentRunToolApprovalAllAction(action string) bool {
	switch strings.TrimSpace(action) {
	case "approve_all_tools", "approve_remember_all_tools", "deny_all_tools":
		return true
	default:
		return false
	}
}

func (s *Server) agentRunPendingApprovalCallID(run session.AgentRunSnapshot) string {
	callID := strings.TrimSpace(run.PendingCallID)
	if callID != "" {
		return callID
	}
	pending := s.agentRunPendingApprovalCallIDs(run)
	if len(pending) == 0 {
		return ""
	}
	return pending[len(pending)-1]
}

func (s *Server) agentRunPendingApprovalCallIDs(run session.AgentRunSnapshot) []string {
	ids := make([]string, 0, len(run.PendingApprovals)+1)
	seen := make(map[string]struct{}, len(run.PendingApprovals)+1)
	for _, pending := range run.PendingApprovals {
		callID := strings.TrimSpace(pending.CallID)
		if callID == "" {
			continue
		}
		if _, ok := seen[callID]; ok {
			continue
		}
		seen[callID] = struct{}{}
		ids = append(ids, callID)
	}
	callID := strings.TrimSpace(run.PendingCallID)
	if callID != "" {
		if _, ok := seen[callID]; !ok {
			ids = append(ids, callID)
		}
	}
	return ids
}

func agentRunHasPersistedPendingApproval(run session.AgentRunSnapshot, callID string) bool {
	callID = strings.TrimSpace(callID)
	if callID == "" {
		return false
	}
	for _, pending := range run.PendingApprovals {
		if strings.EqualFold(strings.TrimSpace(pending.CallID), callID) {
			return true
		}
	}
	return false
}

func (s *Server) agentRunToolApprovalResumable(callID string) bool {
	if s == nil || s.runtime == nil || strings.TrimSpace(callID) == "" {
		return false
	}
	if _, ok := s.runtime.PendingApproval(callID); !ok {
		return false
	}
	return s.runtime.OrdinaryToolApprovalResumable(callID)
}

func (s *Server) agentRunToolApprovalsResumable(run session.AgentRunSnapshot) bool {
	if s == nil || s.runtime == nil {
		return false
	}
	callIDs := s.agentRunPendingApprovalCallIDs(run)
	if len(callIDs) == 0 {
		return false
	}
	for _, callID := range callIDs {
		if _, ok := s.runtime.PendingApproval(callID); !ok {
			return false
		}
	}
	return s.runtime.OrdinaryToolApprovalsResumable(callIDs)
}

func (s *Server) agentRunRememberToolApprovalAvailable(callID string, resumable bool, fallbackReason string) (bool, string) {
	if !resumable {
		return false, fallbackReason
	}
	if s == nil || s.runtime == nil {
		return false, fallbackReason
	}
	ok, reason := s.runtime.CanRememberPendingToolApproval(callID)
	if !ok {
		if strings.TrimSpace(reason) == "" {
			reason = fallbackReason
		}
		return false, reason
	}
	return true, "ordinary agent tool approval can be remembered for this session"
}

func (s *Server) agentRunToolApprovalAllowed(callID string, fallbackReason string) (bool, string) {
	if s == nil || s.runtime == nil {
		return false, fallbackReason
	}
	ok, reason := s.runtime.CanApprovePendingToolApproval(callID)
	if !ok {
		if strings.TrimSpace(reason) == "" {
			reason = fallbackReason
		}
		return false, reason
	}
	return true, fallbackReason
}

func (s *Server) agentRunRememberToolApprovalsAvailable(run session.AgentRunSnapshot, resumable bool, fallbackReason string) (bool, string) {
	if !resumable {
		return false, fallbackReason
	}
	if s == nil || s.runtime == nil {
		return false, fallbackReason
	}
	ok, reason := s.runtime.CanRememberPendingToolApprovals(s.agentRunPendingApprovalCallIDs(run))
	if !ok {
		if strings.TrimSpace(reason) == "" {
			reason = fallbackReason
		}
		return false, reason
	}
	return true, "ordinary agent tool approvals can be remembered for this session"
}

func (s *Server) agentRunToolApprovalsAllowed(run session.AgentRunSnapshot, fallbackReason string) (bool, string) {
	if s == nil || s.runtime == nil {
		return false, fallbackReason
	}
	ok, reason := s.runtime.CanApprovePendingToolApprovals(s.agentRunPendingApprovalCallIDs(run))
	if !ok {
		if strings.TrimSpace(reason) == "" {
			reason = fallbackReason
		}
		return false, reason
	}
	return true, fallbackReason
}

func agentRunToolApprovalActionReason(resumable bool) string {
	if resumable {
		return "ordinary agent tool approval can resume from the persisted agent run snapshot"
	}
	return "ordinary agent tool approval context is not available yet or is missing from the persisted agent run snapshot; retry or cancel the agent run"
}

// agentRunEventIsRecoverableApprovalContextError identifies a short-lived
// approval-store/persisted-snapshot race. The background approval action may
// start after the run has already resumed or completed; recording that control
// flow as a tool error would make an otherwise verified delivery fail quality
// gates. Real tool failures and explicit denials use different messages and
// remain blocking.
func agentRunEventIsRecoverableApprovalContextError(message string) bool {
	lower := strings.ToLower(strings.TrimSpace(message))
	return strings.Contains(lower, "ordinary agent tool approval context is not available") ||
		strings.Contains(lower, "ordinary agent tool approval context is missing")
}

func agentRunStatusActive(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "cancelling", "paused_need_more_budget":
		return true
	default:
		return false
	}
}

func agentRunStatusRetryable(status string) bool {
	status = strings.ToLower(strings.TrimSpace(status))
	return !agentRunStatusActive(status) || status == "paused_need_more_budget"
}

func agentRunRetryActionReason(status string) string {
	if strings.EqualFold(strings.TrimSpace(status), "paused_need_more_budget") {
		return "agent output was incomplete because model output or budget was exhausted; retry starts a new run from the saved request"
	}
	return ""
}

func agentRunStatusCancellable(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "cancelling", "awaiting_tool_approval", "paused_need_more_budget":
		return true
	default:
		return false
	}
}

func agentRunStatusStreamComplete(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "cancelling":
		return false
	default:
		return true
	}
}

func agentRunQueryFromRequest(r *http.Request) agentRunQuery {
	if r == nil || r.URL == nil {
		return agentRunQuery{}
	}
	values := r.URL.Query()
	limit, _ := strconv.Atoi(strings.TrimSpace(values.Get("limit")))
	if limit < 0 {
		limit = 0
	}
	if limit > 500 {
		limit = 500
	}
	since, _ := strconv.Atoi(strings.TrimSpace(firstWorkflowRunQueryValue(values.Get("since"), values.Get("cursor"), values.Get("after"))))
	if since < 0 {
		since = 0
	}
	if since == 0 {
		since, _ = strconv.Atoi(strings.TrimSpace(r.Header.Get("Last-Event-ID")))
		if since < 0 {
			since = 0
		}
	}
	return agentRunQuery{
		EventType:       normalizeWorkflowRunQueryToken(firstWorkflowRunQueryValue(values.Get("event_type"), values.Get("type"))),
		AgentID:         strings.TrimSpace(values.Get("agent_id")),
		ToolName:        strings.TrimSpace(values.Get("tool_name")),
		Query:           strings.TrimSpace(firstWorkflowRunQueryValue(values.Get("q"), values.Get("query"), values.Get("search"))),
		Limit:           limit,
		Since:           since,
		ErrorsOnly:      workflowRunQueryBool(values.Get("errors_only")) || workflowRunQueryBool(values.Get("error")),
		NeedsActionOnly: workflowRunQueryBool(values.Get("needs_action")) || workflowRunQueryBool(values.Get("pending")),
		SuspendedOnly:   workflowRunQueryBool(values.Get("suspended")),
		IncludeContent:  workflowRunQueryBool(values.Get("include_content")) || workflowRunQueryBool(values.Get("content")),
	}
}

func agentRunQueryWithDefaultWindow(r *http.Request, events []session.AgentRunEventSnapshot, limit int) agentRunQuery {
	query := agentRunQueryFromRequest(r)
	if limit <= 0 || r == nil || r.URL == nil || strings.TrimSpace(r.URL.Query().Get("limit")) != "" || query.Since > 0 {
		return query
	}
	query.Limit = limit
	if len(events) > limit {
		query.Since = events[len(events)-limit-1].Seq
	}
	return query
}

func agentRunEventsForQuery(events []session.AgentRunEventSnapshot, query agentRunQuery) []session.AgentRunEventSnapshot {
	filtered := make([]session.AgentRunEventSnapshot, 0, len(events))
	for _, event := range events {
		if !agentRunEventMatchesQuery(event, query) {
			continue
		}
		filtered = append(filtered, event)
		if query.Limit > 0 && len(filtered) >= query.Limit {
			break
		}
	}
	return filtered
}

func (s *Server) agentRunEventsForQuery(events []session.AgentRunEventSnapshot, query agentRunQuery) []session.AgentRunEventSnapshot {
	filtered := agentRunEventsForQuery(events, query)
	if len(filtered) == 0 || !query.IncludeContent {
		return filtered
	}
	return s.runtime.HydrateAgentRunEvents(filtered)
}

func agentRunTimeline(run session.AgentRunSnapshot, query agentRunQuery) []agentRunTimelineItem {
	withoutLimit := query
	withoutLimit.Limit = 0
	events := agentRunEventsForQuery(run.Events, withoutLimit)
	items := make([]agentRunTimelineItem, 0, len(events)+1)
	for _, event := range events {
		items = append(items, agentRunTimelineItem{
			At:          event.At,
			Kind:        "event",
			Type:        event.Type,
			AgentID:     event.AgentID,
			Mode:        event.Mode,
			ToolName:    event.ToolName,
			ToolCallID:  event.ToolCallID,
			Summary:     agentRunTimelineEventSummary(event),
			Content:     agentRunTimelineContent(event.Content, query),
			IsError:     event.IsError,
			NeedsAction: event.NeedsAction || event.Suspended,
			Suspended:   event.Suspended,
		})
	}
	if strings.TrimSpace(run.Status) != "" {
		items = append(items, agentRunTimelineItem{
			At:      firstWorkflowRunQueryValue(run.CompletedAt, run.UpdatedAt, run.StartedAt),
			Kind:    "run",
			Type:    "agent_run",
			Status:  run.Status,
			AgentID: run.AgentID,
			Mode:    run.Mode,
			Title:   run.ID,
			Summary: agentRunSnapshotSummary(run),
			Content: agentRunTimelineContent(run.Output, query),
			IsError: strings.EqualFold(run.Status, "failed"),
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].At == "" && items[j].At != "" {
			return false
		}
		if items[i].At != "" && items[j].At == "" {
			return true
		}
		if items[i].At == items[j].At {
			return items[i].Kind < items[j].Kind
		}
		return items[i].At < items[j].At
	})
	if query.Limit > 0 && len(items) > query.Limit {
		return append([]agentRunTimelineItem(nil), items[:query.Limit]...)
	}
	return items
}

func (s *Server) agentRunTimeline(run session.AgentRunSnapshot, query agentRunQuery) []agentRunTimelineItem {
	if query.IncludeContent {
		run = s.runtime.HydrateAgentRun(run)
	}
	return agentRunTimeline(run, query)
}

func agentRunEventMatchesQuery(event session.AgentRunEventSnapshot, query agentRunQuery) bool {
	if query.Since > 0 && event.Seq <= query.Since {
		return false
	}
	if query.EventType != "" && normalizeWorkflowRunQueryToken(event.Type) != query.EventType {
		return false
	}
	if query.AgentID != "" && !strings.EqualFold(strings.TrimSpace(event.AgentID), strings.TrimSpace(query.AgentID)) {
		return false
	}
	if query.ToolName != "" && !strings.EqualFold(strings.TrimSpace(event.ToolName), strings.TrimSpace(query.ToolName)) {
		return false
	}
	if query.ErrorsOnly && !event.IsError {
		return false
	}
	if query.NeedsActionOnly && !event.NeedsAction && !event.Suspended {
		return false
	}
	if query.SuspendedOnly && !event.Suspended {
		return false
	}
	if query.Query != "" && !agentRunEventContains(event, query.Query) {
		return false
	}
	return true
}

func agentRunTimelineEventSummary(event session.AgentRunEventSnapshot) string {
	if strings.TrimSpace(event.Content) != "" {
		return event.Content
	}
	if strings.TrimSpace(event.ArgumentsSummary) != "" {
		return event.ArgumentsSummary
	}
	if strings.TrimSpace(event.TaskStage) != "" {
		return event.TaskStage
	}
	if strings.TrimSpace(event.ToolName) != "" {
		return event.ToolName
	}
	return event.Type
}

func agentRunTimelineContent(content string, query agentRunQuery) string {
	if !query.IncludeContent {
		return ""
	}
	return content
}

func agentRunSnapshotSummary(run session.AgentRunSnapshot) string {
	if strings.TrimSpace(run.Error) != "" {
		return run.Error
	}
	if strings.TrimSpace(run.Output) != "" {
		return run.Output
	}
	if strings.TrimSpace(run.PendingTool) != "" {
		return "waiting for approval: " + strings.TrimSpace(run.PendingTool)
	}
	return run.Status
}

func agentRunEventContains(event session.AgentRunEventSnapshot, query string) bool {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return true
	}
	values := []string{
		event.Type,
		event.Content,
		event.ToolName,
		event.ToolCallID,
		event.ArgumentsSummary,
		event.AgentID,
		event.Mode,
		event.TaskStage,
	}
	for _, value := range values {
		if strings.Contains(strings.ToLower(value), query) {
			return true
		}
	}
	return false
}
