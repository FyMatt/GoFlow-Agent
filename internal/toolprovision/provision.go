// Package toolprovision downloads optional external security tools into the
// installation directory so a fresh GoFlow deployment works without manual
// setup. Provisioning is best-effort: failures are logged and never block the
// server from starting.
package toolprovision

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// DefaultNucleiVersion pins the nuclei release used for automatic provisioning.
const DefaultNucleiVersion = "3.11.1"

const provisionerUserAgent = "GoFlow-ToolProvision/1.0"

var downloadAttempt = func(ctx context.Context, url string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", provisionerUserAgent)
	client := &http.Client{Timeout: 10 * time.Minute}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: unexpected status %d", url, response.StatusCode)
	}
	return io.ReadAll(io.LimitReader(response.Body, 256<<20))
}

// downloader retries transient network failures so first-run provisioning is
// resilient on flaky connections.
var downloader = func(ctx context.Context, url string) ([]byte, error) {
	var lastErr error
	backoff := 2 * time.Second
	for attempt := 0; attempt < 3; attempt++ {
		data, err := downloadAttempt(ctx, url)
		if err == nil {
			return data, nil
		}
		lastErr = err
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(backoff):
		}
		backoff *= 2
	}
	return nil, lastErr
}

// NucleiPath returns the bundled nuclei location for an installation root.
func NucleiPath(installRoot string) string {
	name := "nuclei"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(installRoot, "tools", name)
}

// EnsureNuclei downloads the pinned nuclei release when it is missing.
// The nuclei.exe entry is larger than 128 MiB, so extraction keeps a generous cap.
func EnsureNuclei(ctx context.Context, installRoot, version string) (string, error) {
	if strings.TrimSpace(installRoot) == "" {
		return "", errors.New("install root is required")
	}
	version = strings.TrimSpace(version)
	if version == "" {
		version = DefaultNucleiVersion
	}
	target := NucleiPath(installRoot)
	if info, err := os.Stat(target); err == nil && !info.IsDir() {
		return target, nil
	}
	if runtime.GOOS != "windows" {
		return "", fmt.Errorf("automatic nuclei provisioning is only supported on windows")
	}
	url := strings.TrimSpace(os.Getenv("GOFLOW_NUCLEI_DOWNLOAD_URL"))
	if url == "" {
		url = fmt.Sprintf("https://github.com/projectdiscovery/nuclei/releases/download/v%s/nuclei_%s_windows_amd64.zip", version, version)
	} else {
		url = strings.ReplaceAll(url, "{version}", version)
	}
	archive, err := downloader(ctx, url)
	if err != nil {
		return "", err
	}
	binary, err := extractNuclei(archive)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", fmt.Errorf("create tools directory: %w", err)
	}
	if err := writeAtomic(target, binary, 0o755); err != nil {
		return "", fmt.Errorf("install nuclei: %w", err)
	}
	return target, nil
}

// NmapPath returns the bundled nmap location for an installation root.
func NmapPath(installRoot string) string {
	name := "nmap"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(installRoot, "tools", "nmap", name)
}

// EnsureNmap downloads and extracts the pinned nmap zip when it is missing.
func EnsureNmap(ctx context.Context, installRoot string) (string, error) {
	if strings.TrimSpace(installRoot) == "" {
		return "", errors.New("install root is required")
	}
	target := NmapPath(installRoot)
	if info, err := os.Stat(target); err == nil && !info.IsDir() {
		return target, nil
	}
	if runtime.GOOS != "windows" {
		return "", fmt.Errorf("automatic nmap provisioning is only supported on windows")
	}
	url := strings.TrimSpace(os.Getenv("GOFLOW_NMAP_DOWNLOAD_URL"))
	if url == "" {
		url = "https://nmap.org/dist/nmap-7.92-win32.zip"
	}
	archive, err := downloader(ctx, url)
	if err != nil {
		return "", err
	}
	if err := extractZipInto(archive, filepath.Join(installRoot, "tools", "nmap")); err != nil {
		return "", err
	}
	if info, err := os.Stat(target); err != nil || info.IsDir() {
		return "", errors.New("nmap.exe not found in archive")
	}
	return target, nil
}

func extractZipInto(archive []byte, destination string) error {
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	if err := os.MkdirAll(destination, 0o755); err != nil {
		return fmt.Errorf("create tool directory: %w", err)
	}
	base := filepath.Clean(destination)
	for _, file := range reader.File {
		name := filepath.Clean(file.Name)
		if strings.HasPrefix(name, "..") || filepath.IsAbs(name) {
			continue
		}
		// Archives often wrap everything in a single top-level directory; strip it.
		parts := strings.Split(name, string(filepath.Separator))
		if len(parts) > 1 {
			name = filepath.Join(parts[1:]...)
		}
		if name == "" || name == "." {
			continue
		}
		target := filepath.Join(base, name)
		if !strings.HasPrefix(target, base+string(filepath.Separator)) {
			continue
		}
		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		handle, err := file.Open()
		if err != nil {
			return fmt.Errorf("open archive entry: %w", err)
		}
		data, readErr := io.ReadAll(io.LimitReader(handle, 128<<20))
		handle.Close()
		if readErr != nil {
			return readErr
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// StartBackground provisions missing tools without blocking startup.
func StartBackground(ctx context.Context, installRoot string, logf func(string, ...any)) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("GOFLOW_AUTO_PROVISION_TOOLS")), "false") {
		return
	}
	if strings.TrimSpace(installRoot) == "" || runtime.GOOS != "windows" {
		return
	}
	if info, err := os.Stat(NucleiPath(installRoot)); err == nil && !info.IsDir() {
		return
	}
	go func() {
		runCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		defer cancel()
		logf("external tools: provisioning nuclei %s", DefaultNucleiVersion)
		path, err := EnsureNuclei(runCtx, installRoot, DefaultNucleiVersion)
		if err != nil {
			logf("external tools: nuclei provisioning skipped: %v", err)
			return
		}
		logf("external tools: nuclei ready at %s", path)
	}()
}

func extractNuclei(archive []byte) ([]byte, error) {
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, fmt.Errorf("open nuclei archive: %w", err)
	}
	for _, file := range reader.File {
		if file.FileInfo().IsDir() {
			continue
		}
		name := strings.ToLower(filepath.Base(file.Name))
		if name != "nuclei.exe" && name != "nuclei" {
			continue
		}
		handle, err := file.Open()
		if err != nil {
			return nil, fmt.Errorf("open nuclei entry: %w", err)
		}
		defer handle.Close()
		data, err := io.ReadAll(io.LimitReader(handle, 512<<20))
		if err != nil {
			return nil, fmt.Errorf("read nuclei entry: %w", err)
		}
		return data, nil
	}
	return nil, errors.New("nuclei binary not found in archive")
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	temp := path + ".tmp"
	if err := os.WriteFile(temp, data, mode); err != nil {
		return err
	}
	if err := os.Rename(temp, path); err != nil {
		os.Remove(temp)
		return err
	}
	return nil
}
