package agent

import "testing"

func TestRouteMainModelUsesHeavyModelForLargePrompt(t *testing.T) {
	t.Setenv("GOFLOW_HEAVY_MODEL", "heavy")
	t.Setenv("GOFLOW_MODEL_ROUTE_TOKENS", "10")
	if got := routeMainModel("1234567890123456789012345678901234567890", "light"); got != "heavy" {
		t.Fatalf("expected heavy route, got %q", got)
	}
	if got := routeMainModel("short", "light"); got != "light" {
		t.Fatalf("expected light route, got %q", got)
	}
}
