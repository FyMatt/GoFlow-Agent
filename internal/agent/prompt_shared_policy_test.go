package agent

import (
	"strings"
	"testing"

	"github.com/FyMatt/GoFlow-Agent/internal/config"
	"github.com/FyMatt/GoFlow-Agent/internal/session"
	"github.com/FyMatt/GoFlow-Agent/pkg/schema"
)

func TestBuildSystemPromptInjectsSharedSkillPoliciesOnce(t *testing.T) {
	cases := []struct {
		skill  string
		needle string
	}{
		{skill: "code-audit", needle: "任务涉及可能更新的 API"},
		{skill: "code-writing", needle: "任务涉及可能更新的 API"},
		{skill: "execution-plan", needle: "任务涉及可能更新的 API"},
		{skill: "code-audit", needle: "严重程度只表示影响"},
		{skill: "web-vulnerability-research", needle: "每项发现使用机器字段"},
		{skill: "authorized-red-team-validation", needle: "可利用性必须取"},
		{skill: "security-assessment", needle: "通知必须有实际 event_id 和回执"},
		{skill: "security-incident-investigation", needle: "通知必须有实际 event_id 和回执"},
	}
	profile := config.AgentProfile{Name: "policy-test", Mode: "audit"}
	for _, tt := range cases {
		t.Run(tt.skill+"/"+tt.needle, func(t *testing.T) {
			prompt := BuildSystemPrompt(profile, &schema.Skill{Name: tt.skill}, session.Snapshot{})
			if got := strings.Count(prompt, tt.needle); got != 1 {
				t.Fatalf("shared policy %q injected %d times, want 1", tt.needle, got)
			}
		})
	}
	prompt := BuildSystemPrompt(profile, &schema.Skill{Name: "deployment"}, session.Snapshot{})
	if strings.Contains(prompt, "Shared vulnerability finding contract:") || strings.Contains(prompt, "Shared public-documentation policy:") {
		t.Fatal("unrelated skill received a shared policy that it does not use")
	}
}

func TestSharedWorkflowPolicyTokenExpandsToCanonicalText(t *testing.T) {
	runner := &WorkflowRunner{}
	template, ok := runner.WorkflowTemplate("complex-project-delivery")
	if !ok {
		t.Fatal("complex-project-delivery template missing")
	}
	expanded := 0
	for _, stage := range template.Graph.Stages {
		policy := strings.TrimSpace(stage.Params["docs_policy"])
		if policy == workflowSharedPolicyTokenPublicDocs {
			t.Fatalf("stage %s kept unresolved shared policy token", stage.Name)
		}
		if policy == workflowPublicDocsPolicyText {
			expanded++
		}
	}
	if expanded == 0 {
		t.Fatal("expected at least one stage to expand the shared public-docs policy")
	}
	entries, err := embeddedWorkflowTemplateFS.ReadDir("templates/workflows")
	if err != nil {
		t.Fatal(err)
	}
	tokens := 0
	for _, entry := range entries {
		data, err := embeddedWorkflowTemplateFS.ReadFile("templates/workflows/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		tokens += strings.Count(string(data), workflowSharedPolicyTokenPublicDocs)
	}
	if tokens == 0 {
		t.Fatal("expected built-in workflow YAML to reference the shared docs policy token")
	}
}
