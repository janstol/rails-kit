package main

import (
	"strings"
	"testing"
)

const changelog = `# Changelog

## [Unreleased]

## [0.3.0] - 2026-03-03

A small release.

### Added

- New thing.

### Fixed

- Old thing.

## [0.2.0] - 2026-02-02

### Added

- No summary here.

## [0.1.2] - 2026-01-03

## [0.1.1] - 2026-01-02

Only a summary.

## [0.1.0] - 2026-01-01

First release.

### Added

- Everything.

[Unreleased]: https://github.com/janstol/rails-kit/compare/v0.3.0...HEAD
[0.3.0]: https://github.com/janstol/rails-kit/compare/v0.2.0...v0.3.0
[0.1.0]: https://github.com/janstol/rails-kit/releases/tag/v0.1.0
`

const want030 = `A small release.

### Added

- New thing.

### Fixed

- Old thing.

### Upgrading

` + "```sh" + `
brew upgrade --cask janstol/tap/rails-kit
rails-kit skill install   # refresh the skill; add --target codex or --target all if you use Codex
` + "```" + `

Full details are in [CHANGELOG.md](https://github.com/janstol/rails-kit/blob/v0.3.0/CHANGELOG.md), and every commit is in [v0.2.0...v0.3.0](https://github.com/janstol/rails-kit/compare/v0.2.0...v0.3.0).
`

func TestReleaseNotes(t *testing.T) {
	tests := []struct {
		name, changelog, version string
	}{
		{"with v", changelog, "v0.3.0"},
		{"without v", changelog, "0.3.0"},
		{"CRLF", strings.ReplaceAll(changelog, "\n", "\r\n"), "v0.3.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := releaseNotes(tt.changelog, tt.version)
			if err != nil {
				t.Fatal(err)
			}
			if got != want030 {
				t.Errorf("got:\n%s\nwant:\n%s", got, want030)
			}
		})
	}
}

func TestReleaseNotes_LastVersionStopsAtLinkReferences(t *testing.T) {
	got, err := releaseNotes(changelog, "v0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "First release.\n\n### Added\n\n- Everything.\n\n### Upgrading\n") {
		t.Errorf("unexpected notes:\n%s", got)
	}
	if strings.Contains(got, "[Unreleased]") {
		t.Errorf("link references leaked into the notes:\n%s", got)
	}
}

func TestReleaseNotes_Errors(t *testing.T) {
	noLink := strings.ReplaceAll(changelog, "[0.3.0]: ", "[0.3.0-old]: ")
	tests := []struct {
		name, changelog, version, want string
	}{
		{"empty version", changelog, "v", "version is empty"},
		{"unknown version", changelog, "v9.9.9", "no section for 9.9.9"},
		{"version prefix", changelog, "v0.3", "no section for 0.3"},
		{"empty section", changelog, "v0.1.2", "is empty"},
		{"no summary", changelog, "v0.2.0", "no summary"},
		{"no headings", changelog, "v0.1.1", "no ### heading"},
		{"no link reference", noLink, "v0.3.0", "no link reference"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := releaseNotes(tt.changelog, tt.version)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to contain %q", err, tt.want)
			}
			if got != "" {
				t.Errorf("notes = %q, want none", got)
			}
		})
	}
}
