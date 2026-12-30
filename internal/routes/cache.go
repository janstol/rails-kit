package routes

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/janstol/rails-kit/internal/railsroot"
)

const cacheVersion = 1

type cacheRecord struct {
	Version     int
	Environment string
	Sources     cacheSources
	Output      []byte
}

type cacheSources struct {
	Routes   string
	Lockfile string
}

func cachePath(root, env string) string {
	return filepath.Join(root, "tmp", fmt.Sprintf("routes_cache_v%d_%x.json", cacheVersion, sha256.Sum256([]byte(env))))
}

func snapshot(root string) (cacheSources, time.Time, error) {
	fingerprint, latest, err := routeFingerprint(filepath.Join(root, "config", "routes.rb"), filepath.Join(root, "config", "routes"))
	if err != nil {
		return cacheSources{}, latest, err
	}
	lock, err := os.ReadFile(filepath.Join(root, "Gemfile.lock"))
	state := "missing"
	if err == nil {
		state = fmt.Sprintf("%x", sha256.Sum256(lock))
	} else if !os.IsNotExist(err) {
		return cacheSources{}, latest, err
	}
	return cacheSources{Routes: fingerprint, Lockfile: state}, latest, nil
}

// Read the timestamp and record from the same open file, even if another writer replaces it.
func readCache(path, env string, sources cacheSources, latest time.Time) ([]byte, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		if info, statErr := os.Stat(filepath.Dir(path)); statErr == nil && !info.IsDir() {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.ModTime().After(latest) {
		return nil, err
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	var record cacheRecord
	if json.Unmarshal(data, &record) != nil || record.Version != cacheVersion || record.Environment != env || record.Sources != sources || !hasRouteRows(string(record.Output)) {
		return nil, nil
	}
	return record.Output, nil
}

// Refresh regenerates only the current environment's routes.
func Refresh(ctx context.Context, root string, stderr io.Writer) (string, error) {
	return cachedRoutes(ctx, root, stderr, true)
}

// Cache reuses the current environment's routes while their inputs are unchanged.
func Cache(ctx context.Context, root string, stderr io.Writer) (string, error) {
	return cachedRoutes(ctx, root, stderr, false)
}

func cachedRoutes(ctx context.Context, root string, stderr io.Writer, refresh bool) (string, error) {
	if stderr == nil {
		stderr = os.Stderr
	}
	env := railsroot.Environment()
	path := cachePath(root, env)
	before, latest, sourceErr := snapshot(root)
	if !refresh && sourceErr == nil {
		data, err := readCache(path, env, before, latest)
		if err != nil {
			return "", fmt.Errorf("reading routes cache: %w", err)
		}
		if data != nil {
			return string(data), nil
		}
	}
	out, err := Run(ctx, root, stderr)
	if err != nil {
		return "", err
	}
	if sourceErr == nil {
		var after cacheSources
		after, _, sourceErr = snapshot(root)
		if sourceErr == nil && before != after {
			_, _ = fmt.Fprintln(stderr, "Warning: route sources changed while rails routes was running; not caching this result")
			return out, nil
		}
	}
	if sourceErr != nil {
		_, _ = fmt.Fprintf(stderr, "Warning: could not check route sources: %v; not caching this result\n", sourceErr)
		return out, nil
	}
	if !hasRouteRows(out) {
		_, _ = fmt.Fprintln(stderr, "Warning: rails routes printed no routes table; not caching this result")
		return out, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		_, _ = fmt.Fprintf(stderr, "Warning: could not create routes cache directory: %v\n", err)
		return out, nil
	}
	data, err := json.Marshal(cacheRecord{Version: cacheVersion, Environment: env, Sources: before, Output: []byte(out)})
	if err == nil {
		err = writeFileAtomic(path, data, 0644)
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "Warning: could not write routes cache: %v\n", err)
	}
	return out, nil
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
