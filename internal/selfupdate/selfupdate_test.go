package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestParseChecksum(t *testing.T) {
	digest := strings.Repeat("a", 64)
	got, err := parseChecksum(bufio.NewScanner(strings.NewReader("ignored  other.zip\n"+digest+"  *archive.zip\n")), "archive.zip")
	if err != nil || got != digest {
		t.Fatalf("parse checksum = %q, %v", got, err)
	}
	if _, err := parseChecksum(bufio.NewScanner(strings.NewReader("abc  archive.zip\n")), "archive.zip"); err == nil {
		t.Fatal("expected invalid checksum length to fail")
	}
	if _, err := parseChecksum(bufio.NewScanner(strings.NewReader("zzzz  archive.zip\n")), "archive.zip"); err == nil {
		t.Fatal("expected invalid checksum hex to fail")
	}
	if _, err := parseChecksum(bufio.NewScanner(strings.NewReader(digest+"  other.zip\n")), "archive.zip"); err == nil {
		t.Fatal("expected missing archive entry to fail")
	}
}

func TestExtractZipRejectsTraversal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.zip")
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	file, err := writer.Create("../escape.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("bad")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buffer.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "extract")
	if err := os.MkdirAll(destination, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := extractArchive(path, destination); err == nil {
		t.Fatal("expected zip traversal to be rejected")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(destination), "escape.txt")); !os.IsNotExist(err) {
		t.Fatal("traversal entry escaped extraction directory")
	}
}

func TestExtractTarGzRejectsSymlink(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.tar.gz")
	var buffer bytes.Buffer
	gzipWriter := gzip.NewWriter(&buffer)
	tarWriter := tar.NewWriter(gzipWriter)
	if err := tarWriter.WriteHeader(&tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "target", Mode: 0o777}); err != nil {
		t.Fatal(err)
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buffer.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "extract")
	if err := os.MkdirAll(destination, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := extractArchive(path, destination); err == nil {
		t.Fatal("expected tar symlink entry to be rejected")
	}
}

func TestDownloadVerifyExtractReleaseArchive(t *testing.T) {
	top := "goflow-agent_9.9.9_test"
	exeName := executableName()
	var archive bytes.Buffer
	zipWriter := zip.NewWriter(&archive)
	for name, content := range map[string]string{
		top + "/bin/" + exeName:      "new-executable",
		top + "/configs/goflow.yaml": "provider: test\n",
	} {
		file, err := zipWriter.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(archive.Bytes())
	digest := hex.EncodeToString(sum[:])
	archiveName := "goflow-agent_9.9.9_test.zip"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + archiveName:
			_, _ = w.Write(archive.Bytes())
		case "/SHA256SUMS":
			_, _ = w.Write([]byte(digest + "  " + archiveName + "\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	work := t.TempDir()
	destination := filepath.Join(work, archiveName)
	got, err := downloadArchive(context.Background(), server.URL+"/"+archiveName, destination, int64(archive.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := fetchExpectedChecksum(context.Background(), server.URL+"/SHA256SUMS", archiveName)
	if err != nil {
		t.Fatal(err)
	}
	if got != digest || expected != digest {
		t.Fatalf("digest mismatch got=%s expected=%s direct=%s", got, expected, digest)
	}
	extractDir := filepath.Join(work, "extract")
	if err := os.MkdirAll(extractDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := extractArchive(destination, extractDir); err != nil {
		t.Fatal(err)
	}
	root, err := findPayloadRoot(extractDir, archiveName)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(root) != top {
		t.Fatalf("payload root = %s, want %s", root, top)
	}
	data, err := os.ReadFile(filepath.Join(root, "bin", exeName))
	if err != nil || string(data) != "new-executable" {
		t.Fatalf("extracted executable = %q, %v", data, err)
	}
}

func TestActivatePayloadPreservesUserDataAndRestarts(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "install")
	work := filepath.Join(parent, ".goflow-update-test")
	top := filepath.Join(work, "extract", "goflow-agent_9.9.9_"+runtime.GOOS+"_"+runtime.GOARCH)
	exeName := executableName()
	mustWrite := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(filepath.Join(root, "bin", exeName), "old-executable")
	mustWrite(filepath.Join(root, "configs", "providers", "primary.yaml"), "user-provider")
	mustWrite(filepath.Join(root, "configs", "goflow.yaml"), "user-runtime-config")
	mustWrite(filepath.Join(root, "workspace", "notes.txt"), "user-workspace")
	mustWrite(filepath.Join(root, ".env"), "USER_SECRET=kept")
	mustWrite(filepath.Join(root, "skills", "custom.md"), "user-custom-skill")
	mustWrite(filepath.Join(root, "skills", "code-audit", "SKILL.md"), "old-built-in")
	mustWrite(filepath.Join(root, "docs", "released.md"), "old-docs")

	mustWrite(filepath.Join(top, "bin", exeName), "new-executable")
	mustWrite(filepath.Join(top, "configs", "providers", "primary.yaml"), "new-default-provider")
	mustWrite(filepath.Join(top, "configs", "goflow.yaml"), "new-default-config")
	mustWrite(filepath.Join(top, "workspace", "default.txt"), "new-default-workspace")
	mustWrite(filepath.Join(top, "skills", "code-audit", "SKILL.md"), "new-built-in")
	mustWrite(filepath.Join(top, "skills", "new-built-in.md"), "new-skill")
	mustWrite(filepath.Join(top, "docs", "released.md"), "new-docs")
	digestText := func(text string) string {
		sum := sha256.Sum256([]byte(text))
		return hex.EncodeToString(sum[:])
	}
	oldManifest := InstallManifest{
		Schema:  1,
		Version: "1.0.0",
		Files: map[string]string{
			"skills/code-audit/SKILL.md":     digestText("old-built-in"),
			"docs/released.md":               digestText("old-docs"),
			"configs/providers/primary.yaml": digestText("default-provider-before-user-edit"),
			"configs/goflow.yaml":            digestText("default-config-before-user-edit"),
		},
	}
	if err := writeInstallManifest(root, oldManifest); err != nil {
		t.Fatal(err)
	}

	plan := Plan{
		WorkDir:        work,
		PayloadRoot:    top,
		InstallRoot:    root,
		BackupPath:     filepath.Join(work, "previous-install"),
		ExecutableName: exeName,
		TargetVersion:  "v9.9.9",
		Arguments:      []string{"web", "--http", "127.0.0.1:18888"},
		WorkingDir:     parent,
	}
	launched := ""
	var launchedArgs []string
	err := activatePayload(plan, func(executable string, args []string, workingDir string) error {
		launched, launchedArgs = executable, append([]string(nil), args...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if launched != filepath.Join(root, "bin", exeName) {
		t.Fatalf("launched executable = %s", launched)
	}
	if strings.Join(launchedArgs, " ") != "web --http 127.0.0.1:18888" {
		t.Fatalf("launched args = %v", launchedArgs)
	}
	read := func(rel string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(data)
	}
	for rel, want := range map[string]string{
		"bin/" + exeName:                 "new-executable",
		"configs/providers/primary.yaml": "user-provider",
		"configs/goflow.yaml":            "user-runtime-config",
		"workspace/notes.txt":            "user-workspace",
		".env":                           "USER_SECRET=kept",
		"skills/custom.md":               "user-custom-skill",
		"skills/code-audit/SKILL.md":     "new-built-in",
		"skills/new-built-in.md":         "new-skill",
		"docs/released.md":               "new-docs",
	} {
		if got := read(rel); got != want {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "workspace", "default.txt")); !os.IsNotExist(err) {
		t.Error("new default workspace should not overwrite preserved user workspace directory")
	}
	if _, err := os.Stat(filepath.Join(plan.BackupPath, "bin", exeName)); err != nil {
		t.Errorf("backup should retain previous installation: %v", err)
	}
	newManifest, err := readInstallManifest(root)
	if err != nil {
		t.Fatalf("read new install manifest: %v", err)
	}
	if newManifest.Version != "9.9.9" {
		t.Fatalf("manifest version = %q", newManifest.Version)
	}
	if newManifest.Files["skills/code-audit/SKILL.md"] != digestText("new-built-in") {
		t.Fatalf("manifest should record the new shipped baseline: %+v", newManifest.Files["skills/code-audit/SKILL.md"])
	}
	if newManifest.Files["configs/providers/primary.yaml"] != digestText("new-default-provider") {
		t.Fatalf("manifest should keep new release baseline for a preserved modified config: %+v", newManifest.Files["configs/providers/primary.yaml"])
	}
}

func TestActivatePayloadWithoutManifestPreservesExistingFilesConservatively(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "install")
	work := filepath.Join(parent, ".goflow-update-test")
	top := filepath.Join(work, "extract", "payload")
	exeName := executableName()
	mustWrite := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(filepath.Join(root, "bin", exeName), "old-executable")
	mustWrite(filepath.Join(root, "skills", "code-audit", "SKILL.md"), "user-edited-builtin")
	mustWrite(filepath.Join(root, "configs", "goflow.yaml"), "user-config")
	mustWrite(filepath.Join(root, "docs", "guide.md"), "user-edited-doc")
	mustWrite(filepath.Join(top, "bin", exeName), "new-executable")
	mustWrite(filepath.Join(top, "skills", "code-audit", "SKILL.md"), "new-default")
	mustWrite(filepath.Join(top, "configs", "goflow.yaml"), "new-default-config")
	mustWrite(filepath.Join(top, "docs", "guide.md"), "new-default-doc")
	mustWrite(filepath.Join(top, "skills", "new-builtin.md"), "new-builtin")
	plan := Plan{TargetVersion: "v2.0.0", WorkDir: work, PayloadRoot: top, InstallRoot: root, BackupPath: filepath.Join(work, "previous-install"), ExecutableName: exeName}
	if err := activatePayload(plan, func(string, []string, string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]string{
		"skills/code-audit/SKILL.md": "user-edited-builtin",
		"configs/goflow.yaml":        "user-config",
		"docs/guide.md":              "user-edited-doc",
		"skills/new-builtin.md":      "new-builtin",
		"bin/" + exeName:             "new-executable",
	} {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil || string(data) != want {
			t.Errorf("%s = %q, %v; want %q", rel, data, err, want)
		}
	}
	manifest, err := readInstallManifest(root)
	if err != nil || manifest.Version != "2.0.0" {
		t.Fatalf("new baseline manifest missing or wrong: %+v, %v", manifest, err)
	}
}

func TestActivatePayloadRollsBackOnLaunchFailure(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "install")
	work := filepath.Join(parent, ".goflow-update-test")
	top := filepath.Join(work, "extract", "payload")
	exeName := executableName()
	for path, content := range map[string]string{
		filepath.Join(root, "bin", exeName): "old-executable",
		filepath.Join(top, "bin", exeName):  "new-executable",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	plan := Plan{WorkDir: work, PayloadRoot: top, InstallRoot: root, BackupPath: filepath.Join(work, "previous-install"), ExecutableName: exeName}
	err := activatePayload(plan, func(string, []string, string) error { return errors.New("launch failed") })
	if err == nil {
		t.Fatal("expected launch failure")
	}
	data, readErr := os.ReadFile(filepath.Join(root, "bin", exeName))
	if readErr != nil || string(data) != "old-executable" {
		t.Fatalf("rollback did not restore previous executable: %q, %v", data, readErr)
	}
}

func TestValidateOptionsRejectsSourceCheckoutAndInsecureURL(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	opts := Options{
		InstallRoot:   root,
		Executable:    filepath.Join(root, "bin", executableName()),
		TargetVersion: "9.9.9",
		ArchiveName:   "goflow-agent_9.9.9_test.zip",
		ArchiveURL:    "https://example.com/archive.zip",
		ChecksumsURL:  "https://example.com/SHA256SUMS",
		ParentPID:     123,
	}
	if err := ValidateOptions(opts); err == nil || !strings.Contains(err.Error(), "source checkout") {
		t.Fatalf("expected source checkout rejection, got %v", err)
	}
	if err := os.Remove(filepath.Join(root, ".git")); err != nil {
		t.Fatal(err)
	}
	if err := ValidateOptions(opts); err != nil {
		t.Fatalf("release layout should validate: %v", err)
	}
	opts.ArchiveURL = "http://example.com/archive.zip"
	if err := ValidateOptions(opts); err == nil {
		t.Fatal("expected non-loopback HTTP download to be rejected")
	}
	opts.ArchiveURL = "http://127.0.0.1:12345/archive.zip"
	if err := ValidateOptions(opts); err != nil {
		t.Fatalf("loopback HTTP should be allowed for local fixtures: %v", err)
	}
}
