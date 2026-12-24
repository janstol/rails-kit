package testutil

import (
	"path/filepath"
	"strings"
	"testing"
)

// CheckAmbiguousBasename verifies that resolving input in a temporary app reports both nested matches.
func CheckAmbiguousBasename(t *testing.T, resolve func(string, string, string) (string, error), isAmbiguous func(error) bool, dir, input, first, second string) {
	t.Helper()
	root := t.TempDir()
	matches := []string{first, second}
	for _, match := range matches {
		WriteFile(t, filepath.Join(root, dir, match), "")
	}

	_, err := resolve(root, dir, input)
	if err == nil || !isAmbiguous(err) {
		t.Fatalf("Resolve(%q) returned %v, want an ambiguity error", input, err)
	}
	for _, match := range matches {
		if !strings.Contains(err.Error(), match) {
			t.Errorf("expected error to include %q, got: %v", match, err)
		}
	}
}
