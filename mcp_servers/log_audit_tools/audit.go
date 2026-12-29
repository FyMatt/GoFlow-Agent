package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/FyMatt/GoFlow-Agent/internal/config"
	"github.com/FyMatt/GoFlow-Agent/internal/notify"
)

// auditEngine reads logs, matches rules and stores alerts.
type auditEngine struct {
	root     string
	dataRoot string
	now      func() time.Time
}

type rule struct {
	Name     string `json:"name"`
	Pattern  string `json:"pattern"`
	Severity string `json:"severity"`
}

type match struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"`
	Line     int    `json:"line"`
	Text     string `json:"text"`
}

func newAuditEngine(root string) *auditEngine {
	return &auditEngine{root: root, dataRoot: config.ResolveDataRoot(root), now: time.Now}
}

func (e *auditEngine) alertsDir() string {
	return filepath.Join(e.dataRoot, "notifications", "alerts")
}

func (e *auditEngine) readTail(path string, lines int) ([]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open log file: %w", err)
	}
	defer file.Close()
	if lines <= 0 || lines > 20000 {
		lines = 500
	}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	buffer := make([]string, 0, 1024)
	for scanner.Scan() {
		buffer = append(buffer, scanner.Text())
		if len(buffer) > lines {
			buffer = buffer[1:]
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read log file: %w", err)
	}
	return buffer, nil
}

func (e *auditEngine) matchRules(lines []string, rules []rule) ([]match, error) {
	compiled := make([]struct {
		rule rule
		re   *regexp.Regexp
	}, 0, len(rules))
	for _, item := range rules {
		if strings.TrimSpace(item.Pattern) == "" {
			return nil, fmt.Errorf("rule %q has an empty pattern", item.Name)
		}
		re, err := regexp.Compile(item.Pattern)
		if err != nil {
			return nil, fmt.Errorf("rule %q pattern is invalid: %w", item.Name, err)
		}
		severity := strings.ToLower(strings.TrimSpace(item.Severity))
		switch severity {
		case "info", "warning", "error", "critical":
		default:
			severity = "warning"
		}
		compiled = append(compiled, struct {
			rule rule
			re   *regexp.Regexp
		}{rule: rule{Name: item.Name, Pattern: item.Pattern, Severity: severity}, re: re})
	}
	matches := make([]match, 0, 16)
	for index, line := range lines {
		for _, item := range compiled {
			if item.re.MatchString(line) {
				matches = append(matches, match{Rule: item.rule.Name, Severity: item.rule.Severity, Line: index + 1, Text: truncate(line, 500)})
				if len(matches) >= 500 {
					return matches, nil
				}
			}
		}
	}
	return matches, nil
}

func (e *auditEngine) readWindowsEvents(channel string, count int) ([]string, error) {
	if strings.TrimSpace(channel) == "" {
		channel = "Security"
	}
	if count <= 0 || count > 500 {
		count = 50
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "wevtutil", "qe", channel, fmt.Sprintf("/c:%d", count), "/rd:true", "/f:text")
	output, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("query Windows event channel %s: %w", channel, err)
	}
	lines := strings.Split(strings.ReplaceAll(string(output), "\r\n", "\n"), "\n")
	events := make([]string, 0, count)
	var current []string
	flush := func() {
		if len(current) > 0 {
			events = append(events, strings.Join(current, " "))
			current = current[:0]
		}
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			flush()
			continue
		}
		current = append(current, trimmed)
	}
	flush()
	return events, nil
}

func (e *auditEngine) emitAlert(severity, title, summary, source string, evidence []string) (map[string]any, error) {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "info", "warning", "error", "critical":
	default:
		return nil, fmt.Errorf("severity must be info, warning, error or critical")
	}
	title = strings.TrimSpace(title)
	summary = strings.TrimSpace(summary)
	if title == "" || summary == "" {
		return nil, fmt.Errorf("title and summary are required")
	}
	if len(title) > 256 || len(summary) > 8192 {
		return nil, fmt.Errorf("title or summary exceeds the allowed size")
	}
	if len(evidence) > 32 {
		return nil, fmt.Errorf("evidence_refs exceeds 32 entries")
	}
	severity = strings.ToLower(strings.TrimSpace(severity))
	fingerprint := alertFingerprint(severity, title, source, evidence)
	directory := e.alertsDir()
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, fmt.Errorf("create alert directory: %w", err)
	}
	if existing, occurrences := e.findRecentAlert(directory, fingerprint); existing != nil {
		existing["occurrences"] = occurrences + 1
		existing["last_seen"] = e.now().UTC().Format(time.RFC3339)
		threshold := alertEscalateCount()
		if occurrences+1 >= threshold {
			existing["escalated"] = true
		}
		alertID, _ := existing["alert_id"].(string)
		if alertID == "" {
			alertID = newAlertID()
		}
		if err := writeAlertFile(directory, alertID, existing); err != nil {
			return nil, err
		}
		result := map[string]any{
			"alert_id": alertID, "stored": true, "deduplicated": true,
			"occurrences": occurrences + 1, "escalated": existing["escalated"] == true,
			"email": "suppressed",
		}
		if existing["escalated"] == true {
			if sender := alertSender(e.dataRoot); sender != nil {
				body := fmt.Sprintf("severity: %s\nsource: %s\noccurrences: %d\n\n%s\n",
					severity, strings.TrimSpace(source), occurrences+1, summary)
				if err := sender.Send(context.Background(), "[ALERT][ESCALATED] "+title, body); err != nil {
					result["email"] = "failed"
					result["email_error"] = err.Error()
				} else {
					result["email"] = "sent"
				}
			}
		}
		return result, nil
	}
	alertID := newAlertID()
	now := e.now().UTC().Format(time.RFC3339)
	record := map[string]any{
		"alert_id":    alertID,
		"created_at":  now,
		"last_seen":   now,
		"severity":    severity,
		"title":       title,
		"summary":     summary,
		"source":      strings.TrimSpace(source),
		"evidence":    evidence,
		"fingerprint": fingerprint,
		"occurrences": 1,
		"escalated":   false,
	}
	if err := writeAlertFile(directory, alertID, record); err != nil {
		return nil, err
	}
	result := map[string]any{"alert_id": alertID, "stored": true, "occurrences": 1, "escalated": false, "email": "not_configured"}
	if sender := alertSender(e.dataRoot); sender != nil {
		body := fmt.Sprintf("severity: %s\nsource: %s\ncreated_at: %s\n\n%s\n",
			record["severity"], record["source"], record["created_at"], summary)
		if err := sender.Send(context.Background(), "[ALERT] "+title, body); err != nil {
			result["email"] = "failed"
			result["email_error"] = err.Error()
		} else {
			result["email"] = "sent"
		}
	}
	return result, nil
}

func alertFingerprint(severity, title, source string, evidence []string) string {
	parts := make([]string, 0, len(evidence)+3)
	parts = append(parts, severity, strings.TrimSpace(title), strings.TrimSpace(source))
	sorted := append([]string(nil), evidence...)
	sort.Strings(sorted)
	parts = append(parts, sorted...)
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func alertDedupeWindowSeconds() int {
	value := strings.TrimSpace(os.Getenv("GOFLOW_ALERT_DEDUPE_SECONDS"))
	if value == "" {
		return 900
	}
	seconds, err := strconv.Atoi(value)
	if err != nil || seconds < 0 {
		return 900
	}
	return seconds
}

func alertEscalateCount() int {
	value := strings.TrimSpace(os.Getenv("GOFLOW_ALERT_ESCALATE_COUNT"))
	if value == "" {
		return 3
	}
	count, err := strconv.Atoi(value)
	if err != nil || count < 2 {
		return 3
	}
	return count
}

// findRecentAlert returns the newest alert with a matching fingerprint inside
// the dedupe window, together with its occurrence count.
func (e *auditEngine) findRecentAlert(directory, fingerprint string) (map[string]any, int) {
	window := alertDedupeWindowSeconds()
	if window <= 0 {
		return nil, 0
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, 0
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json") {
			names = append(names, entry.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	cutoff := e.now().Add(-time.Duration(window) * time.Second)
	for index, name := range names {
		if index >= 200 {
			break
		}
		data, readErr := os.ReadFile(filepath.Join(directory, name))
		if readErr != nil {
			continue
		}
		var record map[string]any
		if json.Unmarshal(data, &record) != nil {
			continue
		}
		if record["fingerprint"] != fingerprint {
			continue
		}
		seenText, _ := record["last_seen"].(string)
		if seenText == "" {
			seenText, _ = record["created_at"].(string)
		}
		seen, parseErr := time.Parse(time.RFC3339, seenText)
		if parseErr != nil || seen.Before(cutoff) {
			continue
		}
		occurrences := 1
		switch value := record["occurrences"].(type) {
		case float64:
			occurrences = int(value)
		case int:
			occurrences = value
		}
		return record, occurrences
	}
	return nil, 0
}

func writeAlertFile(directory, alertID string, record map[string]any) error {
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(directory, alertID+".json"), append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("store alert: %w", err)
	}
	return nil
}

type behaviorGroup struct {
	Source     string   `json:"source"`
	Count      int      `json:"count"`
	Rules      []string `json:"rules"`
	Severities []string `json:"severities"`
	FirstLine  int      `json:"first_line"`
	LastLine   int      `json:"last_line"`
	Suspicious bool     `json:"suspicious"`
}

// analyzeBehavior aggregates rule matches by the requesting source so operators
// can spot brute-force or scanning patterns instead of reading isolated hits.
func (e *auditEngine) analyzeBehavior(lines []string, rules []rule, sourcePattern string, threshold int) (map[string]any, error) {
	matches, err := e.matchRules(lines, rules)
	if err != nil {
		return nil, err
	}
	pattern := strings.TrimSpace(sourcePattern)
	if pattern == "" {
		pattern = `(?i)(?:from|src\s*[=:]\s*|source\s*[=:]\s*)\s*([0-9a-fA-F:.]+)`
	}
	sourceRE, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("source_pattern is invalid: %w", err)
	}
	if threshold < 1 {
		threshold = 3
	}
	groups := map[string]*behaviorGroup{}
	for _, item := range matches {
		source := "unknown"
		if capture := sourceRE.FindStringSubmatch(lines[item.Line-1]); len(capture) > 1 && strings.TrimSpace(capture[1]) != "" {
			source = strings.TrimSpace(capture[1])
		}
		group, ok := groups[source]
		if !ok {
			group = &behaviorGroup{Source: source, FirstLine: item.Line}
			groups[source] = group
		}
		group.Count++
		group.LastLine = item.Line
		if !containsString(group.Rules, item.Rule) {
			group.Rules = append(group.Rules, item.Rule)
		}
		if !containsString(group.Severities, item.Severity) {
			group.Severities = append(group.Severities, item.Severity)
		}
	}
	resultGroups := make([]behaviorGroup, 0, len(groups))
	suspicious := make([]string, 0, 2)
	for _, group := range groups {
		group.Suspicious = group.Count >= threshold
		if group.Suspicious {
			suspicious = append(suspicious, group.Source)
		}
		resultGroups = append(resultGroups, *group)
	}
	sort.Slice(resultGroups, func(i, j int) bool {
		if resultGroups[i].Count != resultGroups[j].Count {
			return resultGroups[i].Count > resultGroups[j].Count
		}
		return resultGroups[i].Source < resultGroups[j].Source
	})
	sort.Strings(suspicious)
	return map[string]any{
		"analyzed_lines":     len(lines),
		"total_matches":      len(matches),
		"threshold":          threshold,
		"groups":             resultGroups,
		"suspicious_sources": suspicious,
	}, nil
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func (e *auditEngine) listAlerts(limit int) ([]map[string]any, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	entries, err := os.ReadDir(e.alertsDir())
	if err != nil {
		if os.IsNotExist(err) {
			return []map[string]any{}, nil
		}
		return nil, fmt.Errorf("list alerts: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json") {
			names = append(names, entry.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	if len(names) > limit {
		names = names[:limit]
	}
	alerts := make([]map[string]any, 0, len(names))
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(e.alertsDir(), name))
		if err != nil {
			continue
		}
		var record map[string]any
		if json.Unmarshal(data, &record) == nil {
			alerts = append(alerts, record)
		}
	}
	return alerts, nil
}

func alertSender(dataRoot string) *notify.Sender {
	configPath := strings.TrimSpace(os.Getenv("GOFLOW_CONFIG_PATH"))
	workspace := strings.TrimSpace(os.Getenv("GOFLOW_WORKSPACE_ROOT"))
	if workspace == "" {
		return nil
	}
	if configPath == "" {
		if absolute, err := filepath.Abs(filepath.Join("configs", "goflow.yaml")); err == nil {
			configPath = absolute
		}
	}
	if configPath == "" {
		return nil
	}
	cfg, err := config.LoadForWorkspace(configPath, workspace)
	if err != nil {
		return nil
	}
	email := cfg.Notifications.Email
	timeout := 20 * time.Second
	if parsed, parseErr := time.ParseDuration(strings.TrimSpace(email.Timeout)); parseErr == nil {
		timeout = parsed
	}
	return notify.NewSender(notify.EmailConfig{
		Enabled: email.Enabled, Host: email.SMTPHost, Port: email.SMTPPort,
		Username: email.Username, Password: email.Password, From: email.From,
		To: append([]string(nil), email.To...), TLS: email.TLS,
		SubjectPrefix: email.SubjectPrefix, Timeout: timeout,
	})
}

func newAlertID() string {
	buffer := make([]byte, 8)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("alert-%d", time.Now().UnixNano())
	}
	return "alert-" + time.Now().UTC().Format("20060102T150405") + "-" + hex.EncodeToString(buffer)
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}
