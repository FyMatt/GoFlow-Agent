package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/FyMatt/GoFlow-Agent/internal/toolprovision"
)

type toolProvisionStatus struct {
	Name        string `json:"name"`
	Installed   bool   `json:"installed"`
	Path        string `json:"path,omitempty"`
	Installable bool   `json:"installable"`
}

func installedFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// handleToolStatus reports whether optional external tools are present so the
// Web Studio can offer an explicit download instead of asking users to read
// install documentation.
func (s *Server) handleToolStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONStatus(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	root := ""
	if s != nil && s.runtime != nil {
		root = s.runtime.RuntimeHome()
	}
	nucleiPath := toolprovision.NucleiPath(root)
	nmapPath := toolprovision.NmapPath(root)
	tools := []toolProvisionStatus{
		{Name: "nuclei", Installed: installedFile(nucleiPath), Path: nucleiPath, Installable: true},
		{Name: "nmap", Installed: installedFile(nmapPath), Path: nmapPath, Installable: true},
	}
	missing := make([]string, 0, len(tools))
	for _, tool := range tools {
		if !tool.Installed {
			missing = append(missing, tool.Name)
		}
	}
	writeJSON(w, map[string]any{"tools": tools, "missing": missing, "root": root})
}

// handleToolInstall downloads one optional tool after the operator confirms.
// The call is synchronous; the Web Studio shows a progress state while it runs.
func (s *Server) handleToolInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONStatus(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	var request struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&request); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}
	name := strings.ToLower(strings.TrimSpace(request.Name))
	root := ""
	if s != nil && s.runtime != nil {
		root = s.runtime.RuntimeHome()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	var (
		path string
		err  error
	)
	switch name {
	case "nuclei":
		path, err = toolprovision.EnsureNuclei(ctx, root, "")
	case "nmap":
		path, err = toolprovision.EnsureNmap(ctx, root)
	default:
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "unsupported tool: " + name})
		return
	}
	if err != nil {
		writeJSONStatus(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "name": name})
		return
	}
	writeJSON(w, map[string]any{"name": name, "installed": true, "path": path})
}
