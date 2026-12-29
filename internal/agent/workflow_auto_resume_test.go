package agent

import (
	"github.com/FyMatt/GoFlow-Agent/pkg/schema"
	"testing"
)

func TestReadOnlyProviderPauseIsAutoResumeEligible(t *testing.T) {
	read := WorkflowStageResult{Result: schema.AgentResult{IncompleteReason: "provider response was interrupted: unexpected EOF [provider_code=provider_connection_eof]", ToolResults: []schema.ToolResult{{ToolName: "file_tools/read_file"}}}}
	if !workflowGraphStageAutoResumeEligible(read) {
		t.Fatal("read-only EOF should be eligible")
	}
	write := WorkflowStageResult{Result: schema.AgentResult{IncompleteReason: "provider response was interrupted: unexpected EOF [provider_code=provider_connection_eof]", ToolResults: []schema.ToolResult{{ToolName: "file_tools/write_file"}}}}
	if workflowGraphStageAutoResumeEligible(write) {
		t.Fatal("write stage must not auto-resume")
	}
	context := WorkflowStageResult{Result: schema.AgentResult{IncompleteReason: "context length exceeded [provider_code=context_length_exceeded]"}}
	if workflowGraphStageAutoResumeEligible(context) {
		t.Fatal("context overflow must not auto-resume")
	}
}
