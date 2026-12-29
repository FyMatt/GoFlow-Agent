package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Server", "Werkzeug/3.0.3 Python/3.12")
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "abc", HttpOnly: true, SameSite: http.SameSiteLaxMode})
		_, _ = w.Write([]byte(`<html><head><title>  Demo  Blog </title><meta name="generator" content="Flask 3.0"></head>
<body><a href="/about">About</a><a href="/post/1?q=x">Post</a>
<form action="/search" method="post"><input name="q"><input type="password" name="password"></form>
<script src="/static/app.js"></script></body></html>`))
	})
	mux.HandleFunc("/about", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<title>About</title>"))
	})
	mux.HandleFunc("/admin", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<title>Admin</title>"))
	})
	return httptest.NewServer(mux)
}

func hostOf(server *httptest.Server) []string {
	return []string{strings.TrimPrefix(server.URL, "http://")}
}

func TestValidateTargetEnforcesScopeAndAllowlist(t *testing.T) {
	server := testServer(t)
	defer server.Close()
	target := server.URL + "/"
	if _, err := validateTarget(target, hostOf(server), false); err == nil || !strings.Contains(err.Error(), "authorized_scope") {
		t.Fatalf("missing authorization must be rejected: %v", err)
	}
	if _, err := validateTarget(target, []string{"example.com"}, true); err == nil || !strings.Contains(err.Error(), "allowed_hosts") {
		t.Fatalf("host outside allowlist must be rejected: %v", err)
	}
	if _, err := validateTarget("file:///etc/passwd", hostOf(server), true); err == nil {
		t.Fatal("non-http scheme must be rejected")
	}
	if _, err := validateTarget(target, hostOf(server), true); err != nil {
		t.Fatalf("valid target rejected: %v", err)
	}
}

func TestProbeCollectsHeadersAndTitle(t *testing.T) {
	server := testServer(t)
	defer server.Close()
	result, err := handle(context.Background(), "http_probe", mustJSON(map[string]any{
		"url": server.URL + "/", "allowed_hosts": hostOf(server), "authorized_scope": true, "max_bytes": 4096,
	}))
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{`"status":200`, "Werkzeug", "Demo Blog", "session"} {
		if !strings.Contains(result, expected) {
			t.Fatalf("probe result missing %q: %s", expected, result)
		}
	}
}

func TestEnumeratePathsReportsEveryStatus(t *testing.T) {
	server := testServer(t)
	defer server.Close()
	result, err := handle(context.Background(), "enumerate_paths", mustJSON(map[string]any{
		"base_url": server.URL + "/", "paths": []string{"/", "/about", "/admin", "/missing"},
		"allowed_hosts": hostOf(server), "authorized_scope": true,
	}))
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Results []observation `json:"results"`
	}
	if err := json.Unmarshal([]byte(result), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Results) != 4 {
		t.Fatalf("expected 4 results, got %d", len(payload.Results))
	}
	statuses := map[int]int{}
	for _, item := range payload.Results {
		statuses[item.Status]++
	}
	if statuses[200] < 3 || statuses[404] < 1 {
		t.Fatalf("unexpected status distribution: %#v", statuses)
	}
}

func TestExtractSurfaceBuildsAttackSurface(t *testing.T) {
	server := testServer(t)
	defer server.Close()
	result, err := handle(context.Background(), "extract_surface", mustJSON(map[string]any{
		"url": server.URL + "/", "allowed_hosts": hostOf(server), "authorized_scope": true,
	}))
	if err != nil {
		t.Fatal(err)
	}
	var payload surface
	if err := json.Unmarshal([]byte(result), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Title != "Demo Blog" || payload.Generator != "Flask 3.0" {
		t.Fatalf("unexpected identity: %#v", payload)
	}
	if len(payload.Forms) != 1 || payload.Forms[0].Action != "/search" || payload.Forms[0].Method != "POST" {
		t.Fatalf("unexpected forms: %#v", payload.Forms)
	}
	if len(payload.Forms[0].Inputs) != 2 {
		t.Fatalf("unexpected form inputs: %#v", payload.Forms[0].Inputs)
	}
	foundParts := map[string]bool{}
	for _, part := range payload.Frameworks {
		foundParts[part] = true
	}
	if !foundParts["Python/Flask"] && !foundParts["Werkzeug/Python"] {
		t.Fatalf("expected Python framework fingerprint, got %#v", payload.Frameworks)
	}
	if len(payload.SecuritySignals) == 0 {
		t.Fatal("expected missing security header signals")
	}
	if len(payload.Parameters) < 2 {
		t.Fatalf("expected extracted parameters, got %#v", payload.Parameters)
	}
}

func TestHandleRejectsUnknownTool(t *testing.T) {
	if _, err := handle(context.Background(), "nope", json.RawMessage(`{}`)); err == nil {
		t.Fatal("unknown tool must fail")
	}
}

func mustJSON(value any) json.RawMessage {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return data
}
