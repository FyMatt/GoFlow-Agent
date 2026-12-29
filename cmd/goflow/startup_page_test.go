package main

import "testing"

func TestStartupPageOpenMode(t *testing.T) {
	t.Setenv("GOFLOW_OPEN_MODE", "")
	cases := []struct {
		name string
		args []string
		want pageOpenMode
	}{
		{name: "default auto", args: nil, want: pageOpenAuto},
		{name: "web default", args: []string{"web"}, want: pageOpenAuto},
		{name: "browser flag", args: []string{"web", "--browser"}, want: pageOpenBrowser},
		{name: "webview flag", args: []string{"--webview"}, want: pageOpenWebView},
		{name: "open auto value", args: []string{"--open", "auto"}, want: pageOpenAuto},
		{name: "open desktop alias", args: []string{"--open=desktop"}, want: pageOpenWebView},
		{name: "last explicit flag wins", args: []string{"--webview", "--browser"}, want: pageOpenBrowser},
		{name: "workspace value is not a flag", args: []string{"--workspace", "--webview"}, want: pageOpenAuto},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if got := startupPageOpenMode(tt.args); got != tt.want {
				t.Fatalf("startupPageOpenMode(%v) = %q, want %q", tt.args, got, tt.want)
			}
		})
	}
}

func TestStartupPageOpenModeEnvironment(t *testing.T) {
	t.Setenv("GOFLOW_OPEN_MODE", "browser")
	if got := startupPageOpenMode([]string{"web"}); got != pageOpenBrowser {
		t.Fatalf("environment mode = %q, want browser", got)
	}
	t.Setenv("GOFLOW_OPEN_MODE", "webview")
	if got := startupPageOpenMode([]string{"web", "--open=browser"}); got != pageOpenBrowser {
		t.Fatalf("explicit flag should override environment, got %q", got)
	}
}

func TestStartupAutoOpenPreservesExistingModes(t *testing.T) {
	t.Setenv("GOFLOW_NO_BROWSER", "")
	cases := []struct {
		name string
		args []string
		want bool
	}{
		{name: "no args opens page", args: nil, want: true},
		{name: "web opens page", args: []string{"web"}, want: true},
		{name: "cli does not open page", args: []string{"cli"}, want: false},
		{name: "plain custom args keep old behavior", args: []string{"--http", "127.0.0.1:9090"}, want: false},
		{name: "explicit browser mode opens page", args: []string{"--http", "127.0.0.1:9090", "--browser"}, want: true},
		{name: "explicit webview mode opens page", args: []string{"web", "--webview"}, want: true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if got := startupAutoOpen(tt.args); got != tt.want {
				t.Fatalf("startupAutoOpen(%v) = %v, want %v", tt.args, got, tt.want)
			}
		})
	}
	t.Setenv("GOFLOW_NO_BROWSER", "1")
	if startupAutoOpen([]string{"web", "--webview"}) {
		t.Fatal("GOFLOW_NO_BROWSER=1 must keep the page closed")
	}
}
