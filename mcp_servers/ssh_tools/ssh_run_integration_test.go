package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/FyMatt/GoFlow-Agent/internal/executiontarget"
)

func buildFakeSSHClient(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "fakessh")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	command := exec.Command("go", "build", "-o", binary, "./testdata/fakessh")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("build fake ssh client: %v\n%s", err, output)
	}
	return binary
}

func seedSSHTarget(t *testing.T, dataRoot string) executiontarget.Target {
	t.Helper()
	digest := sha256.Sum256([]byte("fixture-host-key"))
	fingerprint := "SHA256:" + base64.RawStdEncoding.EncodeToString(digest[:])
	secretPath := filepath.Join(dataRoot, "secrets", "targets", "local-switch", "private_key")
	if err := os.MkdirAll(filepath.Dir(secretPath), 0o700); err != nil {
		t.Fatal(err)
	}
	key := "-----BEGIN OPENSSH PRIVATE KEY-----\nfixture\n-----END OPENSSH PRIVATE KEY-----\n"
	if err := os.WriteFile(secretPath, []byte(key), 0o600); err != nil {
		t.Fatal(err)
	}
	store := executiontarget.NewStore(dataRoot)
	target, err := store.Put(executiontarget.Target{
		Kind:            executiontarget.KindSSH,
		ID:              "local-switch",
		DisplayName:     "Lab switch",
		Host:            "127.0.0.1",
		Port:            2222,
		User:            "netops",
		CredentialRef:   "secret://targets/local-switch/private_key",
		HostKeySHA256:   fingerprint,
		AllowedCommands: []string{"show vlan brief", "show running-config", "tail -n 20 /var/log/app.log"},
		Enabled:         true,
	})
	if err != nil {
		t.Fatalf("save target: %v", err)
	}
	return target
}

func TestSSHRunCommandUsesSavedTargetAndAllowlist(t *testing.T) {
	fakeSSH := buildFakeSSHClient(t)
	t.Setenv("GOFLOW_SSH_CMD", fakeSSH)
	dataRoot := t.TempDir()
	t.Setenv("GOFLOW_DATA_ROOT", dataRoot)
	target := seedSSHTarget(t, dataRoot)

	ctx := withHostKeyCache(context.Background())
	cachedPinnedHostKey(ctx, target, "127.0.0.1:2222 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFIXTURE\n")

	payload, err := runTool(ctx, toolInput{TargetID: "local-switch", Command: "show vlan brief", TimeoutSeconds: 5})
	if err != nil {
		t.Fatalf("runTool: %v", err)
	}
	if payload["status"] != "ok" || payload["exit_code"] != 0 {
		t.Fatalf("expected ok command, got %#v", payload)
	}
	stdout, _ := payload["stdout"].(string)
	if !strings.Contains(stdout, "VLAN") || !strings.Contains(stdout, "USERS") {
		t.Fatalf("expected device VLAN output, got %q", stdout)
	}
	if payload["host_key_sha256"] != target.HostKeySHA256 {
		t.Fatalf("target fingerprint should be reported, got %#v", payload)
	}
}

func TestSSHRunCommandRejectsCommandOutsideAllowlist(t *testing.T) {
	fakeSSH := buildFakeSSHClient(t)
	t.Setenv("GOFLOW_SSH_CMD", fakeSSH)
	dataRoot := t.TempDir()
	t.Setenv("GOFLOW_DATA_ROOT", dataRoot)
	target := seedSSHTarget(t, dataRoot)

	ctx := withHostKeyCache(context.Background())
	cachedPinnedHostKey(ctx, target, "127.0.0.1:2222 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFIXTURE\n")

	if _, err := runTool(ctx, toolInput{TargetID: "local-switch", Command: "rm -rf /", TimeoutSeconds: 5}); err == nil || !strings.Contains(err.Error(), "allowlist") {
		t.Fatalf("expected allowlist rejection, got %v", err)
	}
}

func TestSSHRunCommandRequiresEnabledSavedTarget(t *testing.T) {
	t.Setenv("GOFLOW_DATA_ROOT", t.TempDir())
	if _, err := runTool(context.Background(), toolInput{TargetID: "missing-target", Command: "show vlan brief"}); err == nil {
		t.Fatal("missing target must fail")
	}
}

func TestSSHRunCommandSavesWorkspaceOutput(t *testing.T) {
	fakeSSH := buildFakeSSHClient(t)
	t.Setenv("GOFLOW_SSH_CMD", fakeSSH)
	dataRoot := t.TempDir()
	t.Setenv("GOFLOW_DATA_ROOT", dataRoot)
	workspace := t.TempDir()
	t.Setenv("GOFLOW_WORKSPACE_ROOT", workspace)
	target := seedSSHTarget(t, dataRoot)

	ctx := withHostKeyCache(context.Background())
	cachedPinnedHostKey(ctx, target, "127.0.0.1:2222 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFIXTURE\n")

	payload, err := runTool(ctx, toolInput{TargetID: "local-switch", Command: "show vlan brief", SavePath: "logs/switch-vlan.log", TimeoutSeconds: 5})
	if err != nil {
		t.Fatalf("runTool: %v", err)
	}
	if payload["saved_path"] != "logs/switch-vlan.log" {
		t.Fatalf("unexpected saved_path: %#v", payload["saved_path"])
	}
	data, err := os.ReadFile(filepath.Join(workspace, "logs", "switch-vlan.log"))
	if err != nil {
		t.Fatalf("saved output missing: %v", err)
	}
	if !strings.Contains(string(data), "USERS") || !strings.Contains(string(data), "Gi0/1") {
		t.Fatalf("saved output should contain full VLAN table, got %q", data)
	}
	if _, err := runTool(ctx, toolInput{TargetID: "local-switch", Command: "show vlan brief", SavePath: "../escape.log", TimeoutSeconds: 5}); err == nil || !strings.Contains(err.Error(), "workspace") {
		t.Fatalf("save_path traversal must be rejected, got %v", err)
	}
}
