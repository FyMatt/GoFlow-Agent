//go:build windows

package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/FyMatt/GoFlow-Agent/internal/config"
	"github.com/FyMatt/GoFlow-Agent/internal/nativesandbox"
	"github.com/FyMatt/GoFlow-Agent/pkg/schema"
)

// prepareTaskSandboxEnv provisions one AppContainer boundary for the task
// workspace and returns the environment that makes command_tools launch child
// commands through the sandboxed launcher.
func prepareTaskSandboxEnv(name string, server config.MCPServerRef, scope schema.TaskWorkspaceScope) ([]string, func() error, error) {
	if strings.TrimSpace(name) != "command_tools" || strings.TrimSpace(scope.Workspace) == "" {
		return nil, nil, nil
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("GOFLOW_ALLOW_UNSANDBOXED_EXEC")), "1") {
		return nil, nil, nil
	}
	if strings.EqualFold(strings.TrimSpace(server.Isolation), "none") {
		return nil, nil, nil
	}
	readOnly := make([]string, 0, 2)
	if strings.TrimSpace(scope.Input) != "" {
		readOnly = append(readOnly, scope.Input)
	}
	if strings.TrimSpace(scope.Dependencies) != "" {
		readOnly = append(readOnly, scope.Dependencies)
	}
	boundary, err := nativesandbox.PrepareWindowsTaskBoundary(nativesandbox.WindowsTaskBoundarySpec{
		TaskID:        "mcp-" + server.Name + "-" + filepath.Base(scope.Workspace),
		ReadOnlyRoots: readOnly,
		WritableRoot:  scope.Workspace,
	})
	if err != nil {
		writeSandboxDiag("prepare failed: " + err.Error())
		return nil, nil, fmt.Errorf("prepare command sandbox boundary: %w", err)
	}
	launcher, err := os.Executable()
	if err != nil {
		_ = boundary.Close()
		return nil, nil, fmt.Errorf("resolve sandbox launcher: %w", err)
	}
	tempDir := filepath.Join(scope.Workspace, ".goflow-tmp")
	if err := os.MkdirAll(tempDir, 0o700); err != nil {
		_ = boundary.Close()
		return nil, nil, fmt.Errorf("prepare sandbox temp directory: %w", err)
	}
	env := []string{
		fmt.Sprintf("GOFLOW_TASK_SANDBOX_SID=%s", boundary.Profile.SID.String()),
		fmt.Sprintf("GOFLOW_TASK_SANDBOX_WRITABLE_ROOT=%s", scope.Workspace),
		fmt.Sprintf("GOFLOW_TASK_SANDBOX_READONLY_ROOTS=%s", strings.Join(readOnly, ";")),
		fmt.Sprintf("GOFLOW_TASK_SANDBOX_LAUNCHER=%s", launcher),
		fmt.Sprintf("TEMP=%s", tempDir),
		fmt.Sprintf("TMP=%s", tempDir),
		fmt.Sprintf("TMPDIR=%s", tempDir),
	}
	writeSandboxDiag("prepared sid=" + boundary.Profile.SID.String() + " writable=" + scope.Workspace)
	return env, boundary.Close, nil
}

func writeSandboxDiag(line string) {
	path := filepath.Join(os.TempDir(), "goflow-mcp-sandbox.log")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_, _ = file.WriteString(line + "\n")
	_ = file.Close()
}
