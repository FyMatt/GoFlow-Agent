package agent

import (
	"testing"

	"github.com/FyMatt/GoFlow-Agent/internal/session"
)

type stubGrant struct{ granted map[string]bool }

func (s stubGrant) UntrustedApprovalGranted(runID string) bool { return s.granted[runID] }

func TestUntrustedApprovalGrantClearsObservationGuard(t *testing.T) {
	ctx := ExecutionContext{UntrustedInstructionsObserved: true, AgentRunID: "run-1"}
	ctx.applyUntrustedApprovalGrant(stubGrant{granted: map[string]bool{"run-1": true}})
	if ctx.UntrustedInstructionsObserved {
		t.Fatal("explicit approval after untrusted data must clear the observation guard")
	}

	ctx = ExecutionContext{UntrustedInstructionsObserved: true, AgentRunID: "run-2"}
	ctx.applyUntrustedApprovalGrant(stubGrant{granted: map[string]bool{"run-1": true}})
	if !ctx.UntrustedInstructionsObserved {
		t.Fatal("guard must stay active for a run without an explicit approval")
	}
}

func TestRuntimeGrantIsPerRun(t *testing.T) {
	runtimeRef := &Runtime{session: session.New(4)}
	runtimeRef.grantUntrustedApproval("run-a")
	if !runtimeRef.UntrustedApprovalGranted("run-a") {
		t.Fatal("granted run must be reported")
	}
	if runtimeRef.UntrustedApprovalGranted("run-b") {
		t.Fatal("grant must not leak to another run")
	}
	if runtimeRef.UntrustedApprovalGranted("") {
		t.Fatal("empty run id must not be granted")
	}
}
