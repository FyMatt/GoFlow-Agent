package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestValidateURLEnforcesScopeAndAllowlist(t *testing.T) {
	if _, err := validateURL("http://127.0.0.1:5000/", []string{"127.0.0.1"}, false); err == nil || !strings.Contains(err.Error(), "authorized_scope") {
		t.Fatalf("missing authorization must be rejected: %v", err)
	}
	if _, err := validateURL("http://example.com/", []string{"127.0.0.1"}, true); err == nil || !strings.Contains(err.Error(), "allowed_hosts") {
		t.Fatalf("host outside allowlist must be rejected: %v", err)
	}
	if _, err := validateURL("ftp://example.com/", []string{"example.com"}, true); err == nil {
		t.Fatal("non-http scheme must be rejected")
	}
	if _, err := validateURL("http://127.0.0.1:5000/", []string{"127.0.0.1"}, true); err != nil {
		t.Fatalf("valid target rejected: %v", err)
	}
}

func TestValidateHostRejectsInjection(t *testing.T) {
	if _, err := validateHost("127.0.0.1; rm -rf /", []string{"127.0.0.1"}, true); err == nil {
		t.Fatal("host with shell metacharacters must be rejected")
	}
	if _, err := validateHost("10.0.0.9", []string{"127.0.0.1"}, true); err == nil {
		t.Fatal("host outside allowlist must be rejected")
	}
}

func TestParseNucleiJSONLSortsAndNormalizes(t *testing.T) {
	output := []byte(`{"template-id":"missing-csp","info":{"name":"Missing CSP","severity":"medium","classification":{"cwe-id":["CWE-693"],"cvss-score":5.3}},"matched-at":"http://127.0.0.1:5000/"}
{"template-id":"exposed-admin","info":{"name":"Exposed Admin","severity":"high","classification":{"cwe-id":["CWE-306"],"cvss-score":7.5}},"matched-at":"http://127.0.0.1:5000/admin","matcher-name":"status"}
not-json
`)
	findings := parseNucleiJSONL(output, 10)
	if len(findings) != 2 {
		t.Fatalf("expected 2 findings, got %d", len(findings))
	}
	if findings[0].Template != "exposed-admin" || findings[0].Severity != "high" {
		t.Fatalf("findings must sort by severity: %#v", findings)
	}
	if findings[0].CWE[0] != "CWE-306" || findings[0].CVSSScore != 7.5 {
		t.Fatalf("finding classification missing: %#v", findings[0])
	}
}

func TestParseNmapGreppable(t *testing.T) {
	output := []byte("Host: 127.0.0.1 (localhost)\tPorts: 5000/open/tcp//http///\tIgnored State: closed (999)\nHost: 127.0.0.1 (localhost)\tPorts: 22/closed/tcp//ssh///\n")
	ports := parseNmapGreppable(output)
	if len(ports) != 1 || ports[0]["port"] != "5000" || ports[0]["service"] != "http" {
		t.Fatalf("unexpected ports: %#v", ports)
	}
}

func TestNormalizeSeverityAndClamp(t *testing.T) {
	if got := normalizeSeverity(nil); len(got) != 4 {
		t.Fatalf("default severity set unexpected: %#v", got)
	}
	if got := normalizeSeverity([]string{"HIGH", "bogus"}); len(got) != 1 || got[0] != "high" {
		t.Fatalf("unexpected severity normalization: %#v", got)
	}
	if clamp(0, 1, 50, 10) != 10 || clamp(99, 1, 50, 10) != 50 || clamp(5, 1, 50, 10) != 5 {
		t.Fatal("clamp behaves unexpectedly")
	}
}

func TestToolInventoryReflectsOverrides(t *testing.T) {
	t.Setenv("GOFLOW_EXTERNAL_TOOLS", "nuclei=C:\\fake\\nuclei.exe")
	overrides := externalToolOverrides()
	if overrides["nuclei"] != `C:\fake\nuclei.exe` {
		t.Fatalf("override not parsed: %#v", overrides)
	}
}

func TestHandleRejectsUnknownTool(t *testing.T) {
	if _, err := handle(t.Context(), "nope", json.RawMessage(`{}`)); err == nil {
		t.Fatal("unknown tool must fail")
	}
}

func TestBundledToolDiscoveryFindsInstallDirTools(t *testing.T) {
	root := t.TempDir()
	toolsDir := filepath.Join(root, "tools", "nuclei")
	if err := os.MkdirAll(toolsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(toolsDir, "nuclei.exe")
	if runtime.GOOS != "windows" {
		binary = filepath.Join(toolsDir, "nuclei")
	}
	if err := os.WriteFile(binary, []byte("fake"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	got := bundledToolPath("nuclei")
	if got != binary {
		t.Fatalf("expected bundled tool %q, got %q", binary, got)
	}
}

func TestBundledToolDiscoveryPrefersOverride(t *testing.T) {
	override := filepath.Join(t.TempDir(), "custom-nuclei")
	if got := resolveToolPath("nuclei", map[string]string{"nuclei": override}); got != override {
		t.Fatalf("override must win, got %q", got)
	}
}

func TestNucleiProfiles(t *testing.T) {
	if normalizeNucleiProfile("") != "quick" || normalizeNucleiProfile("DEEP") != "deep" || normalizeNucleiProfile("bogus") != "quick" {
		t.Fatal("profile normalization is incorrect")
	}
	if floor, fallback := nucleiRateProfile("deep"); floor != 20 || fallback != 50 {
		t.Fatalf("unexpected deep rate profile: %d/%d", floor, fallback)
	}
	if nucleiBudgetSeconds("quick", 60) >= nucleiBudgetSeconds("deep", 60) {
		t.Fatal("deep profile must get a larger time budget")
	}
}

func TestNucleiProfileTargetsSelectsTemplateScope(t *testing.T) {
	root := t.TempDir()
	misconfig := filepath.Join(root, "http", "misconfiguration")
	exposures := filepath.Join(root, "http", "exposures")
	for _, dir := range []string{misconfig, exposures} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	curated := filepath.Join(misconfig, "http-missing-security-headers.yaml")
	if err := os.WriteFile(curated, []byte("id: test"), 0o600); err != nil {
		t.Fatal(err)
	}
	quick := nucleiProfileTargets(root, "quick")
	if len(quick) != 1 || quick[0] != curated {
		t.Fatalf("quick profile should use curated files, got %#v", quick)
	}
	standard := nucleiProfileTargets(root, "standard")
	if len(standard) != 1 || standard[0] != misconfig {
		t.Fatalf("standard profile should use misconfiguration dir, got %#v", standard)
	}
	deep := nucleiProfileTargets(root, "deep")
	if len(deep) != 2 {
		t.Fatalf("deep profile should include both dirs, got %#v", deep)
	}
}

func TestExternalToolEnvRedirectsTempIntoWorkspace(t *testing.T) {
	workspace := t.TempDir()
	t.Setenv("GOFLOW_WORKSPACE_ROOT", workspace)
	env := externalToolEnv()
	want := filepath.Join(workspace, ".goflow-tmp", "external-tools")
	found := false
	for _, entry := range env {
		if strings.HasPrefix(entry, "TEMP=") && strings.TrimPrefix(entry, "TEMP=") == want {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected TEMP=%s in external tool env", want)
	}
}
