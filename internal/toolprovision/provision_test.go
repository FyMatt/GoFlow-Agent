package toolprovision

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func buildZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	buffer := &bytes.Buffer{}
	writer := zip.NewWriter(buffer)
	for name, data := range files {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func withDownloader(t *testing.T, payload []byte, called *int) {
	t.Helper()
	previous := downloader
	downloader = func(ctx context.Context, url string) ([]byte, error) {
		if called != nil {
			*called++
		}
		return payload, nil
	}
	t.Cleanup(func() { downloader = previous })
}

func TestEnsureNucleiInstallsBinaryFromArchive(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("automatic provisioning is windows-only")
	}
	installRoot := t.TempDir()
	archive := buildZip(t, map[string][]byte{
		"nuclei_3.11.1_windows_amd64/nuclei.exe": []byte("fake-nuclei"),
	})
	withDownloader(t, archive, nil)
	path, err := EnsureNuclei(context.Background(), installRoot, "3.11.1")
	if err != nil {
		t.Fatalf("EnsureNuclei: %v", err)
	}
	want := filepath.Join(installRoot, "tools", "nuclei.exe")
	if path != want {
		t.Fatalf("unexpected path: got %q want %q", path, want)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "fake-nuclei" {
		t.Fatalf("installed binary mismatch: %q err=%v", data, err)
	}
}

func TestEnsureNucleiSkipsExistingBinary(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("automatic provisioning is windows-only")
	}
	installRoot := t.TempDir()
	target := NucleiPath(installRoot)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("existing"), 0o755); err != nil {
		t.Fatal(err)
	}
	calls := 0
	withDownloader(t, nil, &calls)
	if _, err := EnsureNuclei(context.Background(), installRoot, ""); err != nil {
		t.Fatalf("EnsureNuclei: %v", err)
	}
	if calls != 0 {
		t.Fatalf("existing binary must not trigger a download, got %d", calls)
	}
}

func TestEnsureNucleiRejectsArchiveWithoutBinary(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("automatic provisioning is windows-only")
	}
	withDownloader(t, buildZip(t, map[string][]byte{"readme.txt": []byte("x")}), nil)
	if _, err := EnsureNuclei(context.Background(), t.TempDir(), "3.11.1"); err == nil {
		t.Fatal("archive without nuclei.exe must fail")
	}
}

func TestStartBackgroundRespectsDisableSwitch(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("automatic provisioning is windows-only")
	}
	t.Setenv("GOFLOW_AUTO_PROVISION_TOOLS", "false")
	calls := 0
	withDownloader(t, nil, &calls)
	StartBackground(context.Background(), t.TempDir(), nil)
	if calls != 0 {
		t.Fatal("disabled provisioning must not download")
	}
}

func TestDownloaderRetriesTransientFailures(t *testing.T) {
	attempts := 0
	previous := downloadAttempt
	downloadAttempt = func(ctx context.Context, url string) ([]byte, error) {
		attempts++
		if attempts < 3 {
			return nil, errors.New("temporary network error")
		}
		return []byte("payload"), nil
	}
	t.Cleanup(func() { downloadAttempt = previous })
	data, err := downloader(context.Background(), "https://example.com/nuclei.zip")
	if err != nil || string(data) != "payload" {
		t.Fatalf("expected retry to succeed, got %q err=%v", data, err)
	}
	if attempts != 3 {
		t.Fatalf("expected 3 attempts, got %d", attempts)
	}
}

func TestEnsureNmapExtractsArchive(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("automatic provisioning is windows-only")
	}
	installRoot := t.TempDir()
	archive := buildZip(t, map[string][]byte{
		"nmap-7.92/nmap.exe":          []byte("fake-nmap"),
		"nmap-7.92/nselib/data/x.txt": []byte("data"),
	})
	withDownloader(t, archive, nil)
	path, err := EnsureNmap(context.Background(), installRoot)
	if err != nil {
		t.Fatalf("EnsureNmap: %v", err)
	}
	want := filepath.Join(installRoot, "tools", "nmap", "nmap.exe")
	if path != want {
		t.Fatalf("unexpected path: got %q want %q", path, want)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "fake-nmap" {
		t.Fatalf("installed nmap mismatch: %q err=%v", data, err)
	}
	if _, err := os.Stat(filepath.Join(installRoot, "tools", "nmap", "nselib", "data", "x.txt")); err != nil {
		t.Fatalf("archive data files should be preserved: %v", err)
	}
}

func TestEnsureNmapSkipsExistingInstall(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("automatic provisioning is windows-only")
	}
	installRoot := t.TempDir()
	target := NmapPath(installRoot)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("existing"), 0o755); err != nil {
		t.Fatal(err)
	}
	calls := 0
	withDownloader(t, nil, &calls)
	if _, err := EnsureNmap(context.Background(), installRoot); err != nil {
		t.Fatalf("EnsureNmap: %v", err)
	}
	if calls != 0 {
		t.Fatalf("existing install must not download, got %d", calls)
	}
}
