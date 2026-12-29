package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/FyMatt/GoFlow-Agent/internal/agent"
)

type teamRunRoleState struct {
	Name    string `json:"name"`
	Agent   string `json:"agent"`
	Status  string `json:"status"`
	Summary string `json:"summary,omitempty"`
}

type teamRunSnapshot struct {
	ID               string               `json:"id"`
	Template         string               `json:"template"`
	Title            string               `json:"title,omitempty"`
	Request          string               `json:"request"`
	Status           string               `json:"status"`
	StartedAt        string               `json:"started_at"`
	CompletedAt      string               `json:"completed_at,omitempty"`
	Roles            []teamRunRoleState   `json:"roles"`
	Result           *agent.TeamRunResult `json:"result,omitempty"`
	Error            string               `json:"error,omitempty"`
	ApprovalRequired bool                 `json:"approval_required,omitempty"`
	PendingRole      string               `json:"pending_role,omitempty"`
	PermissionMode   string               `json:"permission_mode,omitempty"`
	ReasoningEffort  string               `json:"reasoning_effort,omitempty"`
}

type teamRunStore struct {
	mu        sync.Mutex
	runs      map[string]*teamRunSnapshot
	approvals map[string]chan bool
	path      string
}

func (s *Server) teamStore() *teamRunStore {
	s.teamRunMu.Lock()
	defer s.teamRunMu.Unlock()
	if s.teamRuns != nil {
		return s.teamRuns
	}
	store := &teamRunStore{runs: map[string]*teamRunSnapshot{}, approvals: map[string]chan bool{}}
	if s.runtime != nil {
		store.path = filepath.Join(s.runtime.RuntimeHome(), ".goflow", "team-runs.json")
		if data, err := os.ReadFile(store.path); err == nil {
			var items []*teamRunSnapshot
			if json.Unmarshal(data, &items) == nil {
				for _, item := range items {
					if item != nil {
						store.runs[item.ID] = item
					}
				}
			}
		}
	}
	s.teamRuns = store
	return store
}

func (s *teamRunStore) saveLocked() {
	if s == nil || s.path == "" {
		return
	}
	items := make([]*teamRunSnapshot, 0, len(s.runs))
	for _, item := range s.runs {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].StartedAt > items[j].StartedAt })
	if len(items) > 50 {
		items = items[:50]
	}
	data, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(s.path), 0o755)
	_ = os.WriteFile(s.path, data, 0o644)
}

func (s *Server) handleTeamRuns(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.writeTeamRuns(w, strings.TrimSpace(r.URL.Query().Get("id")))
	case http.MethodPost:
		s.startTeamRun(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) startTeamRun(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Template         string `json:"template"`
		Request          string `json:"request"`
		MaxRoles         int    `json:"max_roles"`
		ApprovalRequired bool   `json:"approval_required"`
		PermissionMode   string `json:"permission_mode"`
		ReasoningEffort  string `json:"reasoning_effort"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	plan, err := agent.BuildTeamRunPlanByName(input.Template)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if s.runtime == nil {
		http.Error(w, "runtime is not configured", http.StatusServiceUnavailable)
		return
	}
	id := fmt.Sprintf("team-%d", time.Now().UnixNano())
	controls := agent.RunControls{
		PermissionMode:  agent.NormalizeRunPermissionMode(input.PermissionMode),
		ReasoningEffort: agent.NormalizeRunReasoningEffort(input.ReasoningEffort),
	}
	snapshot := &teamRunSnapshot{ID: id, Template: plan.Template, Title: plan.Title, Request: input.Request, Status: "running", StartedAt: time.Now().UTC().Format(time.RFC3339), ApprovalRequired: input.ApprovalRequired, PermissionMode: controls.PermissionMode, ReasoningEffort: controls.ReasoningEffort}
	for _, role := range plan.Roles {
		snapshot.Roles = append(snapshot.Roles, teamRunRoleState{Name: role.Name, Agent: role.Agent, Status: "pending"})
	}
	store := s.teamStore()
	store.mu.Lock()
	store.runs[id] = snapshot
	approval := make(chan bool, 1)
	store.approvals[id] = approval
	store.saveLocked()
	store.mu.Unlock()
	go func() {
		options := agent.TeamRunOptions{MaxRoles: input.MaxRoles}
		if input.ApprovalRequired {
			options.Approve = func(ctx context.Context, task agent.TeamRoleTask) (bool, error) {
				store.mu.Lock()
				if current := store.runs[id]; current != nil {
					current.Status = "awaiting_approval"
					current.PendingRole = task.Name
				}
				store.saveLocked()
				store.mu.Unlock()
				select {
				case approved := <-approval:
					store.mu.Lock()
					if current := store.runs[id]; current != nil {
						current.Status = "running"
						current.PendingRole = ""
					}
					store.saveLocked()
					store.mu.Unlock()
					return approved, nil
				case <-ctx.Done():
					return false, ctx.Err()
				}
			}
		}
		runCtx := agent.WithRunControls(context.Background(), controls)
		result, runErr := agent.RunTeamPlanWithOptions(runCtx, plan, input.Request, s.runtime.TeamRoleRunner(), options)
		store.mu.Lock()
		defer store.mu.Unlock()
		current := store.runs[id]
		if current == nil {
			return
		}
		current.Result = &result
		current.CompletedAt = time.Now().UTC().Format(time.RFC3339)
		if runErr != nil {
			current.Status = "failed"
			current.Error = runErr.Error()
		} else {
			current.Status = result.Status
		}
		for i := range current.Roles {
			if i < len(result.Roles) {
				current.Roles[i].Status = result.Roles[i].Status
				current.Roles[i].Summary = result.Roles[i].Summary
			}
		}
		store.saveLocked()
	}()
	writeJSON(w, map[string]string{"team_run_id": id, "status": "running"})
}

func (s *Server) writeTeamRuns(w http.ResponseWriter, id string) {
	store := s.teamStore()
	store.mu.Lock()
	defer store.mu.Unlock()
	if id != "" {
		item, ok := store.runs[id]
		if !ok {
			http.Error(w, "team run not found", http.StatusNotFound)
			return
		}
		writeJSON(w, item)
		return
	}
	items := make([]*teamRunSnapshot, 0, len(store.runs))
	for _, item := range store.runs {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].StartedAt > items[j].StartedAt })
	writeJSON(w, map[string]any{"team_runs": items})
}

func (s *Server) handleTeamRunByID(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(strings.TrimRight(r.URL.Path, "/"), "/approve") {
		s.handleTeamRunApprove(w, r)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/team-runs/")
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(w, r)
		return
	}
	s.writeTeamRuns(w, id)
}

func (s *Server) handleTeamRunApprove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/team-runs/")
	id = strings.TrimSuffix(id, "/approve")
	store := s.teamStore()
	store.mu.Lock()
	ch := store.approvals[id]
	store.mu.Unlock()
	if ch == nil {
		http.Error(w, "team run is not awaiting approval", http.StatusConflict)
		return
	}
	select {
	case ch <- true:
	default:
	}
	writeJSON(w, map[string]string{"team_run_id": id, "status": "approved"})
}
