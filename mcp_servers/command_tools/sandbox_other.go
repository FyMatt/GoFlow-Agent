//go:build !windows

package main

import (
	"os/exec"
)

func sandboxCommand(string, []string, string) (*exec.Cmd, func(), error) {
	return nil, func() {}, nil
}
