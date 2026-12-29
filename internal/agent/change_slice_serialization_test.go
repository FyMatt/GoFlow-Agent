package agent

import (
	"github.com/FyMatt/GoFlow-Agent/internal/session"
	"testing"
)

func TestOverlappingWriteSlicesSerializeByDeclaredOrder(t *testing.T) {
	slices := []session.WorkflowChangeSliceSnapshot{
		{ID: "s02-verifier", ExecutionMode: "write", TargetFiles: []string{"tools/verify_site.py"}},
		{ID: "s14-readme-final-gate", ExecutionMode: "write", TargetFiles: []string{"README.md", "tools/verify_site.py"}},
	}
	serializeOverlappingWriteSlices(slices)
	found := false
	for _, dependency := range slices[1].DependsOn {
		if dependency == "s02-verifier" {
			found = true
		}
	}
	if !found {
		t.Fatalf("later overlapping write slice must depend on earlier slice: %#v", slices[1])
	}
}
