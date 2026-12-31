package routes_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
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
