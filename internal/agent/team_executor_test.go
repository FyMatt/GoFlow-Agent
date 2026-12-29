package agent

import (
	"context"
	"testing"
)

func TestRunTeamPlanScopesArtifacts(t *testing.T) {
	plan, err := BuildTeamRunPlanByName("software-task-team")
	if err != nil {
		t.Fatal(err)
	}
	seen := []string{}
	result, err := RunTeamPlan(context.Background(), plan, "build it", func(ctx context.Context, task TeamRoleTask, inputs map[string]string) (TeamRoleOutput, error) {
		seen = append(seen, task.Name)
		artifacts := map[string]string{}
		for _, name := range task.Produces {
			artifacts[name] = task.Name + ":" + name
		}
		return TeamRoleOutput{Status: "completed", Summary: task.Name + " done", Artifacts: artifacts}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "completed" || len(result.Roles) != len(plan.Roles) {
		t.Fatalf("unexpected result: %#v", result)
	}
	if len(seen) != len(plan.Roles) {
		t.Fatalf("roles not executed in order: %#v", seen)
	}
	for _, role := range result.Roles {
		if role.Artifacts == nil && len(role.Artifacts) != 0 {
			t.Fatalf("unscoped artifacts: %#v", role)
		}
	}
}

func TestRunTeamPlanHonorsApprovalGate(t *testing.T) {
	plan, err := BuildTeamRunPlanByName("software-task-team")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	result, err := RunTeamPlanWithOptions(context.Background(), plan, "x", func(ctx context.Context, task TeamRoleTask, inputs map[string]string) (TeamRoleOutput, error) {
		calls++
		return TeamRoleOutput{Status: "completed", Artifacts: map[string]string{}}, nil
	}, TeamRunOptions{Approve: func(ctx context.Context, task TeamRoleTask) (bool, error) { return false, nil }})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "awaiting_approval" || calls != 0 {
		t.Fatalf("unexpected result=%#v calls=%d", result, calls)
	}
}

func TestRunTeamPlanHonorsRoleBudget(t *testing.T) {
	plan, err := BuildTeamRunPlanByName("software-task-team")
	if err != nil {
		t.Fatal(err)
	}
	result, err := RunTeamPlanWithOptions(context.Background(), plan, "x", func(ctx context.Context, task TeamRoleTask, inputs map[string]string) (TeamRoleOutput, error) {
		return TeamRoleOutput{Status: "completed"}, nil
	}, TeamRunOptions{MaxRoles: 1})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "budget_exhausted" {
		t.Fatalf("expected budget_exhausted, got %#v", result)
	}
}

func TestRunTeamPlanReworkLoopIsBoundedAndStopsOnProgress(t *testing.T) {
	plan := TeamRunPlan{Template: "rework", Roles: []TeamRoleTask{
		{Name: "implementer", Agent: "fixer", Produces: []string{"code"}},
		{Name: "reviewer", Agent: "auditor", Consumes: []string{"code"}, Produces: []string{"review"}},
	}}
	reviewCalls := 0
	calls := 0
	result, err := RunTeamPlanWithOptions(context.Background(), plan, "x", func(ctx context.Context, task TeamRoleTask, inputs map[string]string) (TeamRoleOutput, error) {
		calls++
		if task.Name == "reviewer" {
			reviewCalls++
			if reviewCalls == 1 {
				return TeamRoleOutput{Status: "rework", ReworkRole: "implementer", Summary: "missing test"}, nil
			}
			return TeamRoleOutput{Status: "completed", Summary: "approved", Artifacts: map[string]string{"review": "ok"}}, nil
		}
		return TeamRoleOutput{Status: "completed", Summary: "implemented", Artifacts: map[string]string{"code": "v1"}}, nil
	}, TeamRunOptions{MaxReworks: 1})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "completed" || calls != 4 || reviewCalls != 2 {
		t.Fatalf("unexpected result=%#v calls=%d reviews=%d", result, calls, reviewCalls)
	}
}

func TestRunTeamPlanStopsRepeatedReworkWithoutProgress(t *testing.T) {
	plan := TeamRunPlan{Template: "rework", Roles: []TeamRoleTask{
		{Name: "implementer", Agent: "fixer", Produces: []string{"code"}},
		{Name: "reviewer", Agent: "auditor", Consumes: []string{"code"}},
	}}
	result, err := RunTeamPlanWithOptions(context.Background(), plan, "x", func(ctx context.Context, task TeamRoleTask, inputs map[string]string) (TeamRoleOutput, error) {
		if task.Name == "reviewer" {
			return TeamRoleOutput{Status: "rework", ReworkRole: "implementer", Summary: "same failure"}, nil
		}
		return TeamRoleOutput{Status: "completed", Summary: "implemented", Artifacts: map[string]string{"code": "v1"}}, nil
	}, TeamRunOptions{MaxReworks: 5})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "rework_exhausted" {
		t.Fatalf("expected rework_exhausted, got %#v", result)
	}
}

func TestRunTeamPlanStopsWhenRoleMissesDeclaredArtifact(t *testing.T) {
	plan := TeamRunPlan{Template: "artifact", Roles: []TeamRoleTask{
		{Name: "reviewer", Agent: "auditor", Produces: []string{"review"}},
	}}
	result, err := RunTeamPlanWithOptions(context.Background(), plan, "x", func(ctx context.Context, task TeamRoleTask, inputs map[string]string) (TeamRoleOutput, error) {
		return TeamRoleOutput{Status: "completed", Summary: "done"}, nil
	}, TeamRunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "incomplete" || len(result.Roles) != 1 || result.Roles[0].Status != "incomplete" {
		t.Fatalf("expected incomplete artifact result, got %#v", result)
	}
}
