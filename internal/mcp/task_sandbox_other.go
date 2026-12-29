//go:build !windows

package mcp

import (
	"github.com/FyMatt/GoFlow-Agent/internal/config"
	"github.com/FyMatt/GoFlow-Agent/pkg/schema"
)

func prepareTaskSandboxEnv(string, config.MCPServerRef, schema.TaskWorkspaceScope) ([]string, func() error, error) {
	return nil, nil, nil
}
