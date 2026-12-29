package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type pageOpenMode string

const (
	pageOpenAuto    pageOpenMode = "auto"
	pageOpenBrowser pageOpenMode = "browser"
	pageOpenWebView pageOpenMode = "webview"
)

func parsePageOpenMode(value string) (pageOpenMode, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "auto":
		return pageOpenAuto, true
	case "browser", "web", "default":
		return pageOpenBrowser, true
	case "webview", "webview2", "desktop":
		return pageOpenWebView, true
	default:
		return "", false
	}
}

func startupPageOpenMode(args []string) pageOpenMode {
	mode := pageOpenAuto
	explicit := false
	for i := 0; i < len(args); i++ {
		arg := strings.ToLower(strings.TrimSpace(args[i]))
		switch {
		case arg == "--workspace" || arg == "--http" || arg == "--config":
			// These flags consume the next token as a value, even when that
			// value happens to look like an open-mode flag.
			i++
		case arg == "--browser":
			mode, explicit = pageOpenBrowser, true
		case arg == "--webview" || arg == "--webview2":
			mode, explicit = pageOpenWebView, true
		case arg == "--open":
			if i+1 < len(args) {
				if parsed, ok := parsePageOpenMode(args[i+1]); ok {
					mode, explicit = parsed, true
					i++
				}
			}
		case strings.HasPrefix(arg, "--open="):
			if parsed, ok := parsePageOpenMode(strings.TrimPrefix(arg, "--open=")); ok {
				mode, explicit = parsed, true
			}
		}
	}
	if !explicit {
		if envMode, ok := parsePageOpenMode(os.Getenv("GOFLOW_OPEN_MODE")); ok {
			mode = envMode
		}
	}
	return mode
}

func hasExplicitPageOpenFlag(args []string) bool {
	for i := 0; i < len(args); i++ {
		arg := strings.ToLower(strings.TrimSpace(args[i]))
		if arg == "--workspace" || arg == "--http" || arg == "--config" {
			i++
			continue
		}
		if arg == "--browser" || arg == "--webview" || arg == "--webview2" || arg == "--open" || strings.HasPrefix(arg, "--open=") {
			return true
		}
	}
	return false
}

func startupAutoOpen(args []string) bool {
	if os.Getenv("GOFLOW_NO_BROWSER") == "1" {
		return false
	}
	if len(args) == 0 || strings.EqualFold(strings.TrimSpace(args[0]), "web") {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(args[0]), "cli") {
		return false
	}
	return hasExplicitPageOpenFlag(args)
}

// openStartupPage keeps the existing browser behavior while preferring the
// native WebView2 window on Windows when the runtime is installed. Explicit
// --browser always opens the system browser; --webview prefers WebView2 and
// falls back to the browser with a diagnostic when the runtime is unavailable.
func openStartupPage(ctx context.Context, cancel context.CancelFunc, mode pageOpenMode, targetURL, dataRoot string) {
	if mode == pageOpenAuto || mode == pageOpenWebView {
		if version, ok := webView2RuntimeVersion(); ok {
			window, err := startEmbeddedWebView(ctx, targetURL, filepath.Join(dataRoot, "webview2"), "GoFlow · 本地智能体工作流平台", os.Getenv("GOFLOW_WEBVIEW_DEBUG") == "1", cancel)
			if err == nil {
				hideGoFlowConsoleForDesktop()
				fmt.Printf("Opened GoFlow in WebView2 (runtime %s).\n", version)
				go func() {
					if runErr := <-window.Done; runErr != nil {
						fmt.Fprintf(os.Stderr, "webview2 window error: %v\n", runErr)
					}
					cancel()
				}()
				return
			}
			fmt.Fprintf(os.Stderr, "WebView2 window unavailable, falling back to the system browser: %v\n", err)
		} else if mode == pageOpenWebView {
			fmt.Fprintln(os.Stderr, "WebView2 runtime was not detected, opening the system browser instead.")
		}
	}
	openBrowser(targetURL)
}
