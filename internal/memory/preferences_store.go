package memory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

const preferencesRelativePath = ".goflow/memory/preferences.json"

// Preferences returns the durable preference candidates stored for this
// workspace. Preferences are candidates until the user confirms them; callers
// decide whether a candidate is active.
func (s *Store) Preferences() ([]PreferenceCandidate, error) {
	if err := s.ensureEnabled(); err != nil {
		return nil, err
	}
	path := filepath.Join(s.Root(), preferencesRelativePath)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var items []PreferenceCandidate
	if err := json.Unmarshal(data, &items); err != nil {
		return nil, err
	}
	return items, nil
}

// AddPreferences merges candidates into the workspace preference store. It
// deduplicates by scope and value so repeated confirmations do not grow the
// file without bound.
func (s *Store) AddPreferences(candidates []PreferenceCandidate) error {
	if err := s.ensureEnabled(); err != nil {
		return err
	}
	if len(candidates) == 0 {
		return nil
	}
	existing, err := s.Preferences()
	if err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(existing))
	for _, item := range existing {
		seen[strings.ToLower(strings.TrimSpace(item.Scope))+"\x00"+strings.TrimSpace(item.Value)] = struct{}{}
	}
	for _, item := range candidates {
		value := strings.TrimSpace(item.Value)
		if value == "" {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(item.Scope)) + "\x00" + value
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		if strings.TrimSpace(item.Scope) == "" {
			item.Scope = "global"
		}
		if strings.TrimSpace(item.Source) == "" {
			item.Source = "explicit"
		}
		existing = append(existing, item)
	}
	path := filepath.Join(s.Root(), preferencesRelativePath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

// FilterPreferencesForQuery drops a stored preference when the current request
// explicitly overrides it. A one-off "this time" instruction must not be
// silently overridden by a durable preference.
func FilterPreferencesForQuery(items []PreferenceCandidate, query string) []PreferenceCandidate {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return items
	}
	currentTurn := strings.Contains(query, "这次") || strings.Contains(query, "本次")
	currentChinese := currentTurn && (strings.Contains(query, "中文") || strings.Contains(query, "chinese"))
	currentEnglish := currentTurn && (strings.Contains(query, "英文") || strings.Contains(query, "english"))
	currentPush := strings.Contains(query, "这次可以推送") || strings.Contains(query, "本次可以推送") || strings.Contains(query, "push this time")
	out := make([]PreferenceCandidate, 0, len(items))
	for _, item := range items {
		value := strings.ToLower(item.Value)
		if currentEnglish && (strings.Contains(value, "中文") || strings.Contains(value, "chinese")) {
			continue
		}
		if currentChinese && (strings.Contains(value, "英文") || strings.Contains(value, "english")) {
			continue
		}
		if currentPush && (strings.Contains(value, "不要推送") || strings.Contains(value, "never push")) {
			continue
		}
		out = append(out, item)
	}
	return out
}
