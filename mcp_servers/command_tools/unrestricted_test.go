package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestUnrestrictedModeAllowsOutsideWorkspaceShellsAndEnvironment(t *testing.T) {
	previous := unrestrictedMode
	unrestrictedMode = true
	t.Cleanup(func() { unrestrictedMode = previous })
	t.Setenv("GOFLOW_UNRESTRICTED_TEST_SECRET", "visible-to-unrestricted-command")

	workspace := t.TempDir()
	outside := t.TempDir()
	if got, err := resolveWorkspaceDirectory(outside, workspace); err != nil || !strings.EqualFold(filepath.Clean(got), filepath.Clean(outside)) {
		t.Fatalf("outside cwd rejected: got=%q err=%v", got, err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if resolved, err := resolveWorkspaceExecutable(executable, workspace); err != nil || strings.TrimSpace(resolved) == "" {
		t.Fatalf("outside executable rejected: %q %v", resolved, err)
	}
	env, _, err := commandEnvironment(nil)
	if err != nil {
		t.Fatal(err)
	}
	foundEnv := false
	for _, item := range env {
		if item == "GOFLOW_UNRESTRICTED_TEST_SECRET=visible-to-unrestricted-command" {
			foundEnv = true
		}
	}
	if !foundEnv {
		t.Fatal("unrestricted command environment was filtered")
	}

	program, args := "sh", []string{"-c", "echo unrestricted-ok"}
	if runtime.GOOS == "windows" {
		program, args = "cmd", []string{"/c", "echo unrestricted-ok"}
	}
	payload, err := runCommand(context.Background(), commandInput{Program: program, Args: args, CWD: outside, TimeoutSeconds: 15})
	if err != nil {
		t.Fatalf("unrestricted shell command failed: %v", err)
	}
	if stdout, _ := payload["stdout"].(string); !strings.Contains(stdout, "unrestricted-ok") {
		t.Fatalf("unexpected command output: %#v", payload)
	}
}
