package agent

import "testing"

func TestContextTokenBudgetRelativeAndWindowCaps(t *testing.T) {
	soft, hard := contextTokenBudget(1000, 0)
	if soft != 1000 || hard != 1500 {
		t.Fatalf("relative cap: soft=%d hard=%d", soft, hard)
	}
	soft, hard = contextTokenBudget(10000, 16000)
	if hard != 9856 { // 16000 - 4096 - 2048
		t.Fatalf("window cap: soft=%d hard=%d", soft, hard)
	}
	_, hard = contextTokenBudget(1000, 8000)
	if hard != 1500 {
		t.Fatalf("relative cap should win: %d", hard)
	}
}

func TestContextContractConflict(t *testing.T) {
	if contextContractConflict(900, 1000, 0) {
		t.Fatal("900 should fit under 1500")
	}
	if !contextContractConflict(1600, 1000, 0) {
		t.Fatal("1600 should conflict with 1500")
	}
	if !contextContractConflict(1100, 1000, 5000) {
		t.Fatal("window cap 1 should conflict")
	}
}
