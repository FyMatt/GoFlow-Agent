//go:build windows

package selfupdate

import (
	"fmt"
	"time"

	"golang.org/x/sys/windows"
)

func waitForProcessExit(pid int, timeout time.Duration) error {
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		// The process already exited or is inaccessible. In either case there
		// is nothing left for the helper to wait for.
		return nil
	}
	defer windows.CloseHandle(handle)
	deadline := time.Now().Add(timeout)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fmt.Errorf("timed out waiting for GoFlow process %d to exit", pid)
		}
		waitMillis := uint32(250)
		if remaining < 250*time.Millisecond {
			waitMillis = uint32(remaining / time.Millisecond)
		}
		result, waitErr := windows.WaitForSingleObject(handle, waitMillis)
		if waitErr != nil {
			return waitErr
		}
		if result == windows.WAIT_OBJECT_0 {
			return nil
		}
	}
}
