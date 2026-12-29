// Package selfupdate implements checksum-verified, user-initiated in-app
// updates for GoFlow release archives. The running process downloads and
// stages the archive, then hands the directory swap to a detached copy of
// itself so Windows can release the running executable before replacement.
package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	HelperCommand       = "__goflow-self-update-apply"
	maxChecksumsBytes   = 1 << 20
	maxArchiveBytes     = 512 << 20
	maxExtractBytes     = 2 << 30
	maxExtractFiles     = 100000
	statusWriteEvery    = 350 * time.Millisecond
	defaultHTTPTimeout  = 15 * time.Minute
	InstallManifestName = ".goflow-install-manifest.json"
)

// InstallManifest records the hashes of files shipped by the release. During
// an update, a file whose current hash differs from this baseline is treated
// as user-modified and is preserved instead of being reset to new defaults.
type InstallManifest struct {
	Schema  int               `json:"schema"`
	Version string            `json:"version"`
	Files   map[string]string `json:"files"`
}

// State is the persisted update progress shown by the settings page. It is
// stored outside the installation directory so it survives the restart.
type State struct {
	Phase           string `json:"phase"`
	Message         string `json:"message,omitempty"`
	CurrentVersion  string `json:"current_version,omitempty"`
	TargetVersion   string `json:"target_version,omitempty"`
	ArchiveName     string `json:"archive_name,omitempty"`
	ArchiveSHA256   string `json:"archive_sha256,omitempty"`
	BackupPath      string `json:"backup_path,omitempty"`
	InstalledAt     string `json:"installed_at,omitempty"`
	UpdatedAt       string `json:"updated_at"`
	DownloadedBytes int64  `json:"downloaded_bytes,omitempty"`
	TotalBytes      int64  `json:"total_bytes,omitempty"`
}

// Options describes one update initiated from the running installation.
type Options struct {
	CurrentVersion string
	TargetVersion  string
	ArchiveName    string
	ArchiveURL     string
	ChecksumsURL   string
	ArchiveSize    int64
	InstallRoot    string
	DataRoot       string
	Executable     string
	Arguments      []string
	WorkingDir     string
	ParentPID      int
}

// Plan is written beside the staged payload and consumed by the detached
// helper after the original process exits.
type Plan struct {
	WorkDir        string   `json:"work_dir"`
	ArchivePath    string   `json:"archive_path"`
	ExtractDir     string   `json:"extract_dir"`
	PayloadRoot    string   `json:"payload_root"`
	InstallRoot    string   `json:"install_root"`
	BackupPath     string   `json:"backup_path"`
	ExecutableName string   `json:"executable_name"`
	Arguments      []string `json:"arguments"`
	WorkingDir     string   `json:"working_dir"`
	ParentPID      int      `json:"parent_pid"`
	StatusPath     string   `json:"status_path"`
	CurrentVersion string   `json:"current_version"`
	TargetVersion  string   `json:"target_version"`
}

// StatusDir returns the per-user directory used for durable update state.
func StatusDir() string {
	if configured := strings.TrimSpace(os.Getenv("GOFLOW_UPDATE_STATUS_DIR")); configured != "" {
		return configured
	}
	if cache, err := os.UserCacheDir(); err == nil && strings.TrimSpace(cache) != "" {
		return filepath.Join(cache, "GoFlow", "updates")
	}
	return filepath.Join(os.TempDir(), "goflow-updates")
}

func statusPath() string {
	return filepath.Join(StatusDir(), "status.json")
}

// ReadStatus returns the last durable update state, or a fresh idle state.
func ReadStatus(currentVersion string) State {
	data, err := os.ReadFile(statusPath())
	if err != nil {
		return State{Phase: "idle", CurrentVersion: currentVersion}
	}
	var state State
	if json.Unmarshal(data, &state) != nil || strings.TrimSpace(state.Phase) == "" {
		return State{Phase: "idle", CurrentVersion: currentVersion}
	}
	return state
}

// WriteStatus atomically replaces the durable status file.
func WriteStatus(state State) error {
	state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	dir := StatusDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".status-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, statusPath()); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// ValidateOptions checks that this is a release-layout installation that the
// helper can safely replace. Source checkouts and go run temporary binaries are
// deliberately rejected.
func ValidateOptions(opts Options) error {
	root, err := cleanAbsolute(opts.InstallRoot)
	if err != nil {
		return fmt.Errorf("invalid installation root: %w", err)
	}
	if isFilesystemRoot(root) {
		return errors.New("refusing to replace a filesystem root")
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
		return errors.New("in-app update is unavailable for a source checkout; use a packaged release archive")
	}
	exe, err := cleanAbsolute(opts.Executable)
	if err != nil {
		return fmt.Errorf("resolve running executable: %w", err)
	}
	if resolved, evalErr := filepath.EvalSymlinks(exe); evalErr == nil && resolved != "" {
		exe = resolved
	}
	expected := filepath.Join(root, "bin", executableName())
	if !samePath(exe, expected) {
		return fmt.Errorf("in-app update requires the packaged executable at %s (running %s)", expected, exe)
	}
	if strings.TrimSpace(opts.TargetVersion) == "" {
		return errors.New("target version is required")
	}
	if strings.TrimSpace(opts.ArchiveName) == "" || strings.TrimSpace(opts.ArchiveURL) == "" || strings.TrimSpace(opts.ChecksumsURL) == "" {
		return errors.New("release is missing the platform archive or SHA256SUMS asset")
	}
	for _, raw := range []string{opts.ArchiveURL, opts.ChecksumsURL} {
		if err := validateDownloadURL(raw); err != nil {
			return err
		}
	}
	if strings.HasPrefix(strings.ToLower(opts.ArchiveName), ".") || filepath.Base(opts.ArchiveName) != opts.ArchiveName {
		return errors.New("release archive name is unsafe")
	}
	if opts.ParentPID <= 0 {
		return errors.New("parent process id is required")
	}
	return nil
}

func validateDownloadURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed == nil || parsed.Host == "" {
		return fmt.Errorf("invalid update download URL")
	}
	if parsed.Scheme == "https" {
		return nil
	}
	if parsed.Scheme == "http" && (parsed.Hostname() == "127.0.0.1" || parsed.Hostname() == "localhost" || parsed.Hostname() == "::1") {
		return nil
	}
	return errors.New("update downloads require HTTPS (HTTP is only accepted for loopback tests)")
}

func executableName() string {
	if runtime.GOOS == "windows" {
		return "goflow.exe"
	}
	return "goflow"
}

func cleanAbsolute(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("path is empty")
	}
	absolute, err := filepath.Abs(filepath.Clean(value))
	if err != nil {
		return "", err
	}
	return absolute, nil
}

func isFilesystemRoot(path string) bool {
	return filepath.Dir(path) == path
}

func samePath(left, right string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(left), filepath.Clean(right))
	}
	return filepath.Clean(left) == filepath.Clean(right)
}

// Apply downloads the release, verifies its SHA-256 checksum, extracts it and
// starts the detached swap helper. Once the helper is running, restart is
// invoked after a short delay so the HTTP response and status can flush.
func Apply(ctx context.Context, opts Options, restart func()) error {
	if err := ValidateOptions(opts); err != nil {
		_ = WriteStatus(State{Phase: "failed", CurrentVersion: opts.CurrentVersion, TargetVersion: opts.TargetVersion, Message: err.Error()})
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		ctx, cancel = context.WithTimeout(ctx, defaultHTTPTimeout)
		defer cancel()
	}
	root := opts.InstallRoot
	parent := filepath.Dir(filepath.Clean(root))
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return failStatus(opts, "create update directory: "+err.Error())
	}
	workDir, err := os.MkdirTemp(parent, ".goflow-update-")
	if err != nil {
		return failStatus(opts, "create update work directory: "+err.Error())
	}
	fail := func(message string) error {
		_ = os.RemoveAll(workDir)
		return failStatus(opts, message)
	}
	extractDir := filepath.Join(workDir, "extract")
	plan := Plan{
		WorkDir:        workDir,
		ArchivePath:    filepath.Join(workDir, opts.ArchiveName),
		ExtractDir:     extractDir,
		InstallRoot:    filepath.Clean(root),
		BackupPath:     filepath.Join(workDir, "previous-install"),
		ExecutableName: executableName(),
		Arguments:      append([]string(nil), opts.Arguments...),
		WorkingDir:     opts.WorkingDir,
		ParentPID:      opts.ParentPID,
		StatusPath:     statusPath(),
		CurrentVersion: opts.CurrentVersion,
		TargetVersion:  opts.TargetVersion,
	}
	state := State{Phase: "downloading", CurrentVersion: opts.CurrentVersion, TargetVersion: opts.TargetVersion, ArchiveName: opts.ArchiveName, TotalBytes: opts.ArchiveSize}
	_ = WriteStatus(state)
	digest, err := downloadArchive(ctx, opts.ArchiveURL, plan.ArchivePath, opts.ArchiveSize, func(done, total int64) {
		state.DownloadedBytes, state.TotalBytes = done, total
		_ = WriteStatus(state)
	})
	if err != nil {
		return fail("download update: " + err.Error())
	}
	state.Phase, state.ArchiveSHA256, state.DownloadedBytes = "verifying", digest, opts.ArchiveSize
	_ = WriteStatus(state)
	expected, err := fetchExpectedChecksum(ctx, opts.ChecksumsURL, opts.ArchiveName)
	if err != nil {
		return fail("verify update: " + err.Error())
	}
	if !strings.EqualFold(expected, digest) {
		return fail(fmt.Sprintf("update checksum mismatch: SHA256SUMS expects %s, downloaded archive is %s", expected, digest))
	}
	state.Phase = "extracting"
	_ = WriteStatus(state)
	if err := os.MkdirAll(extractDir, 0o700); err != nil {
		return fail("create extraction directory: " + err.Error())
	}
	if err := extractArchive(plan.ArchivePath, extractDir); err != nil {
		return fail("extract update: " + err.Error())
	}
	payloadRoot, err := findPayloadRoot(extractDir, opts.ArchiveName)
	if err != nil {
		return fail("validate update payload: " + err.Error())
	}
	plan.PayloadRoot = payloadRoot
	planPath := filepath.Join(workDir, "update-plan.json")
	if err := writePlan(planPath, plan); err != nil {
		return fail("write update plan: " + err.Error())
	}
	helperPath := filepath.Join(workDir, helperExecutableName())
	if err := copyFile(opts.Executable, helperPath, 0o755); err != nil {
		return fail("prepare update helper: " + err.Error())
	}
	cmd := detachedCommand(helperPath, HelperCommand, planPath)
	cmd.Dir = workDir
	if err := cmd.Start(); err != nil {
		return fail("start update helper: " + err.Error())
	}
	_ = cmd.Process.Release()
	state.Phase = "restarting"
	state.Message = "Update downloaded and verified. Restarting to install " + opts.TargetVersion + "."
	_ = WriteStatus(state)
	if restart != nil {
		go func() {
			time.Sleep(650 * time.Millisecond)
			restart()
		}()
	}
	return nil
}

func failStatus(opts Options, message string) error {
	err := errors.New(message)
	state := ReadStatus(opts.CurrentVersion)
	state.Phase = "failed"
	state.Message = message
	state.CurrentVersion = opts.CurrentVersion
	state.TargetVersion = opts.TargetVersion
	_ = WriteStatus(state)
	return err
}

func helperExecutableName() string {
	if runtime.GOOS == "windows" {
		return "goflow-update-helper.exe"
	}
	return "goflow-update-helper"
}

func downloadArchive(ctx context.Context, rawURL, destination string, expectedSize int64, progress func(done, total int64)) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "goflow-agent-self-update/1")
	resp, err := (&http.Client{Timeout: 0}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("server returned HTTP %d", resp.StatusCode)
	}
	total := expectedSize
	if resp.ContentLength > 0 {
		total = resp.ContentLength
	}
	if total > maxArchiveBytes {
		return "", fmt.Errorf("update archive is too large: %d bytes", total)
	}
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	buffer := make([]byte, 64*1024)
	var written int64
	lastReport := time.Time{}
	for {
		n, readErr := resp.Body.Read(buffer)
		if n > 0 {
			written += int64(n)
			if written > maxArchiveBytes {
				return "", fmt.Errorf("update archive exceeds %d bytes", maxArchiveBytes)
			}
			if _, err := file.Write(buffer[:n]); err != nil {
				return "", err
			}
			_, _ = hash.Write(buffer[:n])
			if progress != nil && time.Since(lastReport) >= statusWriteEvery {
				lastReport = time.Now()
				progress(written, total)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", readErr
		}
	}
	if err := file.Sync(); err != nil {
		return "", err
	}
	if expectedSize > 0 && written != expectedSize {
		return "", fmt.Errorf("archive size mismatch: expected %d bytes, received %d", expectedSize, written)
	}
	if progress != nil {
		progress(written, total)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func fetchExpectedChecksum(ctx context.Context, rawURL, archiveName string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "goflow-agent-self-update/1")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("checksum download returned HTTP %d", resp.StatusCode)
	}
	return parseChecksum(bufio.NewScanner(io.LimitReader(resp.Body, maxChecksumsBytes)), archiveName)
}

func parseChecksum(scanner *bufio.Scanner, archiveName string) (string, error) {
	for scanner.Scan() {
		fields := strings.Fields(strings.TrimSpace(scanner.Text()))
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(fields[len(fields)-1], "*")
		name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
		if name != archiveName {
			continue
		}
		digest := strings.ToLower(fields[0])
		if len(digest) != sha256.Size*2 {
			return "", errors.New("checksum entry has invalid SHA-256 length")
		}
		if _, err := hex.DecodeString(digest); err != nil {
			return "", errors.New("checksum entry is not valid hex")
		}
		return digest, nil
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("SHA256SUMS has no entry for %s", archiveName)
}

func extractArchive(archivePath, destination string) error {
	lower := strings.ToLower(archivePath)
	switch {
	case strings.HasSuffix(lower, ".zip"):
		return extractZip(archivePath, destination)
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
		return extractTarGz(archivePath, destination)
	default:
		return errors.New("unsupported release archive format")
	}
}

type extractBudget struct {
	files int
	bytes int64
}

func (b *extractBudget) add(size int64) error {
	b.files++
	if b.files > maxExtractFiles {
		return errors.New("archive contains too many files")
	}
	if size < 0 || b.bytes+size > maxExtractBytes {
		return errors.New("archive exceeds extracted size limit")
	}
	b.bytes += size
	return nil
}

func extractZip(archivePath, destination string) error {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer reader.Close()
	budget := &extractBudget{}
	for _, entry := range reader.File {
		name := entry.Name
		target, err := safeExtractPath(destination, name)
		if err != nil {
			return err
		}
		mode := entry.Mode()
		if mode&os.ModeSymlink != 0 {
			return fmt.Errorf("archive entry is a symbolic link: %s", name)
		}
		if entry.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if !mode.IsRegular() {
			return fmt.Errorf("archive entry is not a regular file: %s", name)
		}
		if err := budget.add(int64(entry.UncompressedSize64)); err != nil {
			return err
		}
		src, err := entry.Open()
		if err != nil {
			return err
		}
		perm := os.FileMode(0o644)
		if mode&0o111 != 0 {
			perm = 0o755
		}
		if strings.Contains(strings.ToLower(filepath.ToSlash(name)), "/bin/") {
			perm = 0o755
		}
		err = writeExtractedFile(target, src, perm)
		_ = src.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func extractTarGz(archivePath, destination string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer file.Close()
	gzipReader, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer gzipReader.Close()
	reader := tar.NewReader(gzipReader)
	budget := &extractBudget{}
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		target, err := safeExtractPath(destination, header.Name)
		if err != nil {
			return err
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := budget.add(header.Size); err != nil {
				return err
			}
			perm := os.FileMode(header.Mode) & 0o777
			if perm == 0 {
				perm = 0o644
			}
			if perm&0o111 != 0 || strings.Contains(strings.ToLower(filepath.ToSlash(header.Name)), "/bin/") {
				perm |= 0o755
			}
			if err := writeExtractedFile(target, io.LimitReader(reader, header.Size), perm); err != nil {
				return err
			}
		default:
			return fmt.Errorf("archive entry has unsupported type: %s", header.Name)
		}
	}
	return nil
}

func safeExtractPath(destination, member string) (string, error) {
	cleaned := strings.TrimSpace(strings.ReplaceAll(member, "\\", "/"))
	if cleaned == "" || cleaned == "." {
		return "", fmt.Errorf("archive entry has an empty name")
	}
	if strings.HasPrefix(cleaned, "/") || (len(cleaned) >= 2 && cleaned[1] == ':') {
		return "", fmt.Errorf("archive entry is absolute: %s", member)
	}
	for _, part := range strings.Split(cleaned, "/") {
		if part == ".." {
			return "", fmt.Errorf("archive entry escapes destination: %s", member)
		}
	}
	root, err := filepath.Abs(destination)
	if err != nil {
		return "", err
	}
	target, err := filepath.Abs(filepath.Join(root, filepath.FromSlash(cleaned)))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("archive entry escapes destination: %s", member)
	}
	return target, nil
}

func writeExtractedFile(target string, reader io.Reader, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(file, reader)
	closeErr := file.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func findPayloadRoot(extractDir, archiveName string) (string, error) {
	expectedTop := strings.TrimSuffix(strings.TrimSuffix(archiveName, ".zip"), ".tar.gz")
	candidates := []string{filepath.Join(extractDir, expectedTop), extractDir}
	entries, err := os.ReadDir(extractDir)
	if err != nil {
		return "", err
	}
	if len(entries) == 1 && entries[0].IsDir() {
		candidates = append([]string{filepath.Join(extractDir, entries[0].Name())}, candidates...)
	}
	for _, candidate := range candidates {
		if _, err := os.Stat(filepath.Join(candidate, "bin", executableName())); err == nil {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("archive does not contain bin/%s", executableName())
}

func writePlan(path string, plan Plan) error {
	data, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

func readPlan(path string) (Plan, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Plan{}, err
	}
	var plan Plan
	if err := json.Unmarshal(data, &plan); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

// RunHelperIfRequested handles the detached helper subcommand. It must be
// called at the very start of main before normal CLI argument processing.
func RunHelperIfRequested(args []string) (bool, int) {
	if len(args) < 2 || args[0] != HelperCommand {
		return false, 0
	}
	if err := runHelper(args[1]); err != nil {
		return true, 1
	}
	return true, 0
}

func runHelper(planPath string) error {
	plan, err := readPlan(planPath)
	if err != nil {
		return err
	}
	state := State{Phase: "applying", CurrentVersion: plan.CurrentVersion, TargetVersion: plan.TargetVersion, ArchiveName: filepath.Base(plan.ArchivePath)}
	if existing, readErr := os.ReadFile(plan.StatusPath); readErr == nil {
		var previous State
		if json.Unmarshal(existing, &previous) == nil {
			if strings.TrimSpace(previous.CurrentVersion) != "" {
				state.CurrentVersion = previous.CurrentVersion
			}
			state.ArchiveSHA256 = previous.ArchiveSHA256
			state.DownloadedBytes = previous.DownloadedBytes
			state.TotalBytes = previous.TotalBytes
		}
	}
	_ = writeStatusTo(plan.StatusPath, state)
	if err := waitForProcessExit(plan.ParentPID, 45*time.Second); err != nil {
		state.Phase, state.Message = "failed", err.Error()
		_ = writeStatusTo(plan.StatusPath, state)
		return err
	}
	state.Phase = "applying"
	state.Message = "Installing " + plan.TargetVersion + " and restarting GoFlow."
	_ = writeStatusTo(plan.StatusPath, state)
	fail := func(err error) error {
		state.Phase = "failed"
		state.Message = err.Error()
		_ = writeStatusTo(plan.StatusPath, state)
		return err
	}
	if err := activatePayload(plan, detachedLaunch); err != nil {
		return fail(err)
	}
	_ = os.Remove(plan.ArchivePath)
	state.Phase = "completed"
	state.Message = "GoFlow updated to " + plan.TargetVersion + " and restarted."
	state.BackupPath = plan.BackupPath
	state.InstalledAt = time.Now().UTC().Format(time.RFC3339)
	state.UpdatedAt = state.InstalledAt
	return writeStatusTo(plan.StatusPath, state)
}

func writeStatusTo(path string, state State) error {
	state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".status-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

type launchFunc func(executable string, args []string, workingDir string) error

func activatePayload(plan Plan, launch launchFunc) error {
	root, err := cleanAbsolute(plan.InstallRoot)
	if err != nil {
		return err
	}
	if isFilesystemRoot(root) {
		return errors.New("refusing to replace a filesystem root")
	}
	if _, err := os.Stat(filepath.Join(plan.PayloadRoot, "bin", plan.ExecutableName)); err != nil {
		return errors.New("staged payload is missing the GoFlow executable")
	}
	if _, err := os.Stat(root); err != nil {
		return fmt.Errorf("inspect current installation: %w", err)
	}
	if _, err := os.Stat(plan.BackupPath); err == nil {
		return errors.New("update backup path already exists")
	}
	oldManifest, _ := readInstallManifest(root)
	if err := renameWithRetry(root, plan.BackupPath); err != nil {
		return fmt.Errorf("move current installation to backup: %w", err)
	}
	restore := func() {
		_ = os.RemoveAll(root)
		_ = renameWithRetry(plan.BackupPath, root)
	}
	if err := renameWithRetry(plan.PayloadRoot, root); err != nil {
		restore()
		return fmt.Errorf("activate staged installation: %w", err)
	}
	shippedManifest, err := buildInstallManifest(root, plan.TargetVersion)
	if err != nil {
		restore()
		return fmt.Errorf("hash staged release files: %w", err)
	}
	if err := preserveUserData(plan.BackupPath, root, oldManifest); err != nil {
		restore()
		return fmt.Errorf("preserve user data during update: %w", err)
	}
	if err := writeInstallManifest(root, shippedManifest); err != nil {
		restore()
		return fmt.Errorf("write installation manifest: %w", err)
	}
	exe := filepath.Join(root, "bin", plan.ExecutableName)
	if err := launch(exe, plan.Arguments, plan.WorkingDir); err != nil {
		restore()
		return fmt.Errorf("restart updated GoFlow: %w", err)
	}
	return nil
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func readInstallManifest(root string) (*InstallManifest, error) {
	data, err := os.ReadFile(filepath.Join(root, InstallManifestName))
	if err != nil {
		return nil, err
	}
	var manifest InstallManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, err
	}
	if manifest.Schema != 1 || manifest.Files == nil {
		return nil, errors.New("unsupported installation manifest")
	}
	return &manifest, nil
}

func buildInstallManifest(root, version string) (InstallManifest, error) {
	manifest := InstallManifest{
		Schema:  1,
		Version: strings.TrimPrefix(strings.TrimSpace(version), "v"),
		Files:   map[string]string{},
	}
	err := filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == InstallManifestName || !info.Mode().IsRegular() {
			return nil
		}
		digest, err := fileSHA256(path)
		if err != nil {
			return err
		}
		manifest.Files[rel] = digest
		return nil
	})
	if err != nil {
		return InstallManifest{}, err
	}
	return manifest, nil
}

func writeInstallManifest(root string, manifest InstallManifest) error {
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(root, InstallManifestName), append(data, '\n'), 0o600)
}

// preserveUserData keeps every user-created file and every file whose content
// differs from the old release baseline. Unmodified shipped files are left to
// the new payload, so real application and built-in resource updates still
// apply. If an older installation has no baseline manifest, every existing
// file outside bin/ is preserved conservatively.
func preserveUserData(backupRoot, newRoot string, oldManifest *InstallManifest) error {
	strictPaths := []string{
		".goflow", "secrets", "workspace", "notifications", "schedules",
		"dependency-cache", "native-mcp-discovery", "webview2", "user-data",
		"data", "logs", "tools/nuclei", "tools/nmap", "tools/temp",
	}
	for _, rel := range strictPaths {
		oldPath := filepath.Join(backupRoot, filepath.FromSlash(rel))
		info, err := os.Lstat(oldPath)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		newPath := filepath.Join(newRoot, filepath.FromSlash(rel))
		if err := os.RemoveAll(newPath); err != nil {
			return err
		}
		if info.IsDir() {
			if err := copyTree(oldPath, newPath); err != nil {
				return err
			}
		} else if info.Mode().IsRegular() {
			if err := copyFile(oldPath, newPath, info.Mode().Perm()); err != nil {
				return err
			}
		}
	}
	return filepath.Walk(backupRoot, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(backupRoot, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		// Binaries are always replaced by the verified release payload.
		if rel == "bin" || strings.HasPrefix(rel, "bin/") {
			return nil
		}
		if rel == InstallManifestName || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil
		}
		for _, strict := range strictPaths {
			if rel == strict || strings.HasPrefix(rel, strict+"/") {
				return nil
			}
		}
		oldDigest, err := fileSHA256(path)
		if err != nil {
			return err
		}
		if oldManifest != nil {
			if shippedDigest, tracked := oldManifest.Files[rel]; tracked && strings.EqualFold(shippedDigest, oldDigest) {
				// Unmodified release file: allow the new release to replace it.
				return nil
			}
		}
		target := filepath.Join(newRoot, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := copyFile(path, target, info.Mode().Perm()); err != nil {
			return fmt.Errorf("preserve %s: %w", rel, err)
		}
		return nil
	})
}

func copyTree(source, target string) error {
	return filepath.Walk(source, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(target, 0o700)
		}
		dest := filepath.Join(target, rel)
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() && !info.IsDir() {
			return nil
		}
		if info.IsDir() {
			return os.MkdirAll(dest, 0o755)
		}
		return copyFile(path, dest, info.Mode().Perm())
	})
}

func copyFile(source, target string, perm os.FileMode) error {
	src, err := os.Open(source)
	if err != nil {
		return err
	}
	defer src.Close()
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if perm == 0 {
		perm = 0o644
	}
	dst, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func renameWithRetry(oldPath, newPath string) error {
	deadline := time.Now().Add(20 * time.Second)
	for {
		err := os.Rename(oldPath, newPath)
		if err == nil || !isRetryableRenameError(err) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func isRetryableRenameError(err error) bool {
	if err == nil || runtime.GOOS != "windows" {
		return false
	}
	// Sharing violations (32) and access denied due to a still-closing child
	// process (5) are transient during the parent shutdown handoff.
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "being used by another process") || strings.Contains(text, "access is denied") || strings.Contains(text, "sharing violation")
}
