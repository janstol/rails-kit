package routes

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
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

// writeCacheFiles writes the routes output to the cache file and updates the flag file.
func writeCacheFiles(railsRoot string, out string, stderr io.Writer) {
	cacheFile := filepath.Join(railsRoot, "tmp", "routes_cache.txt")
	routesDir := filepath.Join(railsRoot, "config", "routes")

	if err := os.MkdirAll(filepath.Dir(cacheFile), 0755); err != nil {
		_, _ = fmt.Fprintf(stderr, "Warning: could not create routes cache directory: %v\n", err)
		return
	}
	// Track whether config/routes/ existed at cache-write time.
	flagFile := filepath.Join(railsRoot, "tmp", "routes_dir.flag")
	if _, err := os.Stat(routesDir); err == nil {
		if err := writeFileAtomic(flagFile, nil, 0644); err != nil {
			_, _ = fmt.Fprintf(stderr, "Warning: could not write routes cache metadata: %v\n", err)
			return
		}
	} else {
		if err := os.Remove(flagFile); err != nil && !os.IsNotExist(err) {
			_, _ = fmt.Fprintf(stderr, "Warning: could not update routes cache metadata: %v\n", err)
			return
		}
	}

	// Publish the cache last so its mtime marks a completely written cache state.
	if err := writeFileAtomic(cacheFile, []byte(out), 0644); err != nil {
		_, _ = fmt.Fprintf(stderr, "Warning: could not write routes cache: %v\n", err)
		return
	}
}

func writeFileAtomic(path string, data []byte, perm fs.FileMode) (retErr error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() {
		if retErr != nil {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

// generate runs Rails and publishes a cache only when the route sources are
// unchanged across the run. Booting Rails takes seconds; an edit landing in
// that window would otherwise get a cache whose mtime is newer than the edit,
// which CacheValid reads as fresh.
func generate(ctx context.Context, railsRoot string, stderr io.Writer) (string, error) {
	routesRb := filepath.Join(railsRoot, "config", "routes.rb")
	routesDir := filepath.Join(railsRoot, "config", "routes")

	before := Fingerprint(routesRb, routesDir)
	out, err := Run(ctx, railsRoot, stderr)
	if err != nil {
		return "", err
	}
	if Fingerprint(routesRb, routesDir) != before {
		_, _ = fmt.Fprintln(stderr, "Warning: route sources changed while rails routes was running; not caching this result")
		return out, nil
	}
	writeCacheFiles(railsRoot, out, stderr)
	return out, nil
}

// Refresh unconditionally runs `bundle exec rails routes` and writes the
// result to cache, unless the route sources changed while Rails was running,
// in which case the output is still returned but no cache is published.
// If ctx has no deadline, a 60-second timeout is applied automatically.
// If stderr is nil, os.Stderr is used.
func Refresh(ctx context.Context, railsRoot string, stderr io.Writer) (string, error) {
	if stderr == nil {
		stderr = os.Stderr
	}
	return generate(ctx, railsRoot, stderr)
}

// Cache reads cached routes output or regenerates it if stale. When
// regenerating, the result is published to cache only if the route sources
// stayed unchanged for the duration of the run; otherwise the output is
// still returned but no cache is written.
// Returns the full routes output as a string.
// If ctx has no deadline, a 60-second timeout is applied automatically.
// If stderr is nil, os.Stderr is used.
func Cache(ctx context.Context, railsRoot string, stderr io.Writer) (string, error) {
	cacheFile := filepath.Join(railsRoot, "tmp", "routes_cache.txt")
	routesRb := filepath.Join(railsRoot, "config", "routes.rb")
	routesDir := filepath.Join(railsRoot, "config", "routes")

	if CacheValid(cacheFile, routesRb, routesDir) {
		data, err := os.ReadFile(cacheFile)
		if err != nil {
			return "", fmt.Errorf("reading routes cache: %w", err)
		}
		return string(data), nil
	}

	if stderr == nil {
		stderr = os.Stderr
	}
	return generate(ctx, railsRoot, stderr)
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
	// Location is the declaration in the route files. Only ParseStaticWithLocations sets it.
	Location *source.Location `json:"location,omitempty"`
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

func CacheValid(cacheFile, routesRb, routesDir string) bool {
	cacheInfo, err := os.Stat(cacheFile)
	if err != nil {
		return false
	}
	cacheMtime := cacheInfo.ModTime()

	routesInfo, err := os.Stat(routesRb)
	if err != nil || !cacheMtime.After(routesInfo.ModTime()) {
		return false
	}

	if dirInfo, err := os.Stat(routesDir); err == nil {
		if !cacheMtime.After(dirInfo.ModTime()) {
			return false
		}
		var invalid bool
		if err := filepath.WalkDir(routesDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if invalid {
				return fs.SkipAll
			}
			if d.IsDir() {
				if path != routesDir {
					info, err := d.Info()
					if err != nil || !cacheMtime.After(info.ModTime()) {
						invalid = true
					}
				}
			} else if strings.HasSuffix(path, ".rb") {
				info, err := d.Info()
				if err != nil || !cacheMtime.After(info.ModTime()) {
					invalid = true
				}
			}
			return nil
		}); err != nil {
			return false
		}
		return !invalid
	}

	// config/routes/ doesn't exist. If the flag file indicates it existed at
	// cache-write time, the cache is stale.
	flagFile := filepath.Join(filepath.Dir(cacheFile), "routes_dir.flag")
	if _, err := os.Stat(flagFile); err == nil {
		return false
	}
	return true
}
