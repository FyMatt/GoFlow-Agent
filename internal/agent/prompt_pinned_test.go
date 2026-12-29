package agent

import (
	"strings"
	"testing"

	"github.com/FyMatt/GoFlow-Agent/pkg/schema"
)

func TestPreservePinnedContractRetainsConstraints(t *testing.T) {
	original := []schema.Message{
		{Role: "user", Content: "要求：不要推送；必须只读；验收标准是测试通过。"},
		{Role: "assistant", Content: strings.Repeat("working ", 400)},
	}
	compact := []schema.Message{{Role: "assistant", Content: "done"}}
	out := preservePinnedContract(original, compact)
	if len(out) <= len(compact) {
		t.Fatal("expected pinned contract block")
	}
	last := out[len(out)-1].Content
	for _, want := range []string{"不要推送", "必须只读", "验收标准"} {
		if !strings.Contains(last, want) {
			t.Fatalf("pinned contract missing %q: %q", want, last)
		}
	}
}

func TestPreservePinnedContractSkipsWhenAlreadyVisible(t *testing.T) {
	original := []schema.Message{{Role: "user", Content: "不要推送"}}
	compact := []schema.Message{{Role: "assistant", Content: "收到，不要推送"}}
	out := preservePinnedContract(original, compact)
	if len(out) != len(compact) {
		t.Fatalf("unexpected pinned block: %#v", out)
	}
}
