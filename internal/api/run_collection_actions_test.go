package api

import (
	"testing"

	"github.com/FyMatt/GoFlow-Agent/internal/session"
)

func TestRunCollectionWorkflowActionsForList(t *testing.T) {
	cases := map[string][]string{
		"awaiting_input":         {"submit_input", "retry", "cancel"},
		"awaiting_tool_approval": {"approve_tool", "deny_tool", "retry", "cancel"},
		"awaiting_approval":      {"approve_stage", "retry", "cancel"},
		"failed":                 {"retry"},
		"completed":              {"retry"},
	}
	for status, want := range cases {
		actions := runCollectionWorkflowActionsForList(session.WorkflowRunSnapshot{ID: "run-" + status, Name: "manual-flow", Request: "do it", Status: status})
		got := make([]string, 0, len(actions))
		for _, action := range actions {
			if action.Available {
				got = append(got, action.Name)
			}
		}
		if len(got) != len(want) {
			t.Fatalf("status %s: got %v want %v", status, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("status %s: got %v want %v", status, got, want)
			}
		}
	}
}

func TestRunCollectionAgentActionsForList(t *testing.T) {
	cases := map[string][]string{
		"running":                {"cancel"},
		"awaiting_tool_approval": {"approve_tool", "deny_tool", "retry", "cancel"},
		"failed":                 {"retry"},
		"completed":              {"retry"},
	}
	for status, want := range cases {
		actions := runCollectionAgentActionsForList(session.AgentRunSnapshot{ID: "run-" + status, Request: "do it", Status: status})
		got := make([]string, 0, len(actions))
		for _, action := range actions {
			if action.Available {
				got = append(got, action.Name)
			}
		}
		if len(got) != len(want) {
			t.Fatalf("status %s: got %v want %v", status, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("status %s: got %v want %v", status, got, want)
			}
		}
	}
}
