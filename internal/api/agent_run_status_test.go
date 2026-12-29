package api

import (
	"testing"

	"github.com/FyMatt/GoFlow-Agent/pkg/schema"
)

func TestAgentRunStatusForResultDeniedHandling(t *testing.T) {
	cases := []struct {
		name   string
		result schema.AgentResult
		want   string
	}{
		{
			name:   "plain success",
			result: schema.AgentResult{Output: "done"},
			want:   "completed",
		},
		{
			name: "denied without final answer",
			result: schema.AgentResult{
				ToolResults: []schema.ToolResult{{ToolName: "apply_patch", Denied: true}},
			},
			want: "denied",
		},
		{
			name: "denied but a later tool call succeeded after approval retry",
			result: schema.AgentResult{
				Output: "已按批准执行并完成",
				ToolResults: []schema.ToolResult{
					{ToolName: "apply_patch", Denied: true, IsError: true},
					{ToolName: "apply_patch"},
				},
			},
			want: "completed",
		},
		{
			name: "terminal denial with text output stays denied",
			result: schema.AgentResult{
				Output:      "策略拒绝了该调用",
				ToolResults: []schema.ToolResult{{ToolName: "write_file", Denied: true, IsError: true}},
			},
			want: "denied",
		},
		{
			name: "denial must not hide a later suspension",
			result: schema.AgentResult{
				ToolResults: []schema.ToolResult{
					{ToolName: "apply_patch", Denied: true},
					{ToolName: "run_command", Suspended: true},
				},
			},
			want: "awaiting_tool_approval",
		},
		{
			name: "suspension alone",
			result: schema.AgentResult{
				ToolResults: []schema.ToolResult{{ToolName: "run_command", Suspended: true}},
			},
			want: "awaiting_tool_approval",
		},
		{
			name:   "budget exhaustion wins",
			result: schema.AgentResult{Incomplete: true, Output: "partial"},
			want:   "paused_need_more_budget",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := agentRunStatusForResult(tc.result); got != tc.want {
				t.Fatalf("agentRunStatusForResult()=%q, want %q", got, tc.want)
			}
		})
	}
}
