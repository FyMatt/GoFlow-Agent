package agent

import "testing"

func TestBuildSoftwareTeamPlan(t *testing.T) {
	plan, err := BuildTeamRunPlanByName("software-task-team")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Roles) < 3 || len(plan.Handoffs) == 0 {
		t.Fatalf("incomplete plan: %#v", plan)
	}
	if plan.Roles[0].Name == "" || plan.Roles[0].Agent == "" {
		t.Fatalf("role missing agent: %#v", plan.Roles[0])
	}
}
