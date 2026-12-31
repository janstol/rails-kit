package routes_test

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/janstol/rails-kit/internal/routes"
	"github.com/janstol/rails-kit/internal/testutil"
)

func cacheRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	rb := filepath.Join(root, "config", "routes.rb")
	testutil.WriteFile(t, rb, "# routes")
	backdate(t, rb)
	return root
}

func backdate(t *testing.T, path string) {
	t.Helper()
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
}

// editInPlace changes only the content of a file and keeps its size and modification time.
func editInPlace(t *testing.T, path, content string) {
	t.Helper()
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	testutil.WriteFile(t, path, content)
	if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("size or time of %s changed: %d %v, want %d %v", path, after.Size(), after.ModTime(), before.Size(), before.ModTime())
	}
}

// routesTable is minimal rails routes output that differs by name. Other output is not cached.
func routesTable(name string) string {
	return "Prefix Verb URI Pattern Controller#Action\n" + name + " GET /" + name + " " + name + "#index\n"
}

func onlyCache(t *testing.T, root string) string {
	t.Helper()
	files, err := os.ReadDir(filepath.Join(root, "tmp"))
	if err != nil || len(files) != 1 || !strings.HasPrefix(files[0].Name(), "routes_cache_v") {
		t.Fatalf("expected one scoped cache, got %v, %v", files, err)
	}
	return filepath.Join(root, "tmp", files[0].Name())
}

func checkCache(t *testing.T, root, want string) {
	t.Helper()
	got, err := routes.Cache(t.Context(), root, io.Discard)
	if err != nil || got != want {
		t.Fatalf("Cache = %q, %v, want %q", got, err, want)
	}
}

func TestCacheEnvironment(t *testing.T) {
	root := cacheRoot(t)
	for _, key := range []string{"RAILS_ENV", "RACK_ENV"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	testutil.WriteFakeBundle(t, bin, routesTable("dev"))
	checkCache(t, root, routesTable("dev"))
	testutil.WriteFakeBundle(t, bin, routesTable("test"))
	t.Setenv("RAILS_ENV", "test")
	checkCache(t, root, routesTable("test"))
	testutil.WriteFakeBundle(t, bin, routesTable("fresh"))
	t.Setenv("RAILS_ENV", "")
	t.Setenv("RACK_ENV", "")
	checkCache(t, root, routesTable("dev"))
	t.Setenv("RACK_ENV", "test")
	checkCache(t, root, routesTable("test"))
	t.Setenv("RAILS_ENV", "development")
	checkCache(t, root, routesTable("dev"))
	if got, err := routes.Refresh(t.Context(), root, io.Discard); err != nil || got != routesTable("fresh") {
		t.Fatalf("refresh = %q, %v", got, err)
	}
	testutil.WriteFakeBundle(t, bin, routesTable("unexpected"))
	checkCache(t, root, routesTable("fresh"))
	t.Setenv("RAILS_ENV", "test")
	checkCache(t, root, routesTable("test"))
}

func TestCacheIgnoresLegacyFiles(t *testing.T) {
	root := cacheRoot(t)
	t.Setenv("RAILS_ENV", "../../odd /"+strings.Repeat("x", 300))
	for _, name := range []string{"routes_cache.txt", "routes_dir.flag"} {
		testutil.WriteFile(t, filepath.Join(root, "tmp", name), "legacy")
	}
	defer stubBundle(t, routesTable("current"))()
	checkCache(t, root, routesTable("current"))
	files, err := os.ReadDir(filepath.Join(root, "tmp"))
	if err != nil || len(files) != 3 {
		t.Fatalf("cache files = %v, %v", files, err)
	}
	for _, file := range files {
		if strings.HasPrefix(file.Name(), "routes_cache_v") && !strings.Contains(file.Name(), "odd") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, "tmp", file.Name()))
		if err != nil || string(data) != "legacy" {
			t.Fatalf("changed legacy file %s: %q, %v", file.Name(), data, err)
		}
	}
}

func TestCacheInvalidation(t *testing.T) {
	for _, change := range []string{"routes.rb", "same size and time", "nested same size and time", "nested edit", "nested deletion", "directory removal", "directory creation", "equal timestamp", "non-Ruby edit", "lock creation", "lock removal", "lock content", "unreadable lock", "missing routes", "linked routes directory", "linked subdirectory"} {
		t.Run(change, func(t *testing.T) {
			root := cacheRoot(t)
			rb := filepath.Join(root, "config", "routes.rb")
			dir := filepath.Join(root, "config", "routes")
			nested := filepath.Join(dir, "admin", "users.rb")
			other := filepath.Join(dir, "notes.txt")
			lock := filepath.Join(root, "Gemfile.lock")
			var linked string
			switch change {
			case "directory creation", "equal timestamp":
			case "linked routes directory", "linked subdirectory":
				link := "routes"
				if change == "linked subdirectory" {
					link = "routes/sub"
				}
				_, _, target := linkedRoutes(t, filepath.Dir(rb), link)
				linked = filepath.Join(target, "api.rb")
				for _, path := range []string{rb, linked, target, dir} {
					backdate(t, path)
				}
			default:
				testutil.WriteFile(t, nested, "users")
				testutil.WriteFile(t, other, "text")
				backdate(t, nested)
				backdate(t, filepath.Dir(nested))
				backdate(t, dir)
			}
			if change == "lock removal" || change == "lock content" {
				testutil.WriteFile(t, lock, "one")
				backdate(t, lock)
			}
			defer stubBundle(t, routesTable("old"))()
			checkCache(t, root, routesTable("old"))
			file := onlyCache(t, root)
			defer stubBundle(t, routesTable("new"))()
			checkCache(t, root, routesTable("old"))
			want := routesTable("new")
			var err error
			switch change {
			case "routes.rb":
				testutil.WriteFile(t, rb, "changed routes")
			case "same size and time":
				editInPlace(t, rb, "# edited")
			case "nested same size and time":
				editInPlace(t, nested, "posts")
			case "nested edit":
				testutil.WriteFile(t, nested, "changed users")
			case "linked routes directory", "linked subdirectory":
				editInPlace(t, linked, "posts")
			case "nested deletion":
				err = os.Remove(nested)
			case "directory removal":
				err = os.RemoveAll(dir)
			case "directory creation":
				err = os.Mkdir(dir, 0755)
				backdate(t, dir)
			case "equal timestamp":
				info, e := os.Stat(rb)
				if e != nil {
					t.Fatal(e)
				}
				err = os.Chtimes(file, info.ModTime(), info.ModTime())
			case "non-Ruby edit":
				testutil.WriteFile(t, other, "changed")
				want = routesTable("old")
			case "lock creation":
				testutil.WriteFile(t, lock, "")
			case "lock removal":
				err = os.Remove(lock)
			case "lock content":
				info, e := os.Stat(lock)
				if e != nil {
					t.Fatal(e)
				}
				testutil.WriteFile(t, lock, "two")
				err = os.Chtimes(lock, info.ModTime(), info.ModTime())
			case "unreadable lock":
				err = os.Mkdir(lock, 0755)
			case "missing routes":
				err = os.Remove(rb)
			}
			if err != nil {
				t.Fatal(err)
			}
			checkCache(t, root, want)
			if change == "unreadable lock" || change == "missing routes" {
				defer stubBundle(t, routesTable("again"))()
				checkCache(t, root, routesTable("again"))
			}
		})
	}
}

func TestCacheCorruption(t *testing.T) {
	root := cacheRoot(t)
	defer stubBundle(t, routesTable("old"))()
	checkCache(t, root, routesTable("old"))
	file := onlyCache(t, root)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	defer stubBundle(t, routesTable("new"))()
	for key, value := range map[string]any{"Version": 99, "Environment": "wrong", "Sources": nil, "Output": nil} {
		var record map[string]any
		if err := json.Unmarshal(data, &record); err != nil {
			t.Fatal(err)
		}
		record[key] = value
		corrupt, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		testutil.WriteFile(t, file, string(corrupt))
		checkCache(t, root, routesTable("new"))
	}
	testutil.WriteFile(t, file, "{")
	checkCache(t, root, routesTable("new"))
}

func TestLockChangesDuringBoot(t *testing.T) {
	for _, change := range []string{"create", "edit", "remove"} {
		t.Run(change, func(t *testing.T) {
			root := cacheRoot(t)
			lock := filepath.Join(root, "Gemfile.lock")
			if change != "create" {
				testutil.WriteFile(t, lock, "one")
			}
			if change == "remove" {
				if runtime.GOOS == "windows" {
					t.Skip("uses a shell script")
				}
				bin := t.TempDir()
				t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
				if err := os.WriteFile(filepath.Join(bin, "bundle"), []byte("#!/bin/sh\nrm Gemfile.lock && printf '%s' '"+routesTable("result")+"'\n"), 0755); err != nil {
					t.Fatal(err)
				}
			} else {
				defer stubBundleEditing(t, lock, "changed", routesTable("result"))()
			}
			checkCache(t, root, routesTable("result"))
			assertNoCacheWritten(t, root)
		})
	}
}

func TestCacheSkipsCacheWhenContentChangesDuringGeneration(t *testing.T) {
	root := cacheRoot(t)
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	testutil.WriteFakeBundleEditingInPlace(t, bin, filepath.Join(root, "config", "routes.rb"), "# edited", routesTable("result"))
	checkCache(t, root, routesTable("result"))
	assertNoCacheWritten(t, root)
}

func TestCacheWithDanglingSymlink(t *testing.T) {
	for _, name := range []string{".#admin.rb", "gone"} {
		t.Run(name, func(t *testing.T) {
			root := cacheRoot(t)
			link := filepath.Join(root, "config", "routes", name)
			if err := os.Mkdir(filepath.Dir(link), 0755); err != nil {
				t.Fatal(err)
			}
			symlink(t, "user@host.123", link)
			defer stubBundle(t, routesTable("old"))()
			checkCache(t, root, routesTable("old"))
			onlyCache(t, root)
		})
	}
}

func TestCacheWithUnresolvableSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink loops are reported differently")
	}
	root := cacheRoot(t)
	link := filepath.Join(root, "config", "routes", "loop")
	if err := os.Mkdir(filepath.Dir(link), 0755); err != nil {
		t.Fatal(err)
	}
	symlink(t, "loop", link)
	defer stubBundle(t, routesTable("old"))()
	checkCache(t, root, routesTable("old"))
	assertNoCacheWritten(t, root)
}

func TestCacheWithDirectoryNamedLikeRouteFile(t *testing.T) {
	root := cacheRoot(t)
	dir := filepath.Join(root, "config", "routes", "x.rb")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	defer stubBundle(t, routesTable("old"))()
	checkCache(t, root, routesTable("old"))
	onlyCache(t, root)
}

func TestCacheWithUnreadableRouteFile(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file permissions do not prevent reading")
	}
	root := cacheRoot(t)
	nested := filepath.Join(root, "config", "routes", "admin.rb")
	testutil.WriteFile(t, nested, "admin")
	backdate(t, nested)
	backdate(t, filepath.Dir(nested))
	if err := os.Chmod(nested, 0); err != nil {
		t.Fatal(err)
	}
	defer stubBundle(t, routesTable("old"))()
	checkCache(t, root, routesTable("old"))
	assertNoCacheWritten(t, root)

	if err := os.Chmod(nested, 0644); err != nil {
		t.Fatal(err)
	}
	checkCache(t, root, routesTable("old"))
	onlyCache(t, root)
	defer stubBundle(t, routesTable("unexpected"))()
	checkCache(t, root, routesTable("old"))
}

func TestConcurrentRefresh(t *testing.T) {
	root := cacheRoot(t)
	output := routesTable("users") + strings.Repeat(" users GET /users users#index\n", 2000)
	defer stubBundle(t, output)()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			run := routes.Refresh
			if i%2 == 0 {
				run = routes.Cache
			}
			if got, err := run(t.Context(), root, io.Discard); err != nil || got != output {
				t.Errorf("writer %d: %d bytes, %v", i, len(got), err)
			}
		})
	}
	wg.Wait()
	onlyCache(t, root)
	defer stubBundle(t, routesTable("unexpected"))()
	checkCache(t, root, output)
}

func TestFailedRefreshPreservesCache(t *testing.T) {
	root := cacheRoot(t)
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	testutil.WriteFakeBundle(t, bin, routesTable("working"))
	checkCache(t, root, routesTable("working"))
	testutil.WriteFakeBundleFailing(t, bin, "boot failed", 1)
	if _, err := routes.Refresh(t.Context(), root, io.Discard); err == nil {
		t.Fatal("expected boot failure")
	}
	checkCache(t, root, routesTable("working"))
}

func TestUnusableOutputIsNotCached(t *testing.T) {
	const header = "Prefix Verb URI Pattern Controller#Action\n"
	for name, output := range map[string]string{
		"no table":    "bad output\n",
		"empty":       "",
		"no routes":   "You don't have any routes defined!\n",
		"header only": header,
		"broken rows": header + "bad output\n",
	} {
		t.Run(name, func(t *testing.T) {
			root := cacheRoot(t)
			bin := t.TempDir()
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

			testutil.WriteFakeBundle(t, bin, output)
			var stderr strings.Builder
			got, err := routes.Refresh(t.Context(), root, &stderr)
			if err != nil || got != output {
				t.Fatalf("Refresh = %q, %v, want the raw output", got, err)
			}
			if !strings.Contains(stderr.String(), "not caching this result") {
				t.Errorf("stderr = %q, want a warning", stderr.String())
			}
			assertNoCacheWritten(t, root)

			testutil.WriteFakeBundle(t, bin, routesTable("good"))
			checkCache(t, root, routesTable("good"))

			testutil.WriteFakeBundle(t, bin, output)
			if got, err := routes.Refresh(t.Context(), root, io.Discard); err != nil || got != output {
				t.Fatalf("second Refresh = %q, %v, want the raw output", got, err)
			}
			checkCache(t, root, routesTable("good"))
		})
	}
}

func TestUnusableCacheEntryIsAMiss(t *testing.T) {
	root := cacheRoot(t)
	defer stubBundle(t, routesTable("old"))()
	checkCache(t, root, routesTable("old"))
	file := onlyCache(t, root)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]any
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	record["Output"] = []byte("bad output\n")
	bad, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	testutil.WriteFile(t, file, string(bad))
	defer stubBundle(t, routesTable("new"))()
	checkCache(t, root, routesTable("new"))
	defer stubBundle(t, routesTable("unexpected"))()
	checkCache(t, root, routesTable("new"))
}
