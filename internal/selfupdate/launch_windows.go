//go:build windows

package selfupdate

import (
	"os/exec"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func detachedCommand(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS,
	}
	return cmd
}

func detachedLaunch(executable string, args []string, workingDir string) error {
	cmd := exec.Command(executable, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	if strings.TrimSpace(workingDir) != "" {
		cmd.Dir = workingDir
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
