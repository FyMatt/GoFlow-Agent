package api

import (
	"net/http"

	"github.com/FyMatt/GoFlow-Agent/internal/config"
)

func (s *Server) handleProviderReload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s == nil || s.runtime == nil {
		http.Error(w, "runtime is not configured", http.StatusServiceUnavailable)
		return
	}
	workspaceRoot := ""
	if s.workspace != nil {
		workspaceRoot = s.workspace.Root()
	}
	cfg, err := config.LoadForWorkspace(s.runtime.ConfigPath(), workspaceRoot)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.runtime.ReloadProviders(cfg); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, map[string]string{"status": "reloaded"})
}
