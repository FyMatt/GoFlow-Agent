package workspace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type confirmationStore struct {
	Confirmed map[string]bool `json:"confirmed"`
}

func confirmationPath(runtimeHome string) string {
	return filepath.Join(strings.TrimSpace(runtimeHome), ".goflow", "workspace-confirmations.json")
}

func confirmationKey(root string) string {
	root = filepath.Clean(strings.TrimSpace(root))
	if runtime.GOOS == "windows" {
		return strings.ToLower(root)
	}
	return root
}

func loadConfirmations(runtimeHome string) confirmationStore {
	store := confirmationStore{Confirmed: map[string]bool{}}
	data, err := os.ReadFile(confirmationPath(runtimeHome))
	if err != nil {
		return store
	}
	if json.Unmarshal(data, &store) != nil || store.Confirmed == nil {
		return confirmationStore{Confirmed: map[string]bool{}}
	}
	return store
}

// IsConfirmed reports whether the operator already confirmed this exact
// workspace root for this runtime home. Confirmation is scoped to the root;
// switching to another directory still requires a fresh confirmation.
func IsConfirmed(runtimeHome, root string) bool {
	root = strings.TrimSpace(root)
	if strings.TrimSpace(runtimeHome) == "" || root == "" {
		return false
	}
	return loadConfirmations(runtimeHome).Confirmed[confirmationKey(root)]
}

// SetConfirmed persists or revokes the operator confirmation for root.
func SetConfirmed(runtimeHome, root string, confirmed bool) error {
	root = strings.TrimSpace(root)
	if strings.TrimSpace(runtimeHome) == "" || root == "" {
		return nil
	}
	store := loadConfirmations(runtimeHome)
	key := confirmationKey(root)
	if confirmed {
		store.Confirmed[key] = true
	} else {
		delete(store.Confirmed, key)
	}
	path := confirmationPath(runtimeHome)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
