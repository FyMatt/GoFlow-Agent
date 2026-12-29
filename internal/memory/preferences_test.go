package memory

import "testing"

func TestExtractPreferenceCandidatesExplicitAndScoped(t *testing.T) {
	items := ExtractPreferenceCandidates("以后都用中文回复。\n这个项目不要推送。")
	if len(items) != 2 {
		t.Fatalf("want 2 candidates, got %#v", items)
	}
	if items[0].Key != "language" || items[0].Scope != "global" || items[0].Source != "explicit" {
		t.Fatalf("unexpected global candidate: %#v", items[0])
	}
	if items[1].Scope != "project" || items[1].Key != "avoidance" {
		t.Fatalf("unexpected project candidate: %#v", items[1])
	}
}

func TestExtractPreferenceCandidatesIgnoresOneOff(t *testing.T) {
	if items := ExtractPreferenceCandidates("这次用中文"); len(items) != 0 {
		t.Fatalf("one-off request must not become a preference: %#v", items)
	}
}
