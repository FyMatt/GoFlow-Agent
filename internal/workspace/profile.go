package workspace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// ProjectProfile is the small, deterministic command surface a project exposes
// to workflow verification. It is intentionally advisory: workflows still run
// the commands and record real evidence.
type ProjectProfile struct {
	Root           string   `json:"root"`
	Kind           string   `json:"kind"`
	PackageManager string   `json:"package_manager,omitempty"`
	Install        []string `json:"install,omitempty"`
	Dev            []string `json:"dev,omitempty"`
	Build          []string `json:"build,omitempty"`
	Test           []string `json:"test,omitempty"`
	Lint           []string `json:"lint,omitempty"`
}

// DetectProjectProfile infers commands from standard manifests. It never runs
// package managers or reads outside root.
func DetectProjectProfile(root string) ProjectProfile {
	root = strings.TrimSpace(root)
	profile := ProjectProfile{Root: root}
	if root == "" {
		return profile
	}
	if fileExists(filepath.Join(root, "go.mod")) {
		profile.Kind = "go"
		profile.Build = []string{"go build ./..."}
		profile.Test = []string{"go test ./..."}
		profile.Lint = []string{"go vet ./..."}
		return profile
	}
	if data, err := os.ReadFile(filepath.Join(root, "package.json")); err == nil {
		profile.Kind = "node"
		profile.PackageManager = "npm"
		switch {
		case fileExists(filepath.Join(root, "pnpm-lock.yaml")):
			profile.PackageManager = "pnpm"
		case fileExists(filepath.Join(root, "yarn.lock")):
			profile.PackageManager = "yarn"
		}
		var manifest struct {
			Scripts map[string]string `json:"scripts"`
		}
		if json.Unmarshal(data, &manifest) == nil {
			profile.Install = []string{profile.PackageManager + " install"}
			for _, name := range []string{"dev", "start", "build", "test", "lint", "check"} {
				if value := strings.TrimSpace(manifest.Scripts[name]); value != "" {
					command := profile.PackageManager + " run " + name
					switch name {
					case "dev", "start":
						profile.Dev = append(profile.Dev, command)
					case "build":
						profile.Build = append(profile.Build, command)
					case "test":
						profile.Test = append(profile.Test, command)
					case "lint", "check":
						profile.Lint = append(profile.Lint, command)
					}
				}
			}
		}
		if len(profile.Test) == 0 {
			profile.Test = []string{profile.PackageManager + " test"}
		}
		return profile
	}
	if fileExists(filepath.Join(root, "pyproject.toml")) || fileExists(filepath.Join(root, "requirements.txt")) {
		profile.Kind = "python"
		if fileExists(filepath.Join(root, "uv.lock")) {
			profile.Install = []string{"uv sync"}
			profile.Test = []string{"uv run pytest -q"}
		} else {
			profile.Install = []string{"python -m pip install -r requirements.txt"}
			profile.Test = []string{"python -m pytest -q"}
		}
		profile.Lint = []string{"python -m compileall -q ."}
		return profile
	}
	return profile
}

func fileExists(path string) bool { info, err := os.Stat(path); return err == nil && !info.IsDir() }
