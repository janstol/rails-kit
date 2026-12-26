package testutil

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// RailsReferenceDir is relative to the internal package running the test.
const RailsReferenceDir = "../../testdata/rails_reference"

// ReadRailsReference loads a checked-in snapshot without running Ruby.
func ReadRailsReference(t *testing.T, name string, dst any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(RailsReferenceDir, name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}
