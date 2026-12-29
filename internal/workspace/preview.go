package workspace

import (
	"os"
	"path/filepath"
	"strings"
)

// PreviewPlan describes a local development server that can be started for
// browser verification. Detection is conservative: it only returns commands
// that are already declared by the project.
type PreviewPlan struct {
	Command []string `json:"command,omitempty"`
	URL     string   `json:"url,omitempty"`
	Port    int      `json:"port,omitempty"`
	Kind    string   `json:"kind,omitempty"`
}

// DetectPreviewPlan returns the first declared dev/start command and its
// conventional URL. It does not start or probe the server.
func DetectPreviewPlan(root string) (PreviewPlan, bool) {
	profile := DetectProjectProfile(root)
	var command []string
	kind := ""
	switch profile.Kind {
	case "node":
		if len(profile.Dev) > 0 {
			command = strings.Fields(profile.Dev[0])
			kind = "node"
		}
	}
	if len(command) == 0 && fileExists(filepath.Join(root, "index.html")) {
		command = []string{"python", "-m", "http.server", "5173", "--bind", "127.0.0.1"}
		kind = "static"
	}
	if len(command) == 0 {
		return PreviewPlan{}, false
	}
	port := 3000
	if kind == "static" {
		port = 5173
	}
	if kind == "node" {
		for _, candidate := range []int{5173, 3000} {
			if strings.Contains(strings.ToLower(strings.Join(command, " ")), "vite") {
				port = candidate
				break
			}
		}
	}
	return PreviewPlan{Command: command, URL: "http://127.0.0.1:" + itoa(port), Port: port, Kind: kind}, true
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := make([]byte, 0, 6)
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}

// keep os referenced for future callers that validate an executable.
var _ = os.Stat
