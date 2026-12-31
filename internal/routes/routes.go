package routes

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/janstol/rails-kit/internal/source"
)

var reRouteLine = regexp.MustCompile(`^\s*(?:(\S+)\s+)?([A-Z][A-Z0-9_/\-|]*)\s+(\S+)\s+(.+?)\s*$`)

// reAnyVerbLine matches a row without a verb, which Rails prints for `match ... via: :all` and `mount`. Only a route name can precede the path.
var reAnyVerbLine = regexp.MustCompile(`^\s*(?:([A-Za-z_]\w*)\s+)?([/(]\S*)\s+(\S.*?)\s*$`)

// reRoutesSection matches the line that Rails prints above the routes of the app or of a mounted engine.
var reRoutesSection = regexp.MustCompile(`^Routes for (.+):\s*$`)

// ErrNoMatch reports that valid routes contain nothing matching the filter.
var ErrNoMatch = errors.New("no routes matching")

// ErrNotTabular reports routes output without the standard header, so it is not a usable routes table.
var ErrNotTabular = errors.New("routes output is not in the standard tabular format")

var errNoRows = errors.New("routes output header found, but no route rows could be parsed")

// Run executes `bundle exec rails routes` and returns the output.
// If ctx has no deadline, a 60-second timeout is applied automatically.
// No cache is read or written.
// If stderr is nil, os.Stderr is used.
func Run(ctx context.Context, railsRoot string, stderr io.Writer) (string, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
	}

	if stderr == nil {
		stderr = os.Stderr
	}
	_, _ = fmt.Fprintln(stderr, "Running rails routes (this may take a moment)...")
	cmd := exec.CommandContext(ctx, "bundle", "exec", "rails", "routes")
	cmd.Dir = railsRoot
	start := time.Now()
	out, err := cmd.Output()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("timed out after %.0fs: %w", time.Since(start).Seconds(), err)
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return "", fmt.Errorf("running rails routes: %w\nstderr: %s", err, exitErr.Stderr)
		}
		return "", fmt.Errorf("running rails routes: %w", err)
	}
	return string(out), nil
}

// isTableHeader reports whether line has the canonical Rails routes columns.
func isTableHeader(line string) bool {
	return strings.Contains(line, "Prefix") && strings.Contains(line, "Verb") && strings.Contains(line, "URI Pattern")
}

// findHeaderLine returns the index of the routes header line in lines.
// It looks for the canonical Rails columns first, then falls back to the
// first non-empty line. Returns -1 if no suitable line is found.
func findHeaderLine(lines []string) int {
	for i, l := range lines {
		if isTableHeader(l) {
			return i
		}
	}
	for i, l := range lines {
		if strings.TrimSpace(l) != "" {
			return i
		}
	}
	return -1
}

// Filter returns header + matching body lines from routes output.
// If no lines match, it returns ErrNoMatch, or ErrNotTabular when the output has no standard header.
func Filter(output string, patterns []string) (string, error) {
	lines := strings.Split(output, "\n")
	if len(lines) == 0 {
		return "", fmt.Errorf("empty routes output: %w", ErrNotTabular)
	}

	headerIdx := findHeaderLine(lines)
	if headerIdx < 0 {
		return "", fmt.Errorf("empty routes output: %w", ErrNotTabular)
	}
	header := lines[headerIdx]
	body := lines[headerIdx+1:]

	lowered := make([]string, len(patterns))
	for i, p := range patterns {
		lowered[i] = strings.ToLower(p)
	}

	var matching []string
	for _, line := range body {
		lower := strings.ToLower(line)
		for _, p := range lowered {
			if strings.Contains(lower, p) {
				matching = append(matching, line)
				break
			}
		}
	}
	if len(matching) == 0 {
		if !isTableHeader(header) {
			return "", ErrNotTabular
		}
		return "", fmt.Errorf("%w: %s", ErrNoMatch, strings.Join(patterns, ", "))
	}
	return header + "\n" + strings.Join(matching, "\n") + "\n", nil
}

// RouteEntry represents a single parsed route from `rails routes` output.
type RouteEntry struct {
	Prefix           string `json:"prefix"`
	Verb             string `json:"verb"`
	URIPattern       string `json:"uri_pattern"`
	ControllerAction string `json:"controller_action"`
	// Location is the declaration in the route files. Only ParseStaticWithLocations and ParseStaticForShadowing set it.
	Location *source.Location `json:"location,omitempty"`
	// match is a pointer so that entries stay comparable. Only ParseStaticForShadowing sets it.
	match *routeMatch
}

// ParseTable parses the columnar output of `rails routes` into a slice of RouteEntry.
// It splits rows on runs of 2+ spaces so it can handle blank prefixes and
// minor spacing differences across Rails versions.
func ParseTable(output string) ([]RouteEntry, error) {
	lines := strings.Split(output, "\n")

	// Find header line with canonical columns only — no fallback for ParseTable
	// since callers need a guaranteed structured format.
	headerIdx := slices.IndexFunc(lines, isTableHeader)
	if headerIdx < 0 {
		return nil, ErrNotTabular
	}

	var entries []RouteEntry
	for _, line := range lines[headerIdx+1:] {
		entry, ok := parseLine(line)
		if !ok {
			continue
		}
		entries = append(entries, entry)
	}
	if len(entries) == 0 {
		return nil, errNoRows
	}
	return entries, nil
}

// hasRouteRows reports whether ParseTable would find a route in output. It stops at the first one.
func hasRouteRows(output string) bool {
	lines := strings.Split(output, "\n")
	headerIdx := slices.IndexFunc(lines, isTableHeader)
	return headerIdx >= 0 && slices.ContainsFunc(lines[headerIdx+1:], func(line string) bool {
		_, ok := parseLine(line)
		return ok
	})
}

// ParseAppTable is ParseTable without the routes of mounted engines, which Rails prints in sections of their own.
// It also returns the lines that are not routes. The rest of a multi-line constraint is an ordinary example.
func ParseAppTable(output string) (entries []RouteEntry, skipped []string, err error) {
	lines := strings.Split(output, "\n")
	headerIdx := slices.IndexFunc(lines, isTableHeader)
	if headerIdx < 0 {
		return nil, nil, ErrNotTabular
	}
	for _, line := range lines[headerIdx+1:] {
		if m := reRoutesSection.FindStringSubmatch(line); m != nil && m[1] != "application" {
			break
		}
		entry, ok := parseLine(line)
		switch {
		case ok && strings.IndexAny(entry.URIPattern, "/(") == 0:
			entries = append(entries, entry)
		case strings.TrimSpace(line) != "":
			skipped = append(skipped, strings.TrimSpace(line))
		}
	}
	if len(entries) == 0 {
		return nil, nil, errNoRows
	}
	return entries, skipped, nil
}

func parseLine(line string) (RouteEntry, bool) {
	m := reRouteLine.FindStringSubmatch(line)
	if m == nil {
		if m := reAnyVerbLine.FindStringSubmatch(line); m != nil {
			return RouteEntry{Prefix: m[1], URIPattern: m[2], ControllerAction: m[3]}, true
		}
		return RouteEntry{}, false
	}
	return RouteEntry{
		Prefix:           m[1],
		Verb:             m[2],
		URIPattern:       m[3],
		ControllerAction: m[4],
	}, true
}

// FormatTable renders entries as a columnar table matching `rails routes` output.
func FormatTable(entries []RouteEntry) string {
	return formatTable(entries, false)
}

// FormatTableWithLocations is FormatTable with a last column for the file and line of each route.
func FormatTableWithLocations(entries []RouteEntry) string {
	return formatTable(entries, true)
}

func formatTable(entries []RouteEntry, locations bool) string {
	var buf strings.Builder
	w := tabwriter.NewWriter(&buf, 0, 2, 2, ' ', 0)
	header := "Prefix\tVerb\tURI Pattern\tController#Action"
	if locations {
		header += "\tLocation"
	}
	_, _ = fmt.Fprintln(w, header)
	for _, e := range entries {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s", e.Prefix, e.Verb, e.URIPattern, e.ControllerAction)
		if locations && e.Location != nil {
			_, _ = fmt.Fprintf(w, "\t%s:%d", e.Location.Path, e.Location.StartLine)
		}
		_, _ = fmt.Fprintln(w)
	}
	_ = w.Flush()
	return buf.String()
}

// FilterEntries returns entries whose Prefix, Verb, URIPattern, or ControllerAction
// contains any of the given patterns (case-insensitive).
// Returns ErrNoMatch if no entries match.
func FilterEntries(entries []RouteEntry, patterns []string) ([]RouteEntry, error) {
	var matching []RouteEntry
	for _, e := range entries {
		if e.matches(patterns) {
			matching = append(matching, e)
		}
	}
	if len(matching) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrNoMatch, strings.Join(patterns, ", "))
	}
	return matching, nil
}

func (e RouteEntry) matches(patterns []string) bool {
	haystack := strings.ToLower(e.Prefix + " " + e.Verb + " " + e.URIPattern + " " + e.ControllerAction)
	return slices.ContainsFunc(patterns, func(p string) bool { return strings.Contains(haystack, strings.ToLower(p)) })
}
