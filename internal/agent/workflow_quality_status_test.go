package agent

import "testing"

func TestWorkflowGraphQualityStatusAcceptsAnnotatedPassAndFail(t *testing.T) {
	cases := []struct {
		raw    string
		want   string
		passed bool
		failed bool
	}{
		{"PASS（通过质量门禁，附带非阻塞加固建议）", "pass", true, false},
		{"passed (with advisories)", "passed", true, false},
		{"failed: invalid URL handling", "failed", false, true},
		{"  warning，存在非阻塞告警  ", "warning", false, false},
		{"unknown status", "unknown", false, false},
	}
	for _, tc := range cases {
		got := workflowGraphQualityStatus(tc.raw)
		if got != tc.want {
			t.Fatalf("status %q normalized to %q, want %q", tc.raw, got, tc.want)
		}
		if workflowGraphQualityStatusPassed(tc.raw) != tc.passed {
			t.Fatalf("status %q passed=%v, want %v", tc.raw, !tc.passed, tc.passed)
		}
		if workflowGraphQualityStatusFailed(tc.raw) != tc.failed {
			t.Fatalf("status %q failed=%v, want %v", tc.raw, !tc.failed, tc.failed)
		}
	}
}
