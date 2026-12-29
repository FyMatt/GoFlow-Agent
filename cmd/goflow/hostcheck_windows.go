//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// logHostCapabilities records the token identity and a directory-creation probe
// at startup. Staging creation failed with access-denied even in a fresh
// directory, so the launch token needs to be visible in the service log.
func logHostCapabilities(runtimeHome string) {

	lines := []string{fmt.Sprintf("%s pid=%d", time.Now().UTC().Format(time.RFC3339), os.Getpid())}
	token := windows.GetCurrentProcessToken()
	restricted, restrictedErr := token.IsRestricted()
	lines = append(lines, fmt.Sprintf("restricted=%v restricted_err=%v elevated=%v", restricted, restrictedErr, token.IsElevated()))
	if user, userErr := token.GetTokenUser(); userErr == nil && user != nil {
		lines = append(lines, "user="+user.User.Sid.String())
	}
	if groups, groupErr := token.GetTokenGroups(); groupErr == nil && groups != nil {
		for _, group := range groups.AllGroups() {
			lines = append(lines, "group="+group.Sid.String())
		}
	}
	probes := []string{
		filepath.Join(os.TempDir(), "goflow-probe-temp"),
		filepath.Join(runtimeHome, "task-staging", "goflow-probe-runtime"),
	}
	for _, probe := range probes {
		err := os.MkdirAll(probe, 0o700)
		if err == nil {
			_ = os.Remove(probe)
		}
		lines = append(lines, fmt.Sprintf("mkdir %s ok=%v err=%v", probe, err == nil, err))
	}
	fmt.Println("hostcheck:", strings.Join(lines, " | "))
}
