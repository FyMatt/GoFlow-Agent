package setup

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

type Check struct {
	Name       string   `json:"name"`
	Status     string   `json:"status"`
	Path       string   `json:"path,omitempty"`
	Version    string   `json:"version,omitempty"`
	Candidates []string `json:"candidates,omitempty"`
	Suggestion string   `json:"suggestion,omitempty"`
}

type Report struct {
	Workspace string  `json:"workspace"`
	Config    string  `json:"config"`
	Checks    []Check `json:"checks"`
	Missing   int     `json:"missing"`
}

func Detect(workspace, config string) Report {
	if workspace == "" {
		workspace, _ = os.Getwd()
	}
	if config == "" {
		config = filepath.Join(workspace, "configs", "goflow.yaml")
	}
	r := Report{Workspace: workspace, Config: config}
	r.add("workspace", pathStatus(workspace), workspace, "", nil, "选择或创建可写工作区")
	r.add("config", pathStatus(config), config, "", nil, "复制 configs/goflow.yaml 并设置 GOFLOW_CONFIG_PATH")
	configRoot := filepath.Dir(filepath.Dir(config))
	if configRoot == "" {
		configRoot = workspace
	}
	key := filepath.Join(configRoot, "secrets", "providers", "primary", "api_key")
	status := "missing"
	if data, err := os.ReadFile(key); err == nil && strings.TrimSpace(string(data)) != "" {
		status = "ok"
	}
	r.add("provider_key", status, key, "", nil, "在 secrets/providers/primary/api_key 写入模型 API Key")
	r.add("go", binaryStatus("go"), lookPath("go"), "", allPaths("go"), "安装 Go 1.23+ 或把 go 加入 PATH")
	r.add("python", binaryStatus("python"), lookPath("python"), "", pythonCandidates(), "安装 Python 3.12，或手动填写 python.exe 路径")
	r.add("node", binaryStatus("node"), lookPath("node"), "", allPaths("node"), "安装 Node.js，或手动填写 node.exe 路径")
	chrome := chromePath()
	r.add("chrome", pathStatus(chrome), chrome, "", chromeCandidates(), "安装 Chrome/Edge，或手动填写浏览器路径")
	word := "missing"
	if wordAvailable() {
		word = "ok"
	}
	r.add("word", word, "", "", nil, "安装 Microsoft Word 以更新 DOCX 目录页码；否则目录保留占位")
	nuclei := binaryStatus("nuclei")
	r.add("nuclei", nuclei, lookPath("nuclei"), "", allPaths("nuclei"), "安装 Nuclei 或设置 GOFLOW_EXTERNAL_TOOLS")
	nmap := binaryStatus("nmap")
	r.add("nmap", nmap, lookPath("nmap"), "", allPaths("nmap"), "安装 Nmap 或设置 GOFLOW_EXTERNAL_TOOLS")
	r.Missing = 0
	for _, c := range r.Checks {
		if c.Status != "ok" {
			r.Missing++
		}
	}
	return r
}

// Capability is a compact, machine-readable preflight fact for a runtime tool.
type Capability struct {
	Key       string `json:"key"`
	Available bool   `json:"available"`
	Path      string `json:"path,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// Capabilities projects the setup report into the capability matrix consumed by
// UI and workflow preflight code. It does not probe anything itself.
func Capabilities(report Report) []Capability {
	out := make([]Capability, 0, len(report.Checks))
	for _, check := range report.Checks {
		item := Capability{Key: check.Name, Available: check.Status == "ok", Path: check.Path}
		if !item.Available {
			item.Reason = check.Suggestion
		}
		out = append(out, item)
	}
	return out
}

func (r *Report) add(name, status, path, version string, candidates []string, suggestion string) {
	r.Checks = append(r.Checks, Check{Name: name, Status: status, Path: path, Version: version, Candidates: candidates, Suggestion: suggestion})
}

func pathStatus(path string) string {
	if path == "" {
		return "missing"
	}
	if _, err := os.Stat(path); err == nil {
		return "ok"
	}
	return "missing"
}

func binaryStatus(name string) string {
	if lookPath(name) != "" {
		return "ok"
	}
	return "missing"
}

func lookPath(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}

func allPaths(name string) []string {
	seen := map[string]bool{}
	out := []string{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" && !seen[strings.ToLower(p)] {
			seen[strings.ToLower(p)] = true
			out = append(out, p)
		}
	}
	add(lookPath(name))
	if runtime.GOOS == "windows" {
		if raw, err := exec.Command("where.exe", name).Output(); err == nil {
			for _, line := range strings.Split(string(raw), "\n") {
				add(line)
			}
		}
	} else {
		if raw, err := exec.Command("which", "-a", name).Output(); err == nil {
			for _, line := range strings.Split(string(raw), "\n") {
				add(line)
			}
		}
	}
	sort.Strings(out)
	return out
}

func pythonCandidates() []string {
	out := allPaths("python")
	if runtime.GOOS == "windows" {
		if raw, err := exec.Command("py", "-0p").Output(); err == nil {
			for _, line := range strings.Split(string(raw), "\n") {
				if i := strings.Index(line, "C:\\"); i >= 0 {
					out = append(out, strings.TrimSpace(line[i:]))
				}
			}
		}
		if matches, _ := filepath.Glob(`C:\Program Files\Python3*\python.exe`); len(matches) > 0 {
			out = append(out, matches...)
		}
		if matches, _ := filepath.Glob(`C:\Users\*\AppData\Local\Programs\Python\Python3*\python.exe`); len(matches) > 0 {
			out = append(out, matches...)
		}
	}
	return unique(out)
}

func chromeCandidates() []string {
	out := allPaths("chrome")
	out = append(out, allPaths("msedge")...)
	if runtime.GOOS == "windows" {
		out = append(out,
			`C:\Program Files\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
		)
	}
	if runtime.GOOS == "darwin" {
		out = append(out, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome")
	}
	return unique(out)
}

func chromePath() string {
	for _, p := range chromeCandidates() {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func wordAvailable() bool {
	if runtime.GOOS != "windows" {
		return false
	}
	script := "$ErrorActionPreference='Stop'; try{$w=New-Object -ComObject Word.Application; $w.Quit(); exit 0}catch{exit 1}"
	return exec.Command("powershell.exe", "-NoProfile", "-Command", script).Run() == nil
}

func unique(items []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item != "" && !seen[strings.ToLower(item)] {
			seen[strings.ToLower(item)] = true
			out = append(out, item)
		}
	}
	return out
}

func ProviderKeyPath(workspace, config string) string {
	configRoot := filepath.Dir(filepath.Dir(config))
	if configRoot == "" || configRoot == "." {
		configRoot = workspace
	}
	return filepath.Join(configRoot, "secrets", "providers", "primary", "api_key")
}

func NeedsSetup(report Report) bool {
	for _, c := range report.Checks {
		if c.Name == "config" || c.Name == "provider_key" {
			if c.Status != "ok" {
				return true
			}
		}
	}
	return false
}

func QuickSetupComplete(workspace, config string) bool {
	if pathStatus(config) != "ok" {
		return false
	}
	data, err := os.ReadFile(ProviderKeyPath(workspace, config))
	return err == nil && strings.TrimSpace(string(data)) != ""
}

func SaveProviderKey(workspace, config, key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return fmt.Errorf("provider key is empty")
	}
	path := ProviderKeyPath(workspace, config)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(key+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func Save(path string, selections map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(selections, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func Load(path string) map[string]string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out map[string]string
	if json.Unmarshal(data, &out) != nil {
		return nil
	}
	return out
}

func Apply(selections map[string]string) {
	if selections == nil {
		return
	}
	if p := selections["python"]; p != "" {
		os.Setenv("GOFLOW_PYTHON", p)
	}
	if p := selections["chrome"]; p != "" {
		os.Setenv("GOFLOW_BROWSER_PATH", p)
	}
	existing := strings.TrimSpace(os.Getenv("GOFLOW_EXTERNAL_TOOLS"))
	parts := []string{}
	if existing != "" {
		parts = append(parts, existing)
	}
	for _, key := range []string{"nuclei", "nmap"} {
		if p := strings.TrimSpace(selections[key]); p != "" {
			parts = append(parts, key+"="+p)
		}
	}
	if len(parts) > 0 {
		os.Setenv("GOFLOW_EXTERNAL_TOOLS", strings.Join(parts, ";"))
	}
}

// ApplyDetected exports paths that were found during environment detection.
// Explicit selections win; detection only fills unset values so custom user
// choices are never overwritten.
func ApplyDetected(report Report) {
	for _, check := range report.Checks {
		switch check.Name {
		case "chrome":
			if check.Status == "ok" && strings.TrimSpace(check.Path) != "" && strings.TrimSpace(os.Getenv("GOFLOW_BROWSER_PATH")) == "" {
				os.Setenv("GOFLOW_BROWSER_PATH", check.Path)
			}
		case "python":
			if check.Status == "ok" && strings.TrimSpace(check.Path) != "" && strings.TrimSpace(os.Getenv("GOFLOW_PYTHON")) == "" {
				os.Setenv("GOFLOW_PYTHON", check.Path)
			}
		case "nuclei", "nmap":
			if check.Status != "ok" || strings.TrimSpace(check.Path) == "" {
				continue
			}
			existing := strings.TrimSpace(os.Getenv("GOFLOW_EXTERNAL_TOOLS"))
			needle := check.Name + "=" + check.Path
			if strings.Contains(existing, needle) {
				continue
			}
			if existing != "" {
				existing += ";"
			}
			os.Setenv("GOFLOW_EXTERNAL_TOOLS", existing+needle)
		}
	}
}

func Format(report Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "GoFlow environment\n  workspace: %s\n  config:    %s\n", report.Workspace, report.Config)
	for _, c := range report.Checks {
		fmt.Fprintf(&b, "  %-13s %-8s %s\n", c.Name+":", c.Status, c.Path)
		if c.Status != "ok" && c.Suggestion != "" {
			fmt.Fprintf(&b, "  %-13s %s\n", "", "→ "+c.Suggestion)
		}
	}
	return b.String()
}
