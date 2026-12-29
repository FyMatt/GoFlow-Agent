//go:build windows

package main

import (
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// applySystemProxyDefaults makes GoFlow and its MCP children honor the
// per-user Windows proxy when the process was launched without proxy env vars.
// Explicit environment variables always win; machines without a proxy stay
// direct and are unaffected.
func applySystemProxyDefaults() {
	if strings.TrimSpace(os.Getenv("HTTP_PROXY")) != "" || strings.TrimSpace(os.Getenv("HTTPS_PROXY")) != "" ||
		strings.TrimSpace(os.Getenv("http_proxy")) != "" || strings.TrimSpace(os.Getenv("https_proxy")) != "" {
		return
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return
	}
	defer key.Close()
	enabled, _, err := key.GetIntegerValue("ProxyEnable")
	if err != nil || enabled == 0 {
		return
	}
	server, _, err := key.GetStringValue("ProxyServer")
	if err != nil || strings.TrimSpace(server) == "" {
		return
	}
	proxy := parseWindowsProxyServer(server)
	if proxy == "" {
		return
	}
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		if strings.TrimSpace(os.Getenv(name)) == "" {
			_ = os.Setenv(name, proxy)
		}
	}
	if strings.TrimSpace(os.Getenv("NO_PROXY")) == "" && strings.TrimSpace(os.Getenv("no_proxy")) == "" {
		_ = os.Setenv("NO_PROXY", "localhost,127.0.0.1,::1,192.168.0.0/16,10.0.0.0/8,172.16.0.0/12,*.local")
		_ = os.Setenv("no_proxy", "localhost,127.0.0.1,::1,192.168.0.0/16,10.0.0.0/8,172.16.0.0/12,*.local")
	}
}

func parseWindowsProxyServer(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	selected := ""
	if strings.Contains(value, "=") {
		for _, part := range strings.Split(value, ";") {
			key, val, ok := strings.Cut(strings.TrimSpace(part), "=")
			if !ok {
				continue
			}
			key = strings.ToLower(strings.TrimSpace(key))
			if key == "https" {
				selected = strings.TrimSpace(val)
				break
			}
			if key == "http" && selected == "" {
				selected = strings.TrimSpace(val)
			}
		}
	} else {
		selected = value
	}
	if selected == "" {
		return ""
	}
	if !strings.Contains(selected, "://") {
		selected = "http://" + selected
	}
	return selected
}
