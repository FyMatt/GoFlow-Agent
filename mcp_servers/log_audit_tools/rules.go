package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

type detectionRule struct {
	Name        string `yaml:"name" json:"name"`
	Pattern     string `yaml:"pattern" json:"pattern"`
	Severity    string `yaml:"severity" json:"severity"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
	CWE         string `yaml:"cwe,omitempty" json:"cwe,omitempty"`
}

type ruleSetFile struct {
	Rules []detectionRule `yaml:"rules"`
}

// rulesDir resolves the bundled detection rule directory. GOFLOW_LOG_RULES_DIR
// overrides it for custom installations.
func (e *auditEngine) rulesDir() string {
	if configured := strings.TrimSpace(os.Getenv("GOFLOW_LOG_RULES_DIR")); configured != "" {
		return configured
	}
	rooted := filepath.Join(e.root, "configs", "log_rules")
	if info, err := os.Stat(rooted); err == nil && info.IsDir() {
		return rooted
	}
	// Development runs may keep the executable outside the repository while the
	// configuration file still lives in the repository tree.
	if configPath := strings.TrimSpace(os.Getenv("GOFLOW_CONFIG_PATH")); configPath != "" {
		candidate := filepath.Join(filepath.Dir(configPath), "log_rules")
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return candidate
		}
	}
	return rooted
}

func (e *auditEngine) ruleSetNames() ([]string, error) {
	entries, err := os.ReadDir(e.rulesDir())
	if err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		return nil, fmt.Errorf("list rule sets: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.EqualFold(filepath.Ext(name), ".yaml") || strings.EqualFold(filepath.Ext(name), ".yml") {
			names = append(names, strings.TrimSuffix(name, filepath.Ext(name)))
		}
	}
	sort.Strings(names)
	return names, nil
}

// loadRuleSet reads a bundled rule set and converts it to matcher rules.
func (e *auditEngine) loadRuleSet(name string) ([]rule, []detectionRule, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil, fmt.Errorf("rule_set is required when rules are not provided")
	}
	if strings.ContainsAny(name, "/\\..") {
		return nil, nil, fmt.Errorf("invalid rule_set name")
	}
	path := filepath.Join(e.rulesDir(), name+".yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			available, _ := e.ruleSetNames()
			return nil, nil, fmt.Errorf("rule_set %q not found; available: %s", name, strings.Join(available, ", "))
		}
		return nil, nil, fmt.Errorf("read rule_set: %w", err)
	}
	var parsed ruleSetFile
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		return nil, nil, fmt.Errorf("parse rule_set %q: %w", name, err)
	}
	if len(parsed.Rules) == 0 {
		return nil, nil, fmt.Errorf("rule_set %q contains no rules", name)
	}
	rules := make([]rule, 0, len(parsed.Rules))
	for _, item := range parsed.Rules {
		rules = append(rules, rule{Name: item.Name, Pattern: item.Pattern, Severity: item.Severity})
	}
	return rules, parsed.Rules, nil
}
