package agent

import (
	"os"
	"strconv"
	"strings"
)

// routeMainModel allows a deployment to route unusually large prompts to a
// separately configured model without changing the agent profile on disk.
// Defaults are opt-in; an unset or empty heavy model keeps the profile model.
func routeMainModel(input, base string) string {
	heavy := strings.TrimSpace(os.Getenv("GOFLOW_HEAVY_MODEL"))
	if heavy == "" || strings.TrimSpace(heavy) == strings.TrimSpace(base) {
		return base
	}
	threshold := 24000
	if raw := strings.TrimSpace(os.Getenv("GOFLOW_MODEL_ROUTE_TOKENS")); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value > 0 {
			threshold = value
		}
	}
	estimated := len([]rune(input)) / 3
	if estimated >= threshold {
		return heavy
	}
	return base
}
