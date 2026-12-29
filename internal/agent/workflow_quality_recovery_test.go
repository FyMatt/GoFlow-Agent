package agent

import (
	"testing"

	"github.com/FyMatt/GoFlow-Agent/pkg/schema"
)

func TestQualityGateIgnoresRecoveredAggregateResponseFailure(t *testing.T) {
	stage := workflowGraphStage{Name: "quality", Params: map[string]string{
		"verification_mode":    "command",
		"require_verification": "true",
		"require_evidence":     "true",
		"min_score":            "82",
	}}
	failed := schema.ToolResult{CallID: "test-1", ToolName: "command_tools/run_command", IsError: true, Content: `{"program":"python","args":["-m","unittest"],"exit_code":1}`}
	passed := schema.ToolResult{CallID: "test-2", ToolName: "command_tools/run_command", Content: `{"program":"python","args":["-m","unittest"],"exit_code":0}`}
	result := WorkflowStageResult{Stage: "implement", Status: "completed", Result: schema.AgentResult{
		Output:      "修复后测试通过。",
		ToolResults: []schema.ToolResult{failed, passed},
		Verification: []schema.Verification{
			{Kind: "response", Status: "failed", Detail: "one retried tool failed earlier"},
			{Kind: "tool", Status: "failed", Detail: failed.Content},
			{Kind: "tool", Status: "passed", Detail: passed.Content},
		},
	}}
	got := evaluateWorkflowGraphQualityGate(stage, []WorkflowStageResult{result})
	if !got.Passed {
		t.Fatalf("recovered aggregate/tool failures must not fail the gate: %#v", got)
	}
}

func TestFinalHandoffSkipsAggregateResponseAndRecoveredToolFailures(t *testing.T) {
	failed := schema.ToolResult{CallID: "test-1", ToolName: "command_tools/run_command", IsError: true, Content: `{"program":"python","args":["-m","unittest"],"exit_code":1}`}
	passed := schema.ToolResult{CallID: "test-2", ToolName: "command_tools/run_command", Content: `{"program":"python","args":["-m","unittest"],"exit_code":0}`}
	stage := WorkflowStageResult{Stage: "implement", Status: "completed", Result: schema.AgentResult{
		Output:       "实现完成，重试后测试通过。",
		ToolResults:  []schema.ToolResult{failed, passed},
		Verification: []schema.Verification{{Kind: "response", Status: "failed", Detail: "intermediate failure"}, {Kind: "tool", Status: "failed", Detail: failed.Content}},
	}}
	issues := workflowGraphFinalQualityIssuesForStage(stage)
	if len(issues) != 0 {
		t.Fatalf("recovered tool failures must not be reintroduced into final handoff: %#v", issues)
	}
}

func TestQualityGateTreatsMissingProcessEnvironmentAsRecoveredAttempt(t *testing.T) {
	stage := workflowGraphStage{Name: "quality", Params: map[string]string{
		"verification_mode":    "command",
		"require_verification": "true",
		"require_evidence":     "true",
		"min_score":            "82",
	}}
	failed := schema.ToolResult{CallID: "start-1", ToolName: "command_tools/start_process", IsError: true, Content: `env_refs variable "PORT" is not set`}
	passed := schema.ToolResult{CallID: "start-2", ToolName: "command_tools/start_process", Content: `{"program":"node","args":["server/index.js"],"running":true,"process_error":""}`}
	result := WorkflowStageResult{Stage: "implement", Status: "completed", Result: schema.AgentResult{
		Output:       "server started",
		ToolResults:  []schema.ToolResult{failed, passed},
		Verification: []schema.Verification{{Kind: "tool", Status: "failed", Detail: failed.Content}},
	}}
	got := evaluateWorkflowGraphQualityGate(stage, []WorkflowStageResult{result})
	if got.ToolErrors != 0 || got.ExplorationErrors == 0 {
		t.Fatalf("missing optional process env should not be a blocking tool error: %#v", got)
	}
}

func TestFinalHandoffTreatsWarningQualityGateAsAdjudicatedCheckpoint(t *testing.T) {
	completed := []WorkflowStageResult{
		{Stage: "plan", Status: "completed", Result: schema.AgentResult{Verification: []schema.Verification{{Kind: "tool", Status: "failed", Detail: "exploration command failed"}}}},
		{Stage: "quality", NodeType: "quality_gate", Status: "completed", Output: WorkflowStageOutput{Variables: map[string]string{"quality_status": "warning"}}},
		{Stage: "final-report", Status: "completed"},
	}
	if handoff := buildWorkflowGraphFinalQualityHandoff(completed); handoff.HasIssues() {
		t.Fatalf("historical issues already adjudicated as a warning must not block the final report: %#v", handoff)
	}
}
