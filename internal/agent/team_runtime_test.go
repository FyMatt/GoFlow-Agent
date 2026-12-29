package agent

import "testing"

func TestRuntimeTeamRoleRunnerRequiresRuntime(t *testing.T) {
	var runtime *Runtime
	runner := runtime.TeamRoleRunner()
	if _, err := runner(t.Context(), TeamRoleTask{Agent: "chat"}, map[string]string{"request": "x"}); err == nil {
		t.Fatal("nil runtime should fail")
	}
}
