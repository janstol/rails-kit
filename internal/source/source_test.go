package source_test

import (
	"path/filepath"
	"testing"

	"github.com/janstol/rails-kit/internal/source"
)

func TestRelPath(t *testing.T) {
	// Built with filepath so that Windows runs the same cases with backslashes.
	root := filepath.Join(t.TempDir(), "app")
	outside := filepath.Join(filepath.Dir(root), "shared", "user.rb")

	tests := []struct{ name, root, path, want string }{
		{"inside", root, filepath.Join(root, "config", "routes", "admin.rb"), "config/routes/admin.rb"},
		{"outside", root, outside, filepath.ToSlash(outside)},
		{"name starting with dots", root, filepath.Join(root, "..odd", "user.rb"), "..odd/user.rb"},
		{"both relative", "app", filepath.Join("app", "models", "user.rb"), "models/user.rb"},
		{"not comparable", root, filepath.Join("models", "user.rb"), "models/user.rb"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := source.RelPath(tt.root, tt.path); got != tt.want {
				t.Errorf("RelPath(%q, %q) = %q, want %q", tt.root, tt.path, got, tt.want)
			}
		})
	}
}

func TestLocationLines(t *testing.T) {
	tests := []struct {
		location source.Location
		want     string
	}{
		{source.Location{StartLine: 5}, "line 5"},
		{source.Location{StartLine: 5, EndLine: 5}, "line 5"},
		{source.Location{StartLine: 7, EndLine: 8}, "lines 7-8"},
	}
	for _, tt := range tests {
		if got := tt.location.Lines(); got != tt.want {
			t.Errorf("%+v.Lines() = %q, want %q", tt.location, got, tt.want)
		}
	}
}
