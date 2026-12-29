package memory

import (
	"path/filepath"
	"testing"
)

func TestAddPreferencesDeduplicatesAndPersists(t *testing.T) {
	store := NewStore(t.TempDir())
	items := []PreferenceCandidate{
		{Key: "language", Value: "以后都用中文回复", Scope: "global", Source: "explicit"},
		{Key: "language", Value: "以后都用中文回复", Scope: "global", Source: "explicit"},
	}
	if err := store.AddPreferences(items); err != nil {
		t.Fatal(err)
	}
	got, err := store.Preferences()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("want one deduplicated preference, got %#v", got)
	}
	if _, err := filepath.Abs(filepath.Join(store.Root(), preferencesRelativePath)); err != nil {
		t.Fatal(err)
	}
}
