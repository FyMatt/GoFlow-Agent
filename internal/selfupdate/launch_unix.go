//go:build !windows

package selfupdate

import (
	"os/exec"
	"strings"
	"syscall"
)

func detachedCommand(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd
}

func detachedLaunch(executable string, args []string, workingDir string) error {
	cmd := exec.Command(executable, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if strings.TrimSpace(workingDir) != "" {
		cmd.Dir = workingDir
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
