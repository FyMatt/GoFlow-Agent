package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
)

type tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
	Kind        string          `json:"kind"`
}

func builtinTools() []tool {
	return []tool{
		{
			Name: "audit_list_sources", Kind: "read",
			Description: "列出工作区内可审计的日志文件（*.log/*.evtx 等）与可查询的 Windows 事件通道。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"max_files":{"type":"integer","minimum":1,"maximum":200,"default":50}},"additionalProperties":false}`),
		},
		{
			Name: "audit_read_log", Kind: "read",
			Description: "读取工作区内日志文件的最后 N 行，用于审计与规则匹配。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","minLength":1},"lines":{"type":"integer","minimum":1,"maximum":20000,"default":500}},"required":["path"],"additionalProperties":false}`),
		},
		{
			Name: "audit_query_events", Kind: "read",
			Description: "查询本机 Windows 事件通道（Security/System/Application 等）的最近事件。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"channel":{"type":"string","default":"Security"},"count":{"type":"integer","minimum":1,"maximum":500,"default":50}},"additionalProperties":false}`),
		},
		{
			Name: "audit_match_rules", Kind: "read",
			Description: "对日志行执行正则规则匹配，返回命中规则、严重度与行号。可传调用方规则，也可用 rule_set 加载内置规则集。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","minLength":1},"lines":{"type":"integer","minimum":1,"maximum":20000,"default":500},"rule_set":{"type":"string","minLength":1,"maxLength":64},"rules":{"type":"array","maxItems":64,"items":{"type":"object","properties":{"name":{"type":"string","minLength":1,"maxLength":64},"pattern":{"type":"string","minLength":1,"maxLength":512},"severity":{"type":"string","enum":["info","warning","error","critical"],"default":"warning"}},"required":["name","pattern"],"additionalProperties":false}}},"required":["path"],"additionalProperties":false}`),
		},
		{
			Name: "audit_analyze_behavior", Kind: "read",
			Description: "按来源聚合日志命中并识别可疑行为（如同一来源短时多次失败登录），用于威胁判断。默认使用内置规则集。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","minLength":1},"lines":{"type":"integer","minimum":1,"maximum":20000,"default":500},"rule_set":{"type":"string","maxLength":64,"default":"security-baseline"},"source_pattern":{"type":"string","maxLength":512},"threshold":{"type":"integer","minimum":1,"maximum":1000,"default":3}},"required":["path"],"additionalProperties":false}`),
		},
		{
			Name: "audit_list_rules", Kind: "read",
			Description: "列出内置检测规则集及规则（名称、严重度、CWE、说明），供审计阶段选择 rule_set。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"rule_set":{"type":"string","maxLength":64}},"additionalProperties":false}`),
		},
		{
			Name: "audit_emit_alert", Kind: "exec",
			Description: "把威胁告警写入本地告警库；若配置了 SMTP 邮件通知，则同时发送邮件。返回投递状态。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"severity":{"type":"string","enum":["info","warning","error","critical"]},"title":{"type":"string","minLength":1,"maxLength":256},"summary":{"type":"string","minLength":1,"maxLength":8192},"source":{"type":"string","maxLength":512},"evidence_refs":{"type":"array","maxItems":32,"items":{"type":"string","minLength":1,"maxLength":512}}},"required":["severity","title","summary"],"additionalProperties":false}`),
		},
		{
			Name: "audit_list_alerts", Kind: "read",
			Description: "列出最近的本地告警记录，用于与日志、来源做关联分析。",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"limit":{"type":"integer","minimum":1,"maximum":100,"default":20}},"additionalProperties":false}`),
		},
	}
}

func main() {
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "log audit runtime directory unavailable")
		os.Exit(1)
	}
	engine := newAuditEngine(root)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := serve(ctx, os.Stdin, os.Stdout, engine); err != nil {
		fmt.Fprintln(os.Stderr, "log audit MCP stream failed")
		os.Exit(1)
	}
}

func serve(ctx context.Context, in io.Reader, out io.Writer, engine *auditEngine) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	encoder := json.NewEncoder(out)
	for scanner.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		resp := map[string]any{"jsonrpc": "2.0"}
		if json.Unmarshal(scanner.Bytes(), &req) != nil {
			resp["id"] = nil
			resp["error"] = map[string]any{"code": -32700, "message": "invalid JSON"}
		} else {
			if len(req.ID) == 0 {
				continue
			}
			resp["id"] = req.ID
			switch req.Method {
			case "tools/list":
				resp["result"] = map[string]any{"tools": builtinTools()}
			case "tools/call":
				resp["result"] = callTool(ctx, engine, req.Params)
			default:
				resp["error"] = map[string]any{"code": -32601, "message": "method not found"}
			}
		}
		if err := encoder.Encode(resp); err != nil {
			return errors.New("write response failed")
		}
	}
	return scanner.Err()
}

func callTool(ctx context.Context, engine *auditEngine, params json.RawMessage) map[string]any {
	var input struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &input); err != nil || len(params) > 1<<20 {
		return fail("invalid log audit tool request")
	}
	if input.Arguments == nil {
		input.Arguments = json.RawMessage(`{}`)
	}
	result, err := engine.handle(ctx, input.Name, input.Arguments)
	if err != nil {
		return fail(err.Error())
	}
	return map[string]any{"content": result, "is_error": false}
}

func fail(message string) map[string]any {
	return map[string]any{"content": message, "is_error": true}
}

func (e *auditEngine) handle(ctx context.Context, name string, arguments json.RawMessage) (string, error) {
	switch name {
	case "audit_list_sources":
		var input struct {
			MaxFiles int `json:"max_files"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		files, err := e.listLogFiles(input.MaxFiles)
		if err != nil {
			return "", err
		}
		return toJSON(map[string]any{
			"files":            files,
			"windows_channels": []string{"Security", "System", "Application"},
		})
	case "audit_read_log":
		var input struct {
			Path  string `json:"path"`
			Lines int    `json:"lines"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		path, err := e.resolveLogPath(input.Path)
		if err != nil {
			return "", err
		}
		lines, err := e.readTail(path, input.Lines)
		if err != nil {
			return "", err
		}
		return toJSON(map[string]any{"path": path, "lines": len(lines), "text": strings.Join(lines, "\n")})
	case "audit_query_events":
		var input struct {
			Channel string `json:"channel"`
			Count   int    `json:"count"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		events, err := e.readWindowsEvents(input.Channel, input.Count)
		if err != nil {
			return "", err
		}
		return toJSON(map[string]any{"channel": input.Channel, "events": events})
	case "audit_match_rules":
		var input struct {
			Path    string `json:"path"`
			Lines   int    `json:"lines"`
			RuleSet string `json:"rule_set"`
			Rules   []rule `json:"rules"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		ruleSetName := ""
		if len(input.Rules) == 0 {
			rules, definitions, err := e.loadRuleSet(input.RuleSet)
			if err != nil {
				return "", err
			}
			input.Rules = rules
			ruleSetName = strings.TrimSpace(input.RuleSet)
			_ = definitions
		}
		path, err := e.resolveLogPath(input.Path)
		if err != nil {
			return "", err
		}
		lines, err := e.readTail(path, input.Lines)
		if err != nil {
			return "", err
		}
		matches, err := e.matchRules(lines, input.Rules)
		if err != nil {
			return "", err
		}
		payload := map[string]any{"path": path, "scanned_lines": len(lines), "matches": matches}
		if ruleSetName != "" {
			payload["rule_set"] = ruleSetName
		}
		return toJSON(payload)
	case "audit_list_rules":
		var input struct {
			RuleSet string `json:"rule_set"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		if strings.TrimSpace(input.RuleSet) != "" {
			_, definitions, err := e.loadRuleSet(input.RuleSet)
			if err != nil {
				return "", err
			}
			return toJSON(map[string]any{"rule_set": input.RuleSet, "rules": definitions})
		}
		names, err := e.ruleSetNames()
		if err != nil {
			return "", err
		}
		sets := make([]map[string]any, 0, len(names))
		for _, name := range names {
			_, definitions, err := e.loadRuleSet(name)
			if err != nil {
				continue
			}
			sets = append(sets, map[string]any{"name": name, "rule_count": len(definitions), "rules": definitions})
		}
		return toJSON(map[string]any{"rule_sets": sets})
	case "audit_analyze_behavior":
		var input struct {
			Path          string `json:"path"`
			Lines         int    `json:"lines"`
			RuleSet       string `json:"rule_set"`
			SourcePattern string `json:"source_pattern"`
			Threshold     int    `json:"threshold"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		ruleSet := strings.TrimSpace(input.RuleSet)
		if ruleSet == "" {
			ruleSet = "security-baseline"
		}
		rules, _, err := e.loadRuleSet(ruleSet)
		if err != nil {
			return "", err
		}
		path, err := e.resolveLogPath(input.Path)
		if err != nil {
			return "", err
		}
		lines, err := e.readTail(path, input.Lines)
		if err != nil {
			return "", err
		}
		result, err := e.analyzeBehavior(lines, rules, input.SourcePattern, input.Threshold)
		if err != nil {
			return "", err
		}
		result["path"] = path
		result["rule_set"] = ruleSet
		return toJSON(result)
	case "audit_emit_alert":
		var input struct {
			Severity     string   `json:"severity"`
			Title        string   `json:"title"`
			Summary      string   `json:"summary"`
			Source       string   `json:"source"`
			EvidenceRefs []string `json:"evidence_refs"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		result, err := e.emitAlert(input.Severity, input.Title, input.Summary, input.Source, input.EvidenceRefs)
		if err != nil {
			return "", err
		}
		return toJSON(result)
	case "audit_list_alerts":
		var input struct {
			Limit int `json:"limit"`
		}
		if err := decode(arguments, &input); err != nil {
			return "", err
		}
		alerts, err := e.listAlerts(input.Limit)
		if err != nil {
			return "", err
		}
		return toJSON(map[string]any{"alerts": alerts, "count": len(alerts)})
	default:
		return "", fmt.Errorf("unknown log audit tool: %s", name)
	}
}

func decode(data json.RawMessage, target any) error {
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func toJSON(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (e *auditEngine) listLogFiles(maxFiles int) ([]string, error) {
	if maxFiles <= 0 || maxFiles > 200 {
		maxFiles = 50
	}
	root := strings.TrimSpace(os.Getenv("GOFLOW_WORKSPACE_ROOT"))
	if root == "" {
		root, _ = os.Getwd()
	}
	files := make([]string, 0, maxFiles)
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if entry.IsDir() {
			name := strings.ToLower(entry.Name())
			switch name {
			case ".git", ".goflow", "node_modules", "vendor", ".venv", "venv", "__pycache__", "task-staging":
				return filepath.SkipDir
			}
			return nil
		}
		lower := strings.ToLower(path)
		if strings.HasSuffix(lower, ".log") || strings.HasSuffix(lower, ".evtx") || strings.HasSuffix(lower, ".txt") {
			files = append(files, path)
		}
		if len(files) >= maxFiles {
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list log files: %w", err)
	}
	return files, nil
}

func (e *auditEngine) resolveLogPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("path is required")
	}
	root := strings.TrimSpace(os.Getenv("GOFLOW_WORKSPACE_ROOT"))
	if root == "" {
		root, _ = os.Getwd()
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	candidate := raw
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(root, candidate)
	}
	candidate, err = filepath.Abs(filepath.Clean(candidate))
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(root, candidate)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("log path must stay inside the workspace")
	}
	return candidate, nil
}
