// Command releasenotes prints the GitHub release notes for one version, built from its section in CHANGELOG.md. Run it from the repository root: go run ./tools/releasenotes v0.8.0
package main

import (
	"fmt"
	"os"
	"path"
	"strings"
)

const repoURL = "https://github.com/janstol/rails-kit"

const upgrading = "### Upgrading\n\n" +
	"```sh\n" +
	"brew upgrade --cask janstol/tap/rails-kit\n" +
	"rails-kit skill install   # refresh the skill; add --target codex or --target all if you use Codex\n" +
	"```"

func main() {
	if len(os.Args) != 2 {
		fail("usage: releasenotes <version>, e.g. releasenotes v0.8.0")
	}
	changelog, err := os.ReadFile("CHANGELOG.md")
	if err != nil {
		fail(err)
	}
	notes, err := releaseNotes(string(changelog), os.Args[1])
	if err != nil {
		fail(err)
	}
	fmt.Print(notes)
}

func fail(reason any) {
	fmt.Fprintln(os.Stderr, "Error:", reason)
	os.Exit(1)
}

// releaseNotes returns the complete release notes for version, which may be given with or without its leading "v".
func releaseNotes(changelog, version string) (string, error) {
	version = strings.TrimPrefix(version, "v")
	if version == "" {
		return "", fmt.Errorf("version is empty")
	}

	section, compareURL, found := findVersion(changelog, version)
	switch {
	case !found:
		return "", fmt.Errorf("CHANGELOG.md has no section for %s", version)
	case section == "":
		return "", fmt.Errorf("the CHANGELOG.md section for %s is empty", version)
	case strings.HasPrefix(section, "### "):
		return "", fmt.Errorf("the CHANGELOG.md section for %s has no summary before its first ### heading", version)
	case !strings.Contains(section, "\n### "):
		return "", fmt.Errorf("the CHANGELOG.md section for %s has no ### heading", version)
	case compareURL == "":
		return "", fmt.Errorf("CHANGELOG.md has no link reference for %s; add a [%s]: line at the end of the file", version, version)
	}

	links := fmt.Sprintf("Full details are in [CHANGELOG.md](%s/blob/v%s/CHANGELOG.md), and every commit is in [%s](%s).",
		repoURL, version, path.Base(compareURL), compareURL)
	return section + "\n\n" + upgrading + "\n\n" + links + "\n", nil
}

// findVersion returns the body of a version's section, without its heading, and the URL of its link reference.
func findVersion(changelog, version string) (section, compareURL string, found bool) {
	var body []string
	inSection := false
	for line := range strings.Lines(changelog) {
		line = strings.TrimRight(line, "\r\n")
		if url, ok := strings.CutPrefix(line, "["+version+"]:"); ok {
			compareURL = strings.TrimSpace(url)
		}
		switch {
		case strings.HasPrefix(line, "## ["):
			inSection = strings.HasPrefix(line, "## ["+version+"]")
			found = found || inSection
		case isLinkReference(line):
			inSection = false
		case inSection:
			body = append(body, line)
		}
	}
	return strings.TrimSpace(strings.Join(body, "\n")), compareURL, found
}

// isLinkReference reports whether line looks like "[0.8.0]: https://...".
func isLinkReference(line string) bool {
	return strings.HasPrefix(line, "[") && strings.Contains(line, "]: ")
}
