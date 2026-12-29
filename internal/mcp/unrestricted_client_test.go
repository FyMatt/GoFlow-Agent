package mcp

import (
	"strings"
	"testing"
	"time"

	"github.com/FyMatt/GoFlow-Agent/internal/config"
)

func TestCloneForUnrestrictedRemovesWorkspaceNetworkAndIsolationBoundaries(t *testing.T) {
	client := NewClient(config.MCPServerRef{
		Name:            "command_tools",
		Command:         "go",
		Enabled:         true,
		Timeout:         time.Minute,
		WorkspaceRoot:   "/workspace/example",
		NetworkDisabled: true,
		Isolation:       "native_strong",
		EnvAllowlist:    []string{"PATH"},
	})
	unrestricted := client.cloneForUnrestricted()
	if unrestricted == nil {
		t.Fatal("missing unrestricted clone")
	}
	if unrestricted.workspaceRoot != "/workspace/example" {
		t.Fatalf("relative path base changed: %q", unrestricted.workspaceRoot)
	}
	if unrestricted.networkDisabled || unrestricted.isolation != "none" {
		t.Fatalf("unrestricted clone retained sandbox/network limits: network=%v isolation=%q", unrestricted.networkDisabled, unrestricted.isolation)
	}
	found := false
	for _, item := range unrestricted.env {
		if item == "GOFLOW_UNRESTRICTED=1" {
			found = true
		}
		if strings.HasPrefix(item, "GOFLOW_NETWORK_DISABLED=") {
			t.Fatalf("unrestricted clone retained network-disabled environment: %q", item)
		}
	}
	if !found {
		t.Fatalf("unrestricted env marker missing: %#v", unrestricted.env)
	}
}
