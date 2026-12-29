package memory

import (
	"strings"
	"time"
)

// PreferenceCandidate is a proposed durable user preference. It is not active
// until the user confirms it or a caller explicitly promotes it.
type PreferenceCandidate struct {
	Key        string    `json:"key"`
	Value      string    `json:"value"`
	Scope      string    `json:"scope"`
	Source     string    `json:"source"`
	Confidence float64   `json:"confidence"`
	Evidence   string    `json:"evidence"`
	CreatedAt  time.Time `json:"created_at"`
}

// ExtractPreferenceCandidates finds explicit durable preferences in a user
// message. Explicit statements ("以后", "始终", "always", "never") are strong
// candidates; "这个项目" scopes the preference to the current project.
func ExtractPreferenceCandidates(text string) []PreferenceCandidate {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	out := make([]PreferenceCandidate, 0, 4)
	seen := map[string]bool{}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || len(line) > 400 {
			continue
		}
		lower := strings.ToLower(line)
		explicit := false
		for _, marker := range []string{"以后", "始终", "一律", "always", "never", "from now on", "prefer"} {
			if strings.Contains(lower, marker) {
				explicit = true
				break
			}
		}
		scope := "global"
		if strings.Contains(lower, "这个项目") || strings.Contains(lower, "本项目") || strings.Contains(lower, "this project") {
			scope = "project"
		}
		if !explicit && scope == "project" && (strings.Contains(lower, "不要") || strings.Contains(lower, "禁止") || strings.Contains(lower, "不得")) {
			explicit = true
		}
		if !explicit {
			continue
		}
		key := "preference"
		switch {
		case strings.Contains(lower, "中文") || strings.Contains(lower, "chinese"):
			key = "language"
		case strings.Contains(lower, "简洁") || strings.Contains(lower, "concise") || strings.Contains(lower, "少解释"):
			key = "verbosity"
		case strings.Contains(lower, "不要") || strings.Contains(lower, "never"):
			key = "avoidance"
		}
		if seen[line] {
			continue
		}
		seen[line] = true
		out = append(out, PreferenceCandidate{
			Key:        key,
			Value:      line,
			Scope:      scope,
			Source:     "explicit",
			Confidence: 0.95,
			Evidence:   line,
			CreatedAt:  time.Now().UTC(),
		})
	}
	return out
}
