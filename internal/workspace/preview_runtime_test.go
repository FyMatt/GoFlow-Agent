package workspace

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

func TestStartPreviewRejectsMissingPlan(t *testing.T) {
	if _, err := StartPreview(context.Background(), t.TempDir(), PreviewPlan{}); err == nil {
		t.Fatal("expected missing preview plan to fail")
	}
}

func TestStartPreviewStaticLifecycle(t *testing.T) {
	if _, err := exec.LookPath("python"); err != nil {
		t.Skip("python not available")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("<html>ok</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	plan := PreviewPlan{Command: []string{"python", "-m", "http.server", strconv.Itoa(port), "--bind", "127.0.0.1"}, Port: port, URL: "http://127.0.0.1:" + strconv.Itoa(port)}
	session, err := StartPreview(t.Context(), root, plan)
	if err != nil {
		t.Fatal(err)
	}
	if session == nil {
		t.Fatal("nil session")
	}
	_ = session.Stop()
}
