package routes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Fingerprint tracks the metadata and content of route files and the route directories for watch, including transitions into and out of error states. Content is always read, because an edit can keep the size and modification time.
func Fingerprint(routesRb, routesDir string) string {
	value, _, _ := routeFingerprint(routesRb, routesDir)
	return value
}

// Cache reuse additionally requires a successful scan and a strictly newer cache timestamp.
func routeFingerprint(routesRb, routesDir string) (string, time.Time, error) {
	h := sha256.New()
	var latest time.Time
	var scanErr error
	add := func(path string, info fs.FileInfo, err error) {
		_, _ = fmt.Fprintf(h, "%s\x00", filepath.ToSlash(path))
		if err != nil {
			scanErr = err
			_, _ = fmt.Fprintf(h, "err:%v\x00", err)
			return
		}
		if info.ModTime().After(latest) {
			latest = info.ModTime()
		}
		if info.IsDir() {
			_, _ = fmt.Fprintf(h, "dir:%d\x00", info.ModTime().UnixNano())
		} else {
			_, _ = fmt.Fprintf(h, "%d:%d\x00", info.ModTime().UnixNano(), info.Size())
		}
	}
	addContent := func(path string) error {
		content, err := os.ReadFile(path)
		if err == nil {
			_, _ = fmt.Fprintf(h, "content:%x\x00", sha256.Sum256(content))
		}
		return err
	}
	info, err := os.Stat(routesRb)
	add(routesRb, info, err)
	if err == nil {
		if !info.Mode().IsRegular() {
			scanErr = fmt.Errorf("%s is not a regular file", routesRb)
		} else if err := addContent(routesRb); err != nil {
			add(routesRb, nil, err)
		}
	}
	dir, err := os.Stat(routesDir)
	switch {
	case os.IsNotExist(err):
		_, _ = fmt.Fprintf(h, "%s\x00absent\x00", filepath.ToSlash(routesDir))
	case err != nil:
		add(routesDir, nil, err)
	default:
		add(routesDir, dir, nil)
		if !dir.IsDir() {
			scanErr = fmt.Errorf("%s is not a directory", routesDir)
		}
		_ = filepath.WalkDir(routesDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				add(path, nil, err)
				return nil
			}
			if path != routesDir && (d.IsDir() || strings.HasSuffix(path, ".rb")) {
				info, err := d.Info()
				add(path, info, err)
				if err != nil || d.IsDir() {
					return nil
				}
				// Follow symlinks, and do not block on a named pipe.
				info, err = os.Stat(path)
				if err == nil && info.Mode().IsRegular() {
					err = addContent(path)
				}
				if os.IsNotExist(err) {
					// A dangling symlink, such as an Emacs lock file, or a file deleted during the scan.
					_, _ = fmt.Fprint(h, "missing\x00")
				} else if err != nil {
					add(path, nil, err)
				}
			}
			return nil
		})
	}
	return hex.EncodeToString(h.Sum(nil)), latest, scanErr
}

// Watch polls the route sources every interval and calls render whenever the
// fingerprint changes from baseline. The caller must capture baseline with
// Fingerprint(routesRb, routesDir) before its own initial render, so that an
// edit landing during that render is not folded into the baseline and lost.
// A render error is handed to onErr (if non-nil) and does not stop the loop —
// a syntax error saved into routes.rb, or a failing Rails boot, is exactly
// when watch mode needs to survive. Watch returns nil when ctx is canceled.
func Watch(ctx context.Context, routesRb, routesDir, baseline string, interval time.Duration,
	render func() error, onErr func(error)) error {
	last := baseline

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			fp := Fingerprint(routesRb, routesDir)
			if fp == last {
				continue
			}
			last = fp
			if err := render(); err != nil && onErr != nil {
				onErr(err)
			}
		}
	}
}
