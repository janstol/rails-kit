package routes_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/routes"
	"github.com/janstol/rails-kit/internal/testutil"
)

const sampleRoutes = `                                  Prefix Verb   URI Pattern                    Controller#Action
                                    root GET    /                              home#index
                              GET    /users                             users#index
                              POST   /users                             users#create
                         new_user GET    /users/new                         users#new
                        edit_user GET    /users/:id/edit                    users#edit
                              GET    /users/:id                         users#show
                           DELETE /users/:id                         users#destroy`

const sampleRoutesWithNoise = `[DEPRECATION WARNING] Something something
Loading environment...
                                  Prefix Verb   URI Pattern                    Controller#Action
                                    root GET    /                              home#index
                              rails_info GET    /rails/info                    rails/info#properties
                              PATCH/PUT /users/:id                         users#update
                         new_user GET    /users/new                         users#new
                              GET    /users/:id                         users#show`

func TestRun(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, "config", "routes.rb"), "# routes")

	restorePath := stubBundle(t, sampleRoutes)
	defer restorePath()

	out, err := routes.Run(context.Background(), dir, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != sampleRoutes {
		t.Fatalf("output mismatch:\n%s", out)
	}

	assertNoCacheWritten(t, dir)
}

func TestRefresh(t *testing.T) {
	dir := cacheRoot(t)

	restorePath := stubBundle(t, sampleRoutes)
	defer restorePath()

	out, err := routes.Refresh(context.Background(), dir, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != sampleRoutes {
		t.Fatalf("output mismatch:\n%s", out)
	}

	assertCached(t, dir, sampleRoutes)
}

func TestCacheSkipsCacheWhenSourcesChangeDuringGeneration(t *testing.T) {
	dir := t.TempDir()
	routesRb := filepath.Join(dir, "config", "routes.rb")
	testutil.WriteFile(t, routesRb, "# routes")

	restorePath := stubBundleEditing(t, routesRb, "# routes changed mid-run", sampleRoutes)
	defer restorePath()

	stderr := captureStderr(t)

	out, err := routes.Cache(context.Background(), dir, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != sampleRoutes {
		t.Fatalf("output mismatch:\n%s", out)
	}
	if !strings.Contains(stderr(), "route sources changed while rails routes was running; not caching this result") {
		t.Fatalf("expected not-caching warning, got: %q", stderr())
	}

	assertNoCacheWritten(t, dir)
}

func TestRefreshSkipsCacheWhenSourcesChangeDuringGeneration(t *testing.T) {
	dir := t.TempDir()
	routesRb := filepath.Join(dir, "config", "routes.rb")
	testutil.WriteFile(t, routesRb, "# routes")

	restorePath := stubBundleEditing(t, routesRb, "# routes changed mid-run", sampleRoutes)
	defer restorePath()

	stderr := captureStderr(t)

	out, err := routes.Refresh(context.Background(), dir, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != sampleRoutes {
		t.Fatalf("output mismatch:\n%s", out)
	}
	if !strings.Contains(stderr(), "route sources changed while rails routes was running; not caching this result") {
		t.Fatalf("expected not-caching warning, got: %q", stderr())
	}

	assertNoCacheWritten(t, dir)
}

func TestCacheSkipsCacheWhenRoutesDirFileChangesDuringGeneration(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, "config", "routes.rb"), "# routes")
	adminRb := filepath.Join(dir, "config", "routes", "admin.rb")
	testutil.WriteFile(t, adminRb, "# admin")

	restorePath := stubBundleEditing(t, adminRb, "# admin routes changed mid-run", sampleRoutes)
	defer restorePath()

	stderr := captureStderr(t)

	out, err := routes.Cache(context.Background(), dir, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != sampleRoutes {
		t.Fatalf("output mismatch:\n%s", out)
	}
	if !strings.Contains(stderr(), "route sources changed while rails routes was running; not caching this result") {
		t.Fatalf("expected not-caching warning, got: %q", stderr())
	}

	assertNoCacheWritten(t, dir)
}

func TestCacheRegeneratesAfterSkippedCacheWrite(t *testing.T) {
	dir := t.TempDir()
	routesRb := filepath.Join(dir, "config", "routes.rb")
	testutil.WriteFile(t, routesRb, "# routes")

	restoreEditing := stubBundleEditing(t, routesRb, "# routes changed mid-run", sampleRoutes)

	stderr := captureStderr(t)
	out, err := routes.Cache(context.Background(), dir, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != sampleRoutes {
		t.Fatalf("output mismatch:\n%s", out)
	}
	if !strings.Contains(stderr(), "not caching this result") {
		t.Fatalf("expected not-caching warning, got: %q", stderr())
	}
	assertNoCacheWritten(t, dir)
	restoreEditing()

	// The edit and the next cache write can share a filesystem timestamp. Cache reuse requires a strictly newer cache.
	backdate(t, routesRb)

	// A second call, against a stub that no longer edits routesRb and prints
	// different output, must re-run Bundler (nothing was cached) and return
	// the new output — the behavior the bug broke.
	restorePlain := stubBundle(t, sampleRoutesWithNoise)
	defer restorePlain()

	out, err = routes.Cache(context.Background(), dir, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != sampleRoutesWithNoise {
		t.Fatalf("expected regenerated output, got:\n%s", out)
	}

	assertCached(t, dir, sampleRoutesWithNoise)
}

func assertCached(t *testing.T, dir, want string) {
	t.Helper()
	files, err := os.ReadDir(filepath.Join(dir, "tmp"))
	if err != nil || len(files) != 1 {
		t.Fatalf("expected one cache, got %v, %v", files, err)
	}
	defer stubBundle(t, "unexpected")()
	checkCache(t, dir, want)
}

func assertNoCacheWritten(t *testing.T, dir string) {
	t.Helper()
	files, err := os.ReadDir(filepath.Join(dir, "tmp"))
	if len(files) != 0 || (err != nil && !os.IsNotExist(err)) {
		t.Fatalf("unexpected cache files: %v, %v", files, err)
	}
}

func TestCacheReturnsFreshOutputWhenTmpDirCreationFails(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, "config", "routes.rb"), "# routes")

	tmpPath := filepath.Join(dir, "tmp")
	if err := os.WriteFile(tmpPath, []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}

	restorePath := stubBundle(t, sampleRoutes)
	defer restorePath()

	stderr := captureStderr(t)

	out, err := routes.Cache(context.Background(), dir, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != sampleRoutes {
		t.Fatalf("output mismatch:\n%s", out)
	}
	if !strings.Contains(stderr(), "Warning: could not create routes cache directory:") {
		t.Fatalf("expected tmp dir warning, got: %q", stderr())
	}
}

func TestRefreshReturnsFreshOutputWhenCacheFileWriteFails(t *testing.T) {
	dir := cacheRoot(t)
	defer stubBundle(t, sampleRoutes)()
	checkCache(t, dir, sampleRoutes)
	file := onlyCache(t, dir)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0755); err != nil {
		t.Fatal(err)
	}
	var warnings strings.Builder
	out, err := routes.Refresh(t.Context(), dir, &warnings)
	if err != nil || out != sampleRoutes || !strings.Contains(warnings.String(), "Warning: could not write routes cache:") {
		t.Fatalf("output %q, err %v, stderr %s", out, err, &warnings)
	}
	if onlyCache(t, dir) != file {
		t.Fatal("unexpected cache path")
	}
	if _, err := routes.Cache(t.Context(), dir, io.Discard); err == nil || !strings.Contains(err.Error(), "reading routes cache") {
		t.Fatalf("expected read error, got %v", err)
	}
}

func TestFilterSkipsBootNoise(t *testing.T) {
	input := "[DEPRECATION WARNING] Something something\nLoading environment...\n" + sampleRoutes
	out, err := routes.Filter(input, []string{"users"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	lines := strings.SplitN(out, "\n", 2)
	header := lines[0]
	if !strings.Contains(header, "Prefix") || !strings.Contains(header, "Verb") || !strings.Contains(header, "URI Pattern") {
		t.Errorf("header should be the routes header line, got: %q", header)
	}
	if strings.Contains(header, "DEPRECATION") || strings.Contains(header, "Loading") {
		t.Errorf("header must not be a boot noise line, got: %q", header)
	}
}

func TestFilter(t *testing.T) {
	t.Run("matching pattern", func(t *testing.T) {
		out, err := routes.Filter(sampleRoutes, []string{"users"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "users#index") {
			t.Error("missing users#index")
		}
		if strings.Contains(out, "home#index") {
			t.Error("should not include home#index")
		}
	})

	t.Run("no match", func(t *testing.T) {
		_, err := routes.Filter(sampleRoutes, []string{"posts"})
		if err == nil {
			t.Error("expected error for no match")
		}
	})

	t.Run("multiple patterns", func(t *testing.T) {
		out, err := routes.Filter(sampleRoutes, []string{"new_user", "edit_user"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "new_user") {
			t.Error("missing new_user")
		}
		if !strings.Contains(out, "edit_user") {
			t.Error("missing edit_user")
		}
	})
}

func TestFilterNoMatchErrors(t *testing.T) {
	const want = "no routes matching: posts, comments"
	patterns := []string{"posts", "comments"}

	_, err := routes.Filter(sampleRoutes, patterns)
	if !errors.Is(err, routes.ErrNoMatch) || err.Error() != want {
		t.Errorf("Filter error = %v, want ErrNoMatch with message %q", err, want)
	}

	_, err = routes.FilterEntries([]routes.RouteEntry{{Prefix: "root", Verb: "GET", URIPattern: "/"}}, patterns)
	if !errors.Is(err, routes.ErrNoMatch) || err.Error() != want {
		t.Errorf("FilterEntries error = %v, want ErrNoMatch with message %q", err, want)
	}
}

func TestFilterNonTabularOutput(t *testing.T) {
	for name, output := range map[string]string{
		"no header": "Loading app...\nno tabular routes here\n",
		"empty":     "",
		"blank":     "\n  \n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := routes.Filter(output, []string{"posts"})
			if !errors.Is(err, routes.ErrNotTabular) || errors.Is(err, routes.ErrNoMatch) {
				t.Errorf("error = %v, want ErrNotTabular", err)
			}
		})
	}

	t.Run("matching line is still returned", func(t *testing.T) {
		out, err := routes.Filter("Loading app...\nposts here\n", []string{"posts"})
		if err != nil {
			t.Fatal(err)
		}
		if want := "Loading app...\nposts here\n"; out != want {
			t.Errorf("output = %q, want %q", out, want)
		}
	})
}

func TestParseTable(t *testing.T) {
	entries, err := routes.ParseTable(sampleRoutesWithNoise)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(entries) != 5 {
		t.Fatalf("expected 5 entries, got %d: %#v", len(entries), entries)
	}

	if entries[0].Prefix != "root" || entries[0].Verb != "GET" || entries[0].URIPattern != "/" || entries[0].ControllerAction != "home#index" {
		t.Fatalf("unexpected first entry: %#v", entries[0])
	}

	if entries[1].Prefix != "rails_info" || entries[1].ControllerAction != "rails/info#properties" {
		t.Fatalf("unexpected second entry: %#v", entries[1])
	}

	if entries[2].Prefix != "" || entries[2].Verb != "PATCH/PUT" || entries[2].URIPattern != "/users/:id" || entries[2].ControllerAction != "users#update" {
		t.Fatalf("unexpected blank-prefix entry: %#v", entries[2])
	}

	if entries[4].Prefix != "" || entries[4].Verb != "GET" || entries[4].ControllerAction != "users#show" {
		t.Fatalf("unexpected trailing blank-prefix entry: %#v", entries[4])
	}
}

func TestParseTableReturnsErrorWithoutHeader(t *testing.T) {
	_, err := routes.ParseTable("Loading app...\nno tabular routes here\n")
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, routes.ErrNotTabular) || !strings.Contains(err.Error(), "standard tabular format") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func stubBundle(t *testing.T, output string) func() {
	t.Helper()
	binDir := t.TempDir()
	testutil.WriteFakeBundle(t, binDir, output)

	prevPath := os.Getenv("PATH")
	if err := os.Setenv("PATH", binDir+string(os.PathListSeparator)+prevPath); err != nil {
		t.Fatal(err)
	}

	return func() {
		_ = os.Setenv("PATH", prevPath)
	}
}

// stubBundleEditing puts a fake "bundle" on PATH that overwrites target with
// newContent (which must differ in length from target's current content) and
// then prints stdout, simulating an edit landing while `bundle exec rails
// routes` is running.
func stubBundleEditing(t *testing.T, target, newContent, stdout string) func() {
	t.Helper()
	binDir := t.TempDir()
	testutil.WriteFakeBundleEditing(t, binDir, target, newContent, stdout)

	prevPath := os.Getenv("PATH")
	if err := os.Setenv("PATH", binDir+string(os.PathListSeparator)+prevPath); err != nil {
		t.Fatal(err)
	}

	return func() {
		_ = os.Setenv("PATH", prevPath)
	}
}

func captureStderr(t *testing.T) func() string {
	t.Helper()
	oldStderr := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	t.Cleanup(func() {
		_ = w.Close()
		os.Stderr = oldStderr
	})

	return func() string {
		_ = w.Close()
		data, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
}
