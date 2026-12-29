package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestToolCatalogIsComplete(t *testing.T) {
	tools := builtinTools()
	want := map[string]bool{
		"serial_list_ports": true, "serial_open": true, "serial_write": true, "serial_read": true,
		"serial_expect": true, "serial_close": true, "serial_sessions": true,
	}
	if len(tools) != len(want) {
		t.Fatalf("unexpected tool count: %d", len(tools))
	}
	for _, item := range tools {
		if !want[item.Name] {
			t.Fatalf("unexpected tool %s", item.Name)
		}
		if item.Kind != "read" && item.Kind != "exec" {
			t.Fatalf("tool %s has invalid kind %q", item.Name, item.Kind)
		}
		var schema map[string]any
		if err := json.Unmarshal(item.InputSchema, &schema); err != nil {
			t.Fatalf("tool %s schema is invalid: %v", item.Name, err)
		}
	}
}

func TestManagerRejectsInvalidArguments(t *testing.T) {
	manager := newSessionManager()
	cases := []struct {
		name string
		args string
		want string
	}{
		{"serial_open", `{"port":"ttyS0"}`, "port must look like"},
		{"serial_open", `{"port":"COM3","baud_rate":10}`, "baud_rate"},
		{"serial_open", `{"port":"COM3","parity":"weird"}`, "parity"},
		{"serial_read", `{"port":"COM9"}`, "is not open"},
		{"serial_expect", `{"port":"COM9","pattern":"[","timeout_ms":100}`, "regular expression"},
		{"serial_write", `{"port":"COM9","data":""}`, "data must be"},
		{"unknown", `{}`, "unknown serial tool"},
	}
	for _, test := range cases {
		_, err := manager.handle(context.Background(), test.name, json.RawMessage(test.args))
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%s %s: expected error containing %q, got %v", test.name, test.args, test.want, err)
		}
	}
}

func TestListSessionsStartsEmpty(t *testing.T) {
	manager := newSessionManager()
	content, err := manager.handle(context.Background(), "serial_sessions", nil)
	if err != nil {
		t.Fatalf("list_sessions: %v", err)
	}
	var payload struct {
		Sessions []map[string]any `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(content), &payload); err != nil {
		t.Fatalf("decode sessions: %v", err)
	}
	if len(payload.Sessions) != 0 {
		t.Fatalf("expected no sessions, got %#v", payload.Sessions)
	}
}

func TestCloseUnknownSessionIsIdempotent(t *testing.T) {
	manager := newSessionManager()
	content, err := manager.handle(context.Background(), "serial_close", json.RawMessage(`{"port":"COM4"}`))
	if err != nil {
		t.Fatalf("close_port: %v", err)
	}
	if !strings.Contains(content, "not_open") {
		t.Fatalf("unexpected close result: %s", content)
	}
}

func TestPrintableTextEscapesControlBytes(t *testing.T) {
	got := printableText([]byte{'O', 'K', '\r', '\n', 0x00, 0x1b, 'Z'})
	if !strings.Contains(got, "OK") || !strings.Contains(got, `\x00`) || !strings.Contains(got, `\x1b`) {
		t.Fatalf("unexpected printable text: %q", got)
	}
}

func TestExpectRequiresOpenSession(t *testing.T) {
	manager := newSessionManager()
	if _, err := manager.handle(context.Background(), "serial_expect", json.RawMessage(`{"port":"COM7","pattern":"login:"}`)); err == nil || !strings.Contains(err.Error(), "not open") {
		t.Fatalf("expected not-open error, got %v", err)
	}
}
