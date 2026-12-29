package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/FyMatt/GoFlow-Agent/pkg/schema"
)

// TaskRouteDecision is an advisory orchestration decision. Callers must
// validate the target and fall back to Agent when confidence or validation
// fails.
type TaskRouteDecision struct {
	Kind       string  `json:"kind"`
	Target     string  `json:"target,omitempty"`
	Confidence float64 `json:"confidence,omitempty"`
	Reason     string  `json:"reason,omitempty"`
}

// ClassifyTaskRoute asks the configured inexpensive router model to choose
// agent, workflow, or team. It never executes the selected target.
func (r *Runtime) ClassifyTaskRoute(ctx context.Context, input string, workflows, teams []string) (TaskRouteDecision, error) {
	if r == nil || strings.TrimSpace(input) == "" {
		return TaskRouteDecision{}, fmt.Errorf("task input is required")
	}
	runner, ok := r.agentRunner(r.ActiveAgent())
	if !ok {
		return TaskRouteDecision{}, fmt.Errorf("active agent is unavailable")
	}
	target, ok := r.effectiveAuxiliaryModelTarget(auxiliaryModelRouter, runner.profile, runner.llm)
	if !ok {
		return TaskRouteDecision{}, fmt.Errorf("auxiliary router is not configured")
	}
	system := "Classify the task for GoFlow orchestration. Return only JSON: {\"kind\":\"agent|workflow|team\",\"target\":\"\",\"confidence\":0.0,\"reason\":\"\"}. " +
		"Use agent for focused single-scope work, workflow for a named fixed process, and team only for broad multi-stage work needing planning, implementation, and independent review. " +
		"Target must be one of the supplied names, or empty for agent. Do not invent names. Be conservative with team."
	user := fmt.Sprintf("Task:\n%s\n\nWorkflow names:\n%s\nTeam names:\n%s", strings.TrimSpace(input), strings.Join(workflows, "\n"), strings.Join(teams, "\n"))
	resp, err := target.llm.Chat(ctx, schema.ChatRequest{Model: target.route.Model, System: system, Messages: []schema.Message{{Role: "user", Content: user}}, Temperature: 0, MaxTokens: 300})
	if err != nil {
		return TaskRouteDecision{}, err
	}
	return parseTaskRouteDecision(resp.Message.Content)
}

func parseTaskRouteDecision(content string) (TaskRouteDecision, error) {
	text := strings.TrimSpace(content)
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start >= 0 && end > start {
		text = text[start : end+1]
	}
	var decision TaskRouteDecision
	if err := json.Unmarshal([]byte(text), &decision); err != nil {
		return TaskRouteDecision{}, err
	}
	decision.Kind = strings.ToLower(strings.TrimSpace(decision.Kind))
	switch decision.Kind {
	case "agent", "workflow", "team":
	default:
		return TaskRouteDecision{}, fmt.Errorf("invalid route kind %q", decision.Kind)
	}
	if decision.Confidence < 0 || decision.Confidence > 1 {
		decision.Confidence = 0
	}
	return decision, nil
}
