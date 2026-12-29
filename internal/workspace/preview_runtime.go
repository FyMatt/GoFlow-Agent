package workspace

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"time"
)

// PreviewSession is a running local preview server. Callers must always Stop it.
type PreviewSession struct {
	Plan PreviewPlan
	cmd  *exec.Cmd
}

// StartPreview starts a detected preview command and waits for its TCP port.
// It never runs a command that was not returned by DetectPreviewPlan.
func StartPreview(ctx context.Context, root string, plan PreviewPlan) (*PreviewSession, error) {
	if len(plan.Command) == 0 || plan.Port <= 0 {
		return nil, fmt.Errorf("preview command or port is missing")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, plan.Command[0], plan.Command[1:]...)
	cmd.Dir = root
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	session := &PreviewSession{Plan: plan, cmd: cmd}
	if err := waitForPort(ctx, plan.Port, 8*time.Second); err != nil {
		_ = session.Stop()
		return nil, err
	}
	return session, nil
}

// Stop terminates the preview process and waits for it to exit.
func (p *PreviewSession) Stop() error {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return nil
	}
	_ = p.cmd.Process.Kill()
	_, _ = p.cmd.Process.Wait()
	return nil
}

func waitForPort(ctx context.Context, port int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	address := fmt.Sprintf("127.0.0.1:%d", port)
	for {
		conn, err := net.DialTimeout("tcp", address, 250*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("preview port %d did not become ready", port)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

var _ = strings.TrimSpace
