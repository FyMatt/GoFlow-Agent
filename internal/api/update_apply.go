package api

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/FyMatt/GoFlow-Agent/internal/selfupdate"
	"github.com/FyMatt/GoFlow-Agent/internal/version"
)

// SetUpdateRestart connects the settings-page updater with the desktop/server
// lifecycle. cancel must stop the HTTP server, WebView2 window and runtime so
// the detached helper can replace the installation and launch the new build.
func (s *Server) SetUpdateRestart(cancel context.CancelFunc, args []string) {
	if s == nil {
		return
	}
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	s.updateRestart = cancel
	s.updateArgs = append([]string(nil), args...)
}

func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, selfupdate.ReadStatus(version.Version))
}

func (s *Server) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if updateChecksDisabled() {
		state := selfupdate.State{Phase: "failed", CurrentVersion: version.Version, Message: updateChecksDisabledReason()}
		_ = selfupdate.WriteStatus(state)
		writeJSONStatus(w, http.StatusForbidden, state)
		return
	}
	s.updateMu.Lock()
	if s.updateBusy {
		s.updateMu.Unlock()
		writeJSONStatus(w, http.StatusConflict, selfupdate.ReadStatus(version.Version))
		return
	}
	restart := s.updateRestart
	args := append([]string(nil), s.updateArgs...)
	if restart == nil {
		s.updateMu.Unlock()
		writeJSONStatus(w, http.StatusServiceUnavailable, selfupdate.State{Phase: "failed", CurrentVersion: version.Version, Message: "in-app updater is not attached to the desktop lifecycle", UpdatedAt: time.Now().UTC().Format(time.RFC3339)})
		return
	}
	s.updateBusy = true
	s.updateMu.Unlock()
	releaseBusy := true
	defer func() {
		if releaseBusy {
			s.updateMu.Lock()
			s.updateBusy = false
			s.updateMu.Unlock()
		}
	}()

	feed := updateReleaseFeedURL()
	check, err := fetchUpdateCheck(r.Context(), feed)
	if err != nil {
		state := selfupdate.State{Phase: "failed", CurrentVersion: version.Version, Message: "update check failed: " + err.Error()}
		_ = selfupdate.WriteStatus(state)
		writeJSONStatus(w, http.StatusBadGateway, state)
		return
	}
	if !check.UpdateAvailable {
		state := selfupdate.State{Phase: "up_to_date", CurrentVersion: check.CurrentVersion, TargetVersion: check.LatestVersion, Message: check.Message}
		_ = selfupdate.WriteStatus(state)
		writeJSONStatus(w, http.StatusConflict, state)
		return
	}
	summary := check.AssetSummary
	if !summary.HasCurrentPlatform || summary.MatchingArchive == "" || !summary.HasChecksums {
		state := selfupdate.State{Phase: "failed", CurrentVersion: check.CurrentVersion, TargetVersion: check.LatestVersion, Message: "release is missing the current platform archive or SHA256SUMS"}
		_ = selfupdate.WriteStatus(state)
		writeJSONStatus(w, http.StatusConflict, state)
		return
	}
	var archiveURL, checksumsURL string
	var archiveSize int64
	for _, asset := range check.Assets {
		switch asset.Name {
		case summary.MatchingArchive:
			archiveURL, archiveSize = asset.URL, asset.Size
		case "SHA256SUMS":
			checksumsURL = asset.URL
		}
	}
	executable, err := os.Executable()
	if err != nil {
		state := selfupdate.State{Phase: "failed", CurrentVersion: check.CurrentVersion, TargetVersion: check.LatestVersion, Message: "resolve executable: " + err.Error()}
		_ = selfupdate.WriteStatus(state)
		writeJSONStatus(w, http.StatusInternalServerError, state)
		return
	}
	runtimeHome := ""
	dataRoot := ""
	if s.runtime != nil {
		runtimeHome = s.runtime.RuntimeHome()
		dataRoot = s.runtime.DataRoot()
	}
	workingDir, _ := os.Getwd()
	opts := selfupdate.Options{
		CurrentVersion: check.CurrentVersion,
		TargetVersion:  strings.TrimSpace(check.LatestVersion),
		ArchiveName:    summary.MatchingArchive,
		ArchiveURL:     archiveURL,
		ChecksumsURL:   checksumsURL,
		ArchiveSize:    archiveSize,
		InstallRoot:    runtimeHome,
		DataRoot:       dataRoot,
		Executable:     executable,
		Arguments:      args,
		WorkingDir:     workingDir,
		ParentPID:      os.Getpid(),
	}
	if err := selfupdate.ValidateOptions(opts); err != nil {
		state := selfupdate.State{Phase: "failed", CurrentVersion: check.CurrentVersion, TargetVersion: check.LatestVersion, Message: err.Error()}
		_ = selfupdate.WriteStatus(state)
		writeJSONStatus(w, http.StatusConflict, state)
		return
	}
	initial := selfupdate.State{Phase: "downloading", CurrentVersion: check.CurrentVersion, TargetVersion: check.LatestVersion, ArchiveName: summary.MatchingArchive, TotalBytes: archiveSize, UpdatedAt: time.Now().UTC().Format(time.RFC3339)}
	_ = selfupdate.WriteStatus(initial)
	// From this point the helper owns final state transitions and restart.
	// Keep updateBusy set until the process actually stops so duplicate clicks
	// cannot launch a second installer.
	releaseBusy = false
	go func() {
		applyErr := selfupdate.Apply(context.Background(), opts, restart)
		if applyErr != nil {
			s.updateMu.Lock()
			s.updateBusy = false
			s.updateMu.Unlock()
		}
	}()
	writeJSONStatus(w, http.StatusAccepted, initial)
}
