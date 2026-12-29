package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestEngine(t *testing.T) (*auditEngine, string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("GOFLOW_WORKSPACE_ROOT", root)
	t.Setenv("GOFLOW_CONFIG_PATH", filepath.Join(root, "missing-config.yaml"))
	return newAuditEngine(root), root
}

func TestMatchRulesReturnsEvidence(t *testing.T) {
	engine, root := newTestEngine(t)
	logPath := filepath.Join(root, "app.log")
	lines := []string{
		"2026-11-20 10:00:00 INFO login ok user=alice",
		"2026-11-20 10:00:05 WARN failed password for root from 203.0.113.9",
		"2026-11-20 10:00:09 ERROR sudo: alice : TTY=pts/0 ; COMMAND=/bin/bash",
	}
	if err := os.WriteFile(logPath, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tail, err := engine.readTail(logPath, 10)
	if err != nil || len(tail) != 3 {
		t.Fatalf("readTail: %v %#v", err, tail)
	}
	matches, err := engine.matchRules(tail, []rule{
		{Name: "failed-login", Pattern: `failed password`, Severity: "warning"},
		{Name: "privilege", Pattern: `COMMAND=/bin/`, Severity: "critical"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 2 || matches[0].Line != 2 || matches[1].Severity != "critical" {
		t.Fatalf("unexpected matches: %#v", matches)
	}
}

func TestEmitAlertStoresRecord(t *testing.T) {
	engine, _ := newTestEngine(t)
	result, err := engine.emitAlert("critical", "疑似暴力破解", "来源 203.0.113.9 连续失败", "app.log", []string{"app.log:2"})
	if err != nil {
		t.Fatal(err)
	}
	if result["stored"] != true || result["alert_id"] == "" {
		t.Fatalf("alert was not stored: %#v", result)
	}
	if result["email"] != "not_configured" {
		t.Fatalf("unexpected email status: %#v", result)
	}
	alerts, err := engine.listAlerts(10)
	if err != nil || len(alerts) != 1 {
		t.Fatalf("listAlerts: %v %#v", err, alerts)
	}
	if alerts[0]["severity"] != "critical" {
		t.Fatalf("unexpected alert record: %#v", alerts[0])
	}
}

func TestResolveLogPathRejectsOutsideWorkspace(t *testing.T) {
	engine, _ := newTestEngine(t)
	if _, err := engine.resolveLogPath(`C:\Windows\System32\config\SAM`); err == nil || !strings.Contains(err.Error(), "inside the workspace") {
		t.Fatalf("expected workspace rejection, got %v", err)
	}
	if _, err := engine.resolveLogPath(""); err == nil {
		t.Fatal("empty path must be rejected")
	}
}

func TestHandleToolsOverJSON(t *testing.T) {
	engine, root := newTestEngine(t)
	if err := os.WriteFile(filepath.Join(root, "auth.log"), []byte("user=bob action=login\nerror: token expired\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	content, err := engine.handle(context.Background(), "audit_match_rules", json.RawMessage(`{"path":"auth.log","rules":[{"name":"token","pattern":"token expired","severity":"warning"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, `"rule":"token"`) {
		t.Fatalf("unexpected match payload: %s", content)
	}
	content, err = engine.handle(context.Background(), "audit_emit_alert", json.RawMessage(`{"severity":"warning","title":"令牌过期","summary":"发现 token expired","source":"auth.log"}`))
	if err != nil || !strings.Contains(content, `"stored":true`) {
		t.Fatalf("emit_alert failed: %v %s", err, content)
	}
}

func TestEmitAlertDeduplicatesRepeatedFindings(t *testing.T) {
	engine, _ := newTestEngine(t)
	first, err := engine.emitAlert("critical", "暴力破解", "来自 203.0.113.9", "app.log", []string{"app.log:2"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := engine.emitAlert("critical", "暴力破解", "来自 203.0.113.9", "app.log", []string{"app.log:2"})
	if err != nil {
		t.Fatal(err)
	}
	if first["alert_id"] != second["alert_id"] {
		t.Fatalf("duplicate alert must reuse alert id: %#v vs %#v", first, second)
	}
	if second["deduplicated"] != true || second["occurrences"] != 2 {
		t.Fatalf("expected deduplicated occurrence tracking, got %#v", second)
	}
	alerts, err := engine.listAlerts(10)
	if err != nil || len(alerts) != 1 {
		t.Fatalf("expected one stored alert, got %d (%v)", len(alerts), err)
	}
}

func TestEmitAlertEscalatesAtThreshold(t *testing.T) {
	t.Setenv("GOFLOW_ALERT_ESCALATE_COUNT", "2")
	engine, _ := newTestEngine(t)
	if _, err := engine.emitAlert("warning", "重复失败", "连续失败登录", "auth.log", nil); err != nil {
		t.Fatal(err)
	}
	second, err := engine.emitAlert("warning", "重复失败", "连续失败登录", "auth.log", nil)
	if err != nil {
		t.Fatal(err)
	}
	if second["escalated"] != true || second["occurrences"] != 2 {
		t.Fatalf("expected escalation at threshold, got %#v", second)
	}
}

func TestEmitAlertDedupeWindowCanBeDisabled(t *testing.T) {
	t.Setenv("GOFLOW_ALERT_DEDUPE_SECONDS", "0")
	engine, _ := newTestEngine(t)
	first, _ := engine.emitAlert("info", "观察", "同一事件", "app.log", nil)
	second, _ := engine.emitAlert("info", "观察", "同一事件", "app.log", nil)
	if first["alert_id"] == second["alert_id"] {
		t.Fatalf("dedupe disabled must create separate alerts: %#v", second)
	}
}

func TestEmitAlertDifferentFingerprintStaysSeparate(t *testing.T) {
	engine, _ := newTestEngine(t)
	one, _ := engine.emitAlert("warning", "规则 A", "命中 A", "app.log", nil)
	two, _ := engine.emitAlert("warning", "规则 B", "命中 B", "app.log", nil)
	if one["alert_id"] == two["alert_id"] {
		t.Fatal("different findings must not be merged")
	}
}

func TestBundledRuleSetLoadsAndMatches(t *testing.T) {
	engine, root := newTestEngine(t)
	rulesDir := filepath.Join(root, "configs", "log_rules")
	if err := os.MkdirAll(rulesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rules := `rules:
  - name: failed-password
    pattern: '(?i)failed password'
    severity: warning
    description: 失败密码
    cwe: CWE-307
`
	if err := os.WriteFile(filepath.Join(rulesDir, "baseline.yaml"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "auth.log"), []byte("ok\nfailed password for root\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	listed, err := engine.handle(context.Background(), "audit_list_rules", json.RawMessage(`{}`))
	if err != nil || !strings.Contains(listed, "baseline") || !strings.Contains(listed, "CWE-307") {
		t.Fatalf("list rules failed: %v %s", err, listed)
	}
	matched, err := engine.handle(context.Background(), "audit_match_rules", json.RawMessage(`{"path":"auth.log","rule_set":"baseline"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(matched, `"rule_set":"baseline"`) || !strings.Contains(matched, `"rule":"failed-password"`) {
		t.Fatalf("unexpected match payload: %s", matched)
	}
}

func TestMatchRulesRequiresRulesOrRuleSet(t *testing.T) {
	engine, root := newTestEngine(t)
	if err := os.WriteFile(filepath.Join(root, "auth.log"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.handle(context.Background(), "audit_match_rules", json.RawMessage(`{"path":"auth.log"}`)); err == nil {
		t.Fatal("match without rules or rule_set must fail")
	}
}

func TestLoadRuleSetRejectsPathTraversal(t *testing.T) {
	engine, _ := newTestEngine(t)
	if _, _, err := engine.loadRuleSet("../etc/passwd"); err == nil {
		t.Fatal("traversal rule_set must be rejected")
	}
}

func TestAnalyzeBehaviorFlagsRepeatedSource(t *testing.T) {
	engine, root := newTestEngine(t)
	rulesDir := filepath.Join(root, "configs", "log_rules")
	if err := os.MkdirAll(rulesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rules := `rules:
  - name: failed-password
    pattern: '(?i)failed password'
    severity: warning
    cwe: CWE-307
`
	if err := os.WriteFile(filepath.Join(rulesDir, "security-baseline.yaml"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	lines := "2026-11-20T10:00:05Z WARN failed password for root from 203.0.113.9 port 51234\n" +
		"2026-11-20T10:00:06Z WARN failed password for admin from 203.0.113.9 port 51235\n"
	if err := os.WriteFile(filepath.Join(root, "auth.log"), []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	payload, err := engine.handle(context.Background(), "audit_analyze_behavior", json.RawMessage(`{"path":"auth.log","threshold":2}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload, `"source":"203.0.113.9"`) || !strings.Contains(payload, `"suspicious_sources":["203.0.113.9"]`) {
		t.Fatalf("expected repeated source to be suspicious: %s", payload)
	}
	if !strings.Contains(payload, `"count":2`) {
		t.Fatalf("expected two matches for the source: %s", payload)
	}
}

func TestAnalyzeBehaviorSeparatesDifferentSources(t *testing.T) {
	engine, root := newTestEngine(t)
	rulesDir := filepath.Join(root, "configs", "log_rules")
	if err := os.MkdirAll(rulesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rules := `rules:
  - name: failed-password
    pattern: '(?i)failed password'
    severity: warning
`
	if err := os.WriteFile(filepath.Join(rulesDir, "security-baseline.yaml"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	lines := "failed password for root from 198.51.100.7\n" +
		"failed password for root from 198.51.100.8\n"
	if err := os.WriteFile(filepath.Join(root, "auth.log"), []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	payload, err := engine.handle(context.Background(), "audit_analyze_behavior", json.RawMessage(`{"path":"auth.log","threshold":2}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload, `"suspicious_sources":[]`) {
		t.Fatalf("single hits from different sources must not be flagged: %s", payload)
	}
}
