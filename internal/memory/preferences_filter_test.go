package memory

import "testing"

func TestFilterPreferencesForQueryExplicitOverride(t *testing.T) {
	items := []PreferenceCandidate{
		{Value: "以后都用中文回复"},
		{Value: "这个项目不要推送"},
		{Value: "以后都用英文回复"},
	}
	got := FilterPreferencesForQuery(items, "这次用英文回复，本次可以推送")
	if len(got) != 1 || got[0].Value != "以后都用英文回复" {
		t.Fatalf("unexpected filtered preferences: %#v", got)
	}
}
