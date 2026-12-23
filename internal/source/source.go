// Package source describes positions in project files.
package source

import (
	"path/filepath"
	"strings"
)

// Location is a line or a range of lines in a file. Lines start at 1. EndLine is 0 when only the start is known.
type Location struct {
	Path      string `json:"path"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line,omitempty"`
}

// RelPath returns path relative to root, or path itself when it lies outside root, always with forward slashes. Both paths must be absolute or relative to the same directory.
func RelPath(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		rel = path
	}
	return filepath.ToSlash(rel)
}
