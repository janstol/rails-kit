package cmd

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

// Opt-in, delta-based startup assertion.
//
// go test produces no binary of its own, so this test is gated on
// RAILS_KIT_BENCH_BIN holding a path to a prebuilt rails-kit binary (see
// `mise run bench`). Left unset, it skips — keeping `go test ./...` and
// `go test -race ./...` green and non-flaky on shared CI runners.
//
// `version` does essentially no work; its wall time is almost entirely
// process startup (exec + dyld + Go runtime init). Measuring other commands'
// wall time *relative to that floor* isolates real work from startup noise,
// which a flat threshold cannot do.
const (
	startupRuns    = 20
	startupDelta   = 5 * time.Millisecond
	startupCeiling = 25 * time.Millisecond
)

// `routes --static`, `model`, `skeleton`, and every domain reader's detail
// mode (controllers, mailers, jobs, services, datagrids, helpers, ...) parse
// via the Prism AST (go-ruby-prism, WASM via wazero). AOT-compiling
// prism.wasm costs ~100-150 ms. internal/prism keeps the compiled module in an
// on-disk wazero compilation cache under the user cache dir, so only the first
// run after install (or after a wazero bump) pays it; later runs load from the
// cache at ~5 ms over the version floor. Because medianRunTime takes the median
// of many fresh processes, the median reflects the warm cache even on a fresh
// runner. The Prism budget is still sized for the uncached cold start, which is
// also what a user sees when the cache directory is unavailable; it is a coarse
// "did startup blow up to multiple seconds" guard, not a fine-grained
// regression detector — that lives in the parser benchmarks' ns/op.
const (
	prismStartupDelta   = 400 * time.Millisecond
	prismStartupCeiling = 500 * time.Millisecond
)

func TestStartupBudget(t *testing.T) {
	bin := os.Getenv("RAILS_KIT_BENCH_BIN")
	if bin == "" {
		t.Skip("RAILS_KIT_BENCH_BIN not set; skipping opt-in startup budget check (see `mise run bench`)")
	}

	fixtureRoot, err := filepath.Abs("../testdata")
	if err != nil {
		t.Fatal(err)
	}

	versionFloor := medianRunTime(t, bin, []string{"version"})
	t.Logf("version (startup floor): median=%s over %d runs", versionFloor, startupRuns)

	cases := []struct {
		name    string
		args    []string
		ceiling time.Duration
		delta   time.Duration
	}{
		{name: "schema", args: []string{"--root", fixtureRoot, "schema"}, ceiling: startupCeiling, delta: startupDelta},
		{name: "about", args: []string{"--root", fixtureRoot, "about"}, ceiling: startupCeiling, delta: startupDelta},
		// concerns (no arg) only lists filenames -- it must never construct a
		// Prism parser, so it stays on the tight budget alongside schema/about.
		{name: "concerns", args: []string{"--root", fixtureRoot, "concerns"}, ceiling: startupCeiling, delta: startupDelta},
		// controllers (no arg) only lists filenames -- same reasoning as concerns.
		{name: "controllers", args: []string{"--root", fixtureRoot, "controllers"}, ceiling: startupCeiling, delta: startupDelta},
		// mailers (no arg) only lists filenames -- same reasoning as concerns/controllers.
		{name: "mailers", args: []string{"--root", fixtureRoot, "mailers"}, ceiling: startupCeiling, delta: startupDelta},
		// jobs (no arg) only lists filenames -- same reasoning as concerns/controllers/mailers.
		{name: "jobs", args: []string{"--root", fixtureRoot, "jobs"}, ceiling: startupCeiling, delta: startupDelta},
		// services (no arg) only lists filenames -- same reasoning as the other readers.
		{name: "services", args: []string{"--root", fixtureRoot, "services"}, ceiling: startupCeiling, delta: startupDelta},
		// datagrids (no arg) only lists filenames -- same reasoning as the other readers.
		{name: "datagrids", args: []string{"--root", fixtureRoot, "datagrids"}, ceiling: startupCeiling, delta: startupDelta},
		// helpers (no arg) only lists filenames -- same reasoning as the other readers.
		{name: "helpers", args: []string{"--root", fixtureRoot, "helpers"}, ceiling: startupCeiling, delta: startupDelta},
		// decorators (no arg) only lists filenames -- same reasoning as the other readers.
		{name: "decorators", args: []string{"--root", fixtureRoot, "decorators"}, ceiling: startupCeiling, delta: startupDelta},
		// formers (no arg) only lists filenames -- same reasoning as the other readers.
		{name: "formers", args: []string{"--root", fixtureRoot, "formers"}, ceiling: startupCeiling, delta: startupDelta},
		// presenters (no arg) only lists filenames -- same reasoning as the other readers.
		{name: "presenters", args: []string{"--root", fixtureRoot, "presenters"}, ceiling: startupCeiling, delta: startupDelta},
		// validators (no arg) only lists filenames -- same reasoning as the other readers.
		{name: "validators", args: []string{"--root", fixtureRoot, "validators"}, ceiling: startupCeiling, delta: startupDelta},
		{name: "schema users --references", args: []string{"--root", fixtureRoot, "schema", "users", "--references"}, ceiling: prismStartupCeiling, delta: prismStartupDelta},
		{name: "routes --static", args: []string{"--root", fixtureRoot, "routes", "--static"}, ceiling: prismStartupCeiling, delta: prismStartupDelta},
		{name: "model", args: []string{"--root", fixtureRoot, "model", "user"}, ceiling: prismStartupCeiling, delta: prismStartupDelta},
		{name: "model --referenced-by", args: []string{"--root", fixtureRoot, "model", "user", "--referenced-by"}, ceiling: prismStartupCeiling, delta: prismStartupDelta},
		{name: "concerns searchable", args: []string{"--root", fixtureRoot, "concerns", "searchable"}, ceiling: prismStartupCeiling, delta: prismStartupDelta},
		{name: "controllers users", args: []string{"--root", fixtureRoot, "controllers", "users"}, ceiling: prismStartupCeiling, delta: prismStartupDelta},
		{name: "mailers user", args: []string{"--root", fixtureRoot, "mailers", "user"}, ceiling: prismStartupCeiling, delta: prismStartupDelta},
		{name: "jobs sync_user", args: []string{"--root", fixtureRoot, "jobs", "sync_user"}, ceiling: prismStartupCeiling, delta: prismStartupDelta},
		{name: "services user_export_service", args: []string{"--root", fixtureRoot, "services", "user_export_service"}, ceiling: prismStartupCeiling, delta: prismStartupDelta},
		{name: "datagrids example", args: []string{"--root", fixtureRoot, "datagrids", "example"}, ceiling: prismStartupCeiling, delta: prismStartupDelta},
		{name: "helpers users", args: []string{"--root", fixtureRoot, "helpers", "users"}, ceiling: prismStartupCeiling, delta: prismStartupDelta},
		{name: "decorators user", args: []string{"--root", fixtureRoot, "decorators", "user"}, ceiling: prismStartupCeiling, delta: prismStartupDelta},
		{name: "formers user", args: []string{"--root", fixtureRoot, "formers", "user"}, ceiling: prismStartupCeiling, delta: prismStartupDelta},
		{name: "presenters user", args: []string{"--root", fixtureRoot, "presenters", "user"}, ceiling: prismStartupCeiling, delta: prismStartupDelta},
		{name: "validators email_format", args: []string{"--root", fixtureRoot, "validators", "email_format"}, ceiling: prismStartupCeiling, delta: prismStartupDelta},
		// skeleton parses via Prism like model/routes --static; a single-file input
		// isolates the one-time WASM cold start from batch parse work, which the
		// BenchmarkParseFiles* benchmarks cover instead.
		{name: "skeleton", args: []string{"--root", fixtureRoot, "skeleton", "app/models/user.rb"}, ceiling: prismStartupCeiling, delta: prismStartupDelta},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			median := medianRunTime(t, bin, tc.args)
			delta := median - versionFloor
			t.Logf("%s: median=%s delta-over-floor=%s", tc.name, median, delta)

			if median > tc.ceiling {
				t.Errorf("%s: median wall time %s exceeds absolute ceiling %s", tc.name, median, tc.ceiling)
			}
			if delta > tc.delta {
				t.Errorf("%s: delta over version floor %s exceeds budget %s", tc.name, delta, tc.delta)
			}
		})
	}
}

// medianRunTime runs bin with args startupRuns times and returns the median
// wall time. Median rather than mean, because process startup has a long
// right tail (scheduler jitter, page faults) that a mean would overweight.
func medianRunTime(t *testing.T, bin string, args []string) time.Duration {
	t.Helper()

	durations := make([]time.Duration, 0, startupRuns)
	for range startupRuns {
		cmd := exec.Command(bin, args...)
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
		start := time.Now()
		if err := cmd.Run(); err != nil {
			t.Fatalf("running %s %v: %v", bin, args, err)
		}
		durations = append(durations, time.Since(start))
	}

	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	return durations[len(durations)/2]
}
