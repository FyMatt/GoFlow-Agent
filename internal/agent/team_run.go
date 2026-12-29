package agent

import (
	"fmt"
	"strings"
)

// TeamRunPlan is the execution-facing projection of a declarative TeamTemplate.
// It deliberately contains only role handoffs and artifact contracts; child
// agent transcripts never cross this boundary.
type TeamRunPlan struct {
	Template string         `json:"template"`
	Title    string         `json:"title,omitempty"`
	Roles    []TeamRoleTask `json:"roles"`
	Handoffs []TeamHandoff  `json:"handoffs,omitempty"`
}

type TeamRoleTask struct {
	Name           string   `json:"name"`
	Agent          string   `json:"agent"`
	Skill          string   `json:"skill,omitempty"`
	Responsibility []string `json:"responsibilities,omitempty"`
	Consumes       []string `json:"consumes,omitempty"`
	Produces       []string `json:"produces,omitempty"`
	AllowedTools   []string `json:"allowed_tools,omitempty"`
}

type TeamHandoff struct {
	From       string   `json:"from"`
	To         string   `json:"to"`
	Kind       string   `json:"kind,omitempty"`
	Artifacts  []string `json:"artifacts,omitempty"`
	Blackboard []string `json:"blackboard,omitempty"`
}

// BuildTeamRunPlan converts one loaded team template into a validated plan.
func BuildTeamRunPlan(template TeamTemplate) (TeamRunPlan, error) {
	name := strings.TrimSpace(template.Name)
	if name == "" {
		return TeamRunPlan{}, fmt.Errorf("team template name is required")
	}
	plan := TeamRunPlan{Template: name, Title: template.Title}
	seen := map[string]bool{}
	for _, role := range template.RoleTemplates {
		roleName := strings.TrimSpace(role.Name)
		if roleName == "" || strings.TrimSpace(role.Agent) == "" {
			return TeamRunPlan{}, fmt.Errorf("team %q has a role without name or agent", name)
		}
		if seen[roleName] {
			return TeamRunPlan{}, fmt.Errorf("team %q has duplicate role %q", name, roleName)
		}
		seen[roleName] = true
		plan.Roles = append(plan.Roles, TeamRoleTask{
			Name: roleName, Agent: strings.TrimSpace(role.Agent), Skill: strings.TrimSpace(role.Skill),
			Responsibility: append([]string(nil), role.Responsibilities...),
			Consumes:       append([]string(nil), role.Consumes...),
			Produces:       append([]string(nil), role.Produces...),
			AllowedTools:   append([]string(nil), role.Tools...),
		})
	}
	if len(plan.Roles) == 0 {
		return TeamRunPlan{}, fmt.Errorf("team %q has no roles", name)
	}
	for _, handoff := range template.Handoffs {
		from, to := strings.TrimSpace(handoff.From), strings.TrimSpace(handoff.To)
		if !seen[from] || !seen[to] {
			return TeamRunPlan{}, fmt.Errorf("team %q handoff %q -> %q references an unknown role", name, from, to)
		}
		plan.Handoffs = append(plan.Handoffs, TeamHandoff{
			From: from, To: to, Kind: strings.TrimSpace(handoff.Kind),
			Artifacts:  append([]string(nil), handoff.Artifacts...),
			Blackboard: append([]string(nil), handoff.Blackboard...),
		})
	}
	return plan, nil
}

// BuildTeamRunPlanByName loads a built-in or custom team template by name.
func BuildTeamRunPlanByName(name string) (TeamRunPlan, error) {
	template, ok := LoadTeamTemplate(name)
	if !ok {
		return TeamRunPlan{}, fmt.Errorf("team template %q not found", name)
	}
	return BuildTeamRunPlan(template)
}
