//go:build !windows

package selfupdate

import (
	"errors"
	"fmt"
	"syscall"
	"time"
)

func waitForProcessExit(pid int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for GoFlow process %d to exit", pid)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
