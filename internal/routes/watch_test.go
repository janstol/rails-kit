package routes_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/janstol/rails-kit/internal/routes"
	"github.com/janstol/rails-kit/internal/testutil"
)

func TestFingerprintStableWithoutChanges(t *testing.T) {
	dir := t.TempDir()
	routesRb := filepath.Join(dir, "config", "routes.rb")
	routesDir := filepath.Join(dir, "config", "routes")
	if err := os.MkdirAll(routesDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(routesRb, []byte("# routes"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(routesDir, "admin.rb"), []byte("# admin"), 0644); err != nil {
		t.Fatal(err)
	}

	fp1 := routes.Fingerprint(routesRb, routesDir)
	fp2 := routes.Fingerprint(routesRb, routesDir)
	if fp1 != fp2 {
		t.Fatalf("fingerprint changed without modification: %q != %q", fp1, fp2)
	}
}

func TestFingerprintChangesOnModify(t *testing.T) {
	dir := t.TempDir()
	routesRb := filepath.Join(dir, "config", "routes.rb")
	routesDir := filepath.Join(dir, "config", "routes")
	if err := os.MkdirAll(routesDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(routesRb, []byte("# routes"), 0644); err != nil {
		t.Fatal(err)
	}

	before := routes.Fingerprint(routesRb, routesDir)

	newTime := time.Now().Add(1 * time.Hour)
	if err := os.Chtimes(routesRb, newTime, newTime); err != nil {
		t.Fatal(err)
	}

	after := routes.Fingerprint(routesRb, routesDir)
	if before == after {
		t.Fatal("expected fingerprint to change after routes.rb mtime change")
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create symlinks: %v", err)
	}
}

func TestFingerprintChangesOnContentOnly(t *testing.T) {
	config := t.TempDir()
	routesRb := filepath.Join(config, "routes.rb")
	routesDir := filepath.Join(config, "routes")
	nested := filepath.Join(routesDir, "admin", "users.rb")
	testutil.WriteFile(t, routesRb, "# routes")
	testutil.WriteFile(t, nested, "users")

	first := routes.Fingerprint(routesRb, routesDir)
	editInPlace(t, routesRb, "# edited")
	second := routes.Fingerprint(routesRb, routesDir)
	if first == second {
		t.Error("expected fingerprint to change after an edit of routes.rb")
	}
	editInPlace(t, nested, "posts")
	if routes.Fingerprint(routesRb, routesDir) == second {
		t.Error("expected fingerprint to change after an edit of a drawn file")
	}
}

func TestFingerprintFollowsSymlinks(t *testing.T) {
	config := t.TempDir()
	routesRb := filepath.Join(config, "routes.rb")
	routesDir := filepath.Join(config, "routes")
	target := filepath.Join(config, "shared.rb")
	testutil.WriteFile(t, routesRb, "# routes")
	testutil.WriteFile(t, target, "users")
	if err := os.Mkdir(routesDir, 0755); err != nil {
		t.Fatal(err)
	}
	symlink(t, target, filepath.Join(routesDir, "shared.rb"))

	before := routes.Fingerprint(routesRb, routesDir)
	editInPlace(t, target, "posts")
	edited := routes.Fingerprint(routesRb, routesDir)
	if edited == before {
		t.Error("expected fingerprint to change after an edit of the symlink target")
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if routes.Fingerprint(routesRb, routesDir) == edited {
		t.Error("expected fingerprint to change after deleting the symlink target")
	}
}

// linkedRoutes creates config/routes.rb and a directory with api.rb outside config/routes, linked either as config/routes or as config/routes/sub. It returns both route paths and the linked directory.
func linkedRoutes(t *testing.T, config, link string) (routesRb, routesDir, target string) {
	t.Helper()
	routesRb, routesDir = filepath.Join(config, "routes.rb"), filepath.Join(config, "routes")
	target = filepath.Join(t.TempDir(), "shared")
	testutil.WriteFile(t, routesRb, "# routes")
	testutil.WriteFile(t, filepath.Join(target, "api.rb"), "users")
	if link != "routes" {
		if err := os.Mkdir(routesDir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	symlink(t, target, filepath.Join(config, filepath.FromSlash(link)))
	return routesRb, routesDir, target
}

func TestFingerprintFollowsLinkedDirectories(t *testing.T) {
	for _, link := range []string{"routes", "routes/sub"} {
		t.Run(link, func(t *testing.T) {
			routesRb, routesDir, target := linkedRoutes(t, t.TempDir(), link)
			last := routes.Fingerprint(routesRb, routesDir)
			for _, step := range []struct {
				name   string
				change func()
			}{
				{"edit", func() { editInPlace(t, filepath.Join(target, "api.rb"), "posts") }},
				{"add", func() { testutil.WriteFile(t, filepath.Join(target, "nested", "new.rb"), "new") }},
				{"nested edit", func() { editInPlace(t, filepath.Join(target, "nested", "new.rb"), "old") }},
				{"delete", func() {
					if err := os.Remove(filepath.Join(target, "api.rb")); err != nil {
						t.Fatal(err)
					}
				}},
			} {
				step.change()
				next := routes.Fingerprint(routesRb, routesDir)
				if next == last {
					t.Errorf("fingerprint did not change after %s", step.name)
				}
				if routes.Fingerprint(routesRb, routesDir) != next {
					t.Errorf("fingerprint is not stable after %s", step.name)
				}
				last = next
			}
		})
	}
}

func TestFingerprintLinkedDirectoryCycle(t *testing.T) {
	for _, tc := range []struct {
		name  string
		links map[string]string // link to target, both relative to config
	}{
		{"itself", map[string]string{"routes/loop": "routes"}},
		{"parent", map[string]string{"routes/loop": "."}},
		{"two directories", map[string]string{"routes/a/b": "routes/b", "routes/b/a": "routes/a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := t.TempDir()
			routesRb, routesDir := filepath.Join(config, "routes.rb"), filepath.Join(config, "routes")
			testutil.WriteFile(t, routesRb, "# routes")
			files := []string{filepath.Join(routesDir, "a", "api.rb"), filepath.Join(routesDir, "b", "api.rb")}
			for _, file := range files {
				testutil.WriteFile(t, file, "users")
			}
			for link, target := range tc.links {
				symlink(t, filepath.Join(config, target), filepath.Join(config, link))
			}
			last := routes.Fingerprint(routesRb, routesDir)
			for _, file := range files {
				editInPlace(t, file, "posts")
				next := routes.Fingerprint(routesRb, routesDir)
				if next == last {
					t.Errorf("fingerprint did not change after an edit of %s", file)
				}
				last = next
			}
		})
	}
}

func TestFingerprintRetargetedLink(t *testing.T) {
	for _, link := range []string{"routes", "routes/sub"} {
		t.Run(link, func(t *testing.T) {
			config := t.TempDir()
			routesRb, routesDir, _ := linkedRoutes(t, config, link)
			before := routes.Fingerprint(routesRb, routesDir)

			other := t.TempDir()
			testutil.WriteFile(t, filepath.Join(other, "web.rb"), "posts")
			path := filepath.Join(config, filepath.FromSlash(link))
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			symlink(t, other, path)
			if routes.Fingerprint(routesRb, routesDir) == before {
				t.Error("expected fingerprint to change after the link points to another directory")
			}
		})
	}
}

func TestFingerprintRetargetedLinkToVisitedDirectory(t *testing.T) {
	config := t.TempDir()
	routesRb, routesDir := filepath.Join(config, "routes.rb"), filepath.Join(config, "routes")
	testutil.WriteFile(t, routesRb, "# routes")
	a, b := filepath.Join(routesDir, "a"), filepath.Join(routesDir, "b")
	testutil.WriteFile(t, filepath.Join(a, "api.rb"), "users")
	testutil.WriteFile(t, filepath.Join(b, "api.rb"), "posts")
	past := time.Now().Add(-time.Hour)
	for _, dir := range []string{a, b} {
		if err := os.Chtimes(dir, past, past); err != nil {
			t.Fatal(err)
		}
	}
	// The link that changes is outside config/routes, so that no scanned directory gets a new modification time.
	external := filepath.Join(t.TempDir(), "current")
	symlink(t, a, external)
	symlink(t, external, filepath.Join(routesDir, "current"))

	before := routes.Fingerprint(routesRb, routesDir)
	if err := os.Remove(external); err != nil {
		t.Fatal(err)
	}
	symlink(t, b, external)
	if routes.Fingerprint(routesRb, routesDir) == before {
		t.Error("expected fingerprint to change after the link points to another visited directory")
	}
}

// oldFingerprint is the scan from before linked directories were followed.
func oldFingerprint(t *testing.T, routesRb, routesDir string) string {
	t.Helper()
	h := sha256.New()
	add := func(path string) {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.IsDir() {
			_, _ = fmt.Fprintf(h, "%s\x00dir:%d\x00", filepath.ToSlash(path), info.ModTime().UnixNano())
			return
		}
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fmt.Fprintf(h, "%s\x00%d:%d\x00content:%x\x00", filepath.ToSlash(path), info.ModTime().UnixNano(), info.Size(), sha256.Sum256(content))
	}
	add(routesRb)
	err := filepath.WalkDir(routesDir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && (d.IsDir() || strings.HasSuffix(path, ".rb")) {
			add(path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestFingerprintUnchangedForPlainTree(t *testing.T) {
	config := t.TempDir()
	routesRb, routesDir := filepath.Join(config, "routes.rb"), filepath.Join(config, "routes")
	testutil.WriteFile(t, routesRb, "# routes")
	for _, name := range []string{"admin.rb", "admin/users.rb", "admin/deep/x.rb", "admin-old/y.rb", "empty.d/notes.txt", "z.rb/inner.rb", "notes.txt"} {
		testutil.WriteFile(t, filepath.Join(routesDir, filepath.FromSlash(name)), name)
	}
	if got, want := routes.Fingerprint(routesRb, routesDir), oldFingerprint(t, routesRb, routesDir); got != want {
		t.Errorf("fingerprint = %s, want %s", got, want)
	}
}

func TestFingerprintChangesOnAdd(t *testing.T) {
	dir := t.TempDir()
	routesRb := filepath.Join(dir, "config", "routes.rb")
	routesDir := filepath.Join(dir, "config", "routes")
	if err := os.MkdirAll(routesDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(routesRb, []byte("# routes"), 0644); err != nil {
		t.Fatal(err)
	}

	before := routes.Fingerprint(routesRb, routesDir)

	if err := os.WriteFile(filepath.Join(routesDir, "admin.rb"), []byte("# admin"), 0644); err != nil {
		t.Fatal(err)
	}

	after := routes.Fingerprint(routesRb, routesDir)
	if before == after {
		t.Fatal("expected fingerprint to change after adding a route file")
	}
}

func TestFingerprintChangesOnDelete(t *testing.T) {
	dir := t.TempDir()
	routesRb := filepath.Join(dir, "config", "routes.rb")
	routesDir := filepath.Join(dir, "config", "routes")
	if err := os.MkdirAll(routesDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(routesRb, []byte("# routes"), 0644); err != nil {
		t.Fatal(err)
	}
	adminFile := filepath.Join(routesDir, "admin.rb")
	if err := os.WriteFile(adminFile, []byte("# admin"), 0644); err != nil {
		t.Fatal(err)
	}

	before := routes.Fingerprint(routesRb, routesDir)

	if err := os.Remove(adminFile); err != nil {
		t.Fatal(err)
	}

	after := routes.Fingerprint(routesRb, routesDir)
	if before == after {
		t.Fatal("expected fingerprint to change after deleting a route file")
	}
}

func TestFingerprintChangesOnNewSubdir(t *testing.T) {
	dir := t.TempDir()
	routesRb := filepath.Join(dir, "config", "routes.rb")
	routesDir := filepath.Join(dir, "config", "routes")
	if err := os.MkdirAll(routesDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(routesRb, []byte("# routes"), 0644); err != nil {
		t.Fatal(err)
	}

	before := routes.Fingerprint(routesRb, routesDir)

	if err := os.MkdirAll(filepath.Join(routesDir, "admin"), 0755); err != nil {
		t.Fatal(err)
	}

	after := routes.Fingerprint(routesRb, routesDir)
	if before == after {
		t.Fatal("expected fingerprint to change after adding a new subdirectory")
	}
}

func TestFingerprintWorksWithoutRoutesDir(t *testing.T) {
	dir := t.TempDir()
	routesRb := filepath.Join(dir, "config", "routes.rb")
	if err := os.MkdirAll(filepath.Dir(routesRb), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(routesRb, []byte("# routes"), 0644); err != nil {
		t.Fatal(err)
	}

	routesDir := filepath.Join(dir, "config", "routes")
	fp1 := routes.Fingerprint(routesRb, routesDir)
	fp2 := routes.Fingerprint(routesRb, routesDir)
	if fp1 != fp2 {
		t.Fatal("expected stable fingerprint when config/routes/ is absent")
	}

	if err := os.MkdirAll(routesDir, 0755); err != nil {
		t.Fatal(err)
	}
	fp3 := routes.Fingerprint(routesRb, routesDir)
	if fp1 == fp3 {
		t.Fatal("expected fingerprint to change when config/routes/ appears")
	}
}

// triggerRender changes routesRb's mtime once and waits for a render to be
// observed on renderCh. It no longer needs a retry loop: that loop existed
// only to dodge a race against Watch computing its own baseline fingerprint
// internally, which the explicit baseline parameter removes.
func triggerRender(t *testing.T, routesRb string, renderCh <-chan struct{}) bool {
	t.Helper()
	newTime := time.Now().Add(time.Hour)
	if err := os.Chtimes(routesRb, newTime, newTime); err != nil {
		t.Fatal(err)
	}
	select {
	case <-renderCh:
		return true
	case <-time.After(2 * time.Second):
		return false
	}
}

func TestWatchRendersOnChange(t *testing.T) {
	dir := t.TempDir()
	routesRb := filepath.Join(dir, "config", "routes.rb")
	routesDir := filepath.Join(dir, "config", "routes")
	if err := os.MkdirAll(routesDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(routesRb, []byte("# routes"), 0644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	renderCh := make(chan struct{}, 100)
	render := func() error {
		select {
		case renderCh <- struct{}{}:
		default:
		}
		return nil
	}

	baseline := routes.Fingerprint(routesRb, routesDir)
	watchDone := make(chan error, 1)
	go func() {
		watchDone <- routes.Watch(ctx, routesRb, routesDir, baseline, 5*time.Millisecond, render, nil)
	}()

	if !triggerRender(t, routesRb, renderCh) {
		t.Fatal("expected Watch to render after routes.rb changed")
	}

	cancel()
	select {
	case err := <-watchDone:
		if err != nil {
			t.Fatalf("Watch returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Watch did not return promptly after context cancellation")
	}
}

func TestWatchRendersOnContentOnlyChange(t *testing.T) {
	config := t.TempDir()
	routesRb := filepath.Join(config, "routes.rb")
	routesDir := filepath.Join(config, "routes")
	testutil.WriteFile(t, routesRb, "# routes")

	// The edit is complete before Watch starts, so that it cannot see an intermediate size or time.
	baseline := routes.Fingerprint(routesRb, routesDir)
	editInPlace(t, routesRb, "# edited")

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	renders := 0
	err := routes.Watch(ctx, routesRb, routesDir, baseline, 5*time.Millisecond, func() error {
		renders++
		cancel()
		return nil
	}, nil)
	if err != nil || renders != 1 {
		t.Fatalf("renders = %d, err = %v", renders, err)
	}
}

func TestWatchRendersOnLinkedDirectoryChange(t *testing.T) {
	for _, link := range []string{"routes", "routes/sub"} {
		t.Run(link, func(t *testing.T) {
			routesRb, routesDir, target := linkedRoutes(t, t.TempDir(), link)
			baseline := routes.Fingerprint(routesRb, routesDir)
			editInPlace(t, filepath.Join(target, "api.rb"), "posts")

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			renders := 0
			err := routes.Watch(ctx, routesRb, routesDir, baseline, 5*time.Millisecond, func() error {
				renders++
				cancel()
				return nil
			}, nil)
			if err != nil || renders != 1 {
				t.Fatalf("renders = %d, err = %v", renders, err)
			}
		})
	}
}

func TestWatchRendersForChangeDuringInitialRender(t *testing.T) {
	dir := t.TempDir()
	routesRb := filepath.Join(dir, "config", "routes.rb")
	routesDir := filepath.Join(dir, "config", "routes")
	if err := os.MkdirAll(routesDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(routesRb, []byte("# routes"), 0644); err != nil {
		t.Fatal(err)
	}

	// Capture the baseline the way a caller does, before its own initial
	// render — then simulate an edit landing during that render.
	baseline := routes.Fingerprint(routesRb, routesDir)

	newTime := time.Now().Add(time.Hour)
	if err := os.Chtimes(routesRb, newTime, newTime); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	renderCh := make(chan struct{}, 100)
	render := func() error {
		select {
		case renderCh <- struct{}{}:
		default:
		}
		return nil
	}

	watchDone := make(chan error, 1)
	go func() {
		watchDone <- routes.Watch(ctx, routesRb, routesDir, baseline, 5*time.Millisecond, render, nil)
	}()

	select {
	case <-renderCh:
	case <-time.After(2 * time.Second):
		t.Fatal("expected Watch to render for the edit that landed before Watch started, since baseline was captured before the edit")
	}

	cancel()
	select {
	case err := <-watchDone:
		if err != nil {
			t.Fatalf("Watch returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Watch did not return promptly after context cancellation")
	}
}

func TestWatchReturnsPromptlyOnContextCancel(t *testing.T) {
	dir := t.TempDir()
	routesRb := filepath.Join(dir, "config", "routes.rb")
	routesDir := filepath.Join(dir, "config", "routes")
	if err := os.MkdirAll(filepath.Dir(routesRb), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(routesRb, []byte("# routes"), 0644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())

	baseline := routes.Fingerprint(routesRb, routesDir)
	watchDone := make(chan error, 1)
	go func() {
		watchDone <- routes.Watch(ctx, routesRb, routesDir, baseline, time.Second, func() error { return nil }, nil)
	}()

	cancel()

	select {
	case err := <-watchDone:
		if err != nil {
			t.Fatalf("Watch returned error: %v", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("Watch did not return promptly after context cancellation")
	}
}

func TestWatchKeepsPollingAfterRenderError(t *testing.T) {
	dir := t.TempDir()
	routesRb := filepath.Join(dir, "config", "routes.rb")
	routesDir := filepath.Join(dir, "config", "routes")
	if err := os.MkdirAll(routesDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(routesRb, []byte("# routes"), 0644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var renderCount, errCount int
	renderCh := make(chan struct{}, 100)
	render := func() error {
		mu.Lock()
		renderCount++
		mu.Unlock()
		select {
		case renderCh <- struct{}{}:
		default:
		}
		return fmt.Errorf("boom")
	}
	onErr := func(error) {
		mu.Lock()
		errCount++
		mu.Unlock()
	}

	baseline := routes.Fingerprint(routesRb, routesDir)
	watchDone := make(chan error, 1)
	go func() {
		watchDone <- routes.Watch(ctx, routesRb, routesDir, baseline, 5*time.Millisecond, render, onErr)
	}()

	// Two separate changes should each produce a render (and onErr call)
	// despite render always returning an error.
	for i := range 2 {
		if !triggerRender(t, routesRb, renderCh) {
			t.Fatalf("expected render #%d after change", i+1)
		}
	}

	cancel()
	select {
	case err := <-watchDone:
		if err != nil {
			t.Fatalf("Watch returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Watch did not return promptly after context cancellation")
	}

	mu.Lock()
	defer mu.Unlock()
	if renderCount < 2 {
		t.Fatalf("expected at least 2 renders despite errors, got %d", renderCount)
	}
	if errCount < 2 {
		t.Fatalf("expected onErr called at least twice, got %d", errCount)
	}
}
