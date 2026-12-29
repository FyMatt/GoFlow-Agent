package api

import (
	"net/http"
	"strings"

	"github.com/FyMatt/GoFlow-Agent/internal/agent"
)

// handleTeamRunPlan exposes the declarative team template as an execution plan.
// Actual child-agent dispatch is intentionally separate from the read-only plan.
func (s *Server) handleTeamRunPlan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimSpace(r.URL.Query().Get("template"))
	if name == "" {
		name = "software-task-team"
	}
	plan, err := agent.BuildTeamRunPlanByName(name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	writeJSON(w, plan)
}
