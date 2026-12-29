package agent

import (
	"context"
	"fmt"
	"strings"
)

// TeamRoleRunner executes one role with only its declared input artifacts and
// returns only its declared output artifacts. Implementations may wrap an Agent
// or Workflow run; the executor never passes a sibling transcript through.
type TeamRoleRunner func(ctx context.Context, task TeamRoleTask, inputs map[string]string) (TeamRoleOutput, error)

type TeamRoleOutput struct {
	Role       string            `json:"role"`
	Status     string            `json:"status"`
	Summary    string            `json:"summary,omitempty"`
	Artifacts  map[string]string `json:"artifacts,omitempty"`
	ReworkRole string            `json:"rework_role,omitempty"`
}

type TeamRunResult struct {
	Template string           `json:"template"`
	Status   string           `json:"status"`
	Roles    []TeamRoleOutput `json:"roles"`
	Final    string           `json:"final,omitempty"`
}

// RunTeamPlan executes roles in template order. Each role receives only the
// artifacts declared in its Consumes list; each output is scoped to Produces.
type TeamRunOptions struct {
	Approve    func(ctx context.Context, task TeamRoleTask) (bool, error)
	MaxRoles   int
	MaxReworks int
}

func RunTeamPlan(ctx context.Context, plan TeamRunPlan, request string, runner TeamRoleRunner) (TeamRunResult, error) {
	return RunTeamPlanWithOptions(ctx, plan, request, runner, TeamRunOptions{})
}

func RunTeamPlanWithOptions(ctx context.Context, plan TeamRunPlan, request string, runner TeamRoleRunner, options TeamRunOptions) (TeamRunResult, error) {
	if runner == nil {
		return TeamRunResult{}, fmt.Errorf("team role runner is required")
	}
	if len(plan.Roles) == 0 {
		return TeamRunResult{}, fmt.Errorf("team plan has no roles")
	}
	result := TeamRunResult{Template: plan.Template, Status: "running"}
	if options.MaxRoles > 0 && len(plan.Roles) > options.MaxRoles {
		result.Status = "budget_exhausted"
		return result, nil
	}
	artifacts := map[string]string{}
	reworks := 0
	reworkSeen := map[string]struct{}{}
	for index := 0; index < len(plan.Roles); index++ {
		role := plan.Roles[index]
		if options.Approve != nil {
			approved, err := options.Approve(ctx, role)
			if err != nil {
				result.Status = "failed"
				return result, err
			}
			if !approved {
				result.Status = "awaiting_approval"
				return result, nil
			}
		}
		inputs := map[string]string{"request": request}
		for _, name := range role.Consumes {
			if value, ok := artifacts[name]; ok {
				inputs[name] = value
			}
		}
		output, err := runner(ctx, role, inputs)
		if err != nil {
			result.Status = "failed"
			return result, fmt.Errorf("team role %s: %w", role.Name, err)
		}
		output.Role = role.Name
		if strings.TrimSpace(output.Status) == "" {
			output.Status = "completed"
		}
		produced := map[string]string{}
		for _, name := range role.Produces {
			if value, ok := output.Artifacts[name]; ok {
				produced[name] = value
				artifacts[name] = value
			}
		}
		output.Artifacts = produced
		result.Roles = append(result.Roles, output)
		if strings.EqualFold(output.Status, "rework") {
			target := strings.TrimSpace(output.ReworkRole)
			if target == "" && index > 0 {
				target = plan.Roles[index-1].Name
			}
			targetIndex := -1
			for i := 0; i < index; i++ {
				if strings.EqualFold(plan.Roles[i].Name, target) {
					targetIndex = i
					break
				}
			}
			if targetIndex < 0 {
				result.Status = "rework_invalid"
				return result, nil
			}
			limit := options.MaxReworks
			if limit <= 0 {
				limit = 2
			}
			key := target + "\x00" + strings.TrimSpace(output.Summary)
			if _, ok := reworkSeen[key]; ok || reworks >= limit {
				result.Status = "rework_exhausted"
				return result, nil
			}
			reworkSeen[key] = struct{}{}
			reworks++
			index = targetIndex - 1
			continue
		}
		for _, name := range role.Produces {
			if strings.TrimSpace(produced[name]) == "" {
				result.Roles[len(result.Roles)-1].Status = "incomplete"
				result.Roles[len(result.Roles)-1].Summary = "missing required artifact: " + name
				result.Status = "incomplete"
				return result, nil
			}
		}
		if !strings.EqualFold(output.Status, "completed") {
			result.Status = output.Status
			return result, nil
		}
	}
	result.Status = "completed"
	if len(result.Roles) > 0 {
		result.Final = result.Roles[len(result.Roles)-1].Summary
	}
	return result, nil
}
