package agent

import "testing"

func TestParseTaskRouteDecision(t *testing.T) {
	decision, err := parseTaskRouteDecision("```json\n{\"kind\":\"team\",\"target\":\"software-task-team\",\"confidence\":0.82,\"reason\":\"broad\"}\n```")
	if err != nil {
		t.Fatal(err)
	}
	if decision.Kind != "team" || decision.Target != "software-task-team" || decision.Confidence != 0.82 {
		t.Fatalf("unexpected decision: %#v", decision)
	}
	if _, err := parseTaskRouteDecision(`{"kind":"invalid"}`); err == nil {
		t.Fatal("invalid kind accepted")
	}
}
