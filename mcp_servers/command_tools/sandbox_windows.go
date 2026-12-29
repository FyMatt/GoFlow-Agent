//go:build windows

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// sandboxCommand wraps a command through the GoFlow native launcher when the
// runtime provisioned a task AppContainer boundary for this workspace.
func sandboxCommand(executable string, args []string, cwd string) (*exec.Cmd, func(), error) {
	if unrestrictedMode {
		return nil, func() {}, nil
	}
	settings := sandboxSettings()
	if settings == nil {
		return nil, func() {}, nil
	}
	readOnly := splitRoots(os.Getenv("GOFLOW_TASK_SANDBOX_READONLY_ROOTS"))
	roots := append([]string{filepath.Dir(executable)}, readOnly...)
	spec := map[string]any{
		"app_container_sid": settings.sid,
		"writable_root":     settings.writable,
		"executable_roots":  roots,
		"command":           executable,
		"args":              args,
		"workdir":           cwd,
	}
	data, err := json.Marshal(spec)
	if err != nil {
		return nil, func() {}, fmt.Errorf("encode sandbox spec: %w", err)
	}
	specFile, err := os.CreateTemp("", "goflow-sandbox-*.json")
	if err != nil {
		return nil, func() {}, fmt.Errorf("create sandbox spec: %w", err)
	}
	specPath := specFile.Name()
	if _, err := specFile.Write(data); err != nil {
		_ = specFile.Close()
		_ = os.Remove(specPath)
		return nil, func() {}, fmt.Errorf("write sandbox spec: %w", err)
	}
	if err := specFile.Close(); err != nil {
		_ = os.Remove(specPath)
		return nil, func() {}, fmt.Errorf("close sandbox spec: %w", err)
	}
	cmd := exec.Command(settings.launcher, "--internal-native-sandbox-spec", specPath)
	cmd.Dir = cwd
	cmd.Env = os.Environ()
	cleanup := func() { _ = os.Remove(specPath) }
	return cmd, cleanup, nil
}

type sandboxConfig struct {
	sid      string
	writable string
	launcher string
}

func sandboxSettings() *sandboxConfig {
	sid := strings.TrimSpace(os.Getenv("GOFLOW_TASK_SANDBOX_SID"))
	writable := strings.TrimSpace(os.Getenv("GOFLOW_TASK_SANDBOX_WRITABLE_ROOT"))
	launcher := strings.TrimSpace(os.Getenv("GOFLOW_TASK_SANDBOX_LAUNCHER"))
	if sid == "" || writable == "" || launcher == "" {
		return nil
	}
	return &sandboxConfig{sid: sid, writable: writable, launcher: launcher}
}

func splitRoots(value string) []string {
	parts := strings.Split(value, ";")
	roots := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			roots = append(roots, trimmed)
		}
	}
	return roots
}
