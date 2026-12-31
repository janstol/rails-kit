// Package testutil provides cross-platform test helpers shared across
// rails-kit's test suites.
package testutil

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// WriteFakeBundle writes an executable stub named "bundle" (or "bundle.bat"
// on Windows, which has no shebang/executable-bit mechanism) into dir that
// prints stdout verbatim when invoked with any arguments, and returns the
// stub's full path. exec.LookPath honors PATHEXT, so callers that put dir on
// PATH can keep looking up the bare name "bundle" on every platform.
func WriteFakeBundle(t *testing.T, dir, stdout string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return writeWindowsBundle(t, dir, stdout)
	}
	return writeUnixBundle(t, dir, stdout)
}

func writeUnixBundle(t *testing.T, dir, stdout string) string {
	t.Helper()
	path := filepath.Join(dir, "bundle")
	script := "#!/bin/sh\nprintf '%s' " + shellQuote(stdout) + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// shellQuote wraps s in single quotes for verbatim inclusion in a POSIX shell
// script, escaping any embedded single quotes. Using printf '%s' with a
// quoted literal (rather than a heredoc) reproduces stdout byte-for-byte,
// including the absence of a trailing newline when stdout doesn't have one.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// writeWindowsBundle writes stdout verbatim to a sibling data file and has
// bundle.bat stream it with `type`, which copies bytes through unmodified.
// Building the output via `echo` per line was tried first, but cmd.exe's
// echo always terminates lines with CRLF regardless of the source content,
// which broke exact-equality comparisons against LF-only expected output.
func writeWindowsBundle(t *testing.T, dir, stdout string) string {
	t.Helper()
	dataPath := filepath.Join(dir, "bundle_stdout.dat")
	if err := os.WriteFile(dataPath, []byte(stdout), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "bundle.bat")
	script := "@echo off\r\ntype \"%~dp0bundle_stdout.dat\"\r\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// WriteFakeBundleEditing writes an executable stub named "bundle" (or
// "bundle.bat" on Windows) into dir that overwrites target with newContent
// and then prints stdout verbatim, for exercising the window between a
// route source edit and the end of a `rails routes` run. Returns the stub's
// full path.
func WriteFakeBundleEditing(t *testing.T, dir, target, newContent, stdout string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return writeWindowsBundleEditing(t, dir, target, newContent, stdout)
	}
	return writeUnixBundleEditing(t, dir, target, newContent, stdout)
}

func writeUnixBundleEditing(t *testing.T, dir, target, newContent, stdout string) string {
	t.Helper()
	path := filepath.Join(dir, "bundle")
	script := "#!/bin/sh\n" +
		"printf '%s' " + shellQuote(newContent) + " > " + shellQuote(target) + "\n" +
		"printf '%s' " + shellQuote(stdout) + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// WriteFakeBundleEditingInPlace is WriteFakeBundleEditing for an edit that only the content shows: the stub restores the modification time of target, and newContent must have the original length. It skips the test on Windows, because the stub needs touch.
func WriteFakeBundleEditingInPlace(t *testing.T, dir, target, newContent, stdout string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script")
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != int64(len(newContent)) {
		t.Fatalf("new content has %d bytes, want %d", len(newContent), info.Size())
	}
	path := filepath.Join(dir, "bundle")
	ref := shellQuote(filepath.Join(dir, "time"))
	script := "#!/bin/sh\nset -e\n" +
		"touch -r " + shellQuote(target) + " " + ref + "\n" +
		"printf '%s' " + shellQuote(newContent) + " > " + shellQuote(target) + "\n" +
		"touch -r " + ref + " " + shellQuote(target) + "\n" +
		"printf '%s' " + shellQuote(stdout) + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// writeWindowsBundleEditing stages the new content and the stdout in
// sibling data files and has bundle.bat copy the former over target with
// `copy /y ... >nul` (the `>nul` is what keeps copy's own "1 file(s) copied"
// message off stdout) before streaming the latter with `type`.
func writeWindowsBundleEditing(t *testing.T, dir, target, newContent, stdout string) string {
	t.Helper()
	contentPath := filepath.Join(dir, "bundle_edit_content.dat")
	if err := os.WriteFile(contentPath, []byte(newContent), 0o644); err != nil {
		t.Fatal(err)
	}
	stdoutPath := filepath.Join(dir, "bundle_edit_stdout.dat")
	if err := os.WriteFile(stdoutPath, []byte(stdout), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "bundle.bat")
	script := "@echo off\r\n" +
		"copy /y \"%~dp0bundle_edit_content.dat\" \"" + target + "\" >nul\r\n" +
		"type \"%~dp0bundle_edit_stdout.dat\"\r\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// WriteFakeBundleFailing writes an executable stub that prints stderr verbatim
// to standard error and exits with exitCode, like a Rails app that cannot
// boot. Returns the stub's full path.
func WriteFakeBundleFailing(t *testing.T, dir, stderr string, exitCode int) string {
	t.Helper()
	path := filepath.Join(dir, "bundle")
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s' %s >&2\nexit %d\n", shellQuote(stderr), exitCode)
	if runtime.GOOS == "windows" {
		if err := os.WriteFile(filepath.Join(dir, "bundle_stderr.dat"), []byte(stderr), 0o644); err != nil {
			t.Fatal(err)
		}
		path = filepath.Join(dir, "bundle.bat")
		script = fmt.Sprintf("@echo off\r\ntype \"%%~dp0bundle_stderr.dat\" 1>&2\r\nexit /b %d\r\n", exitCode)
	}
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// WriteFakeBundleSleep writes an executable stub that blocks for
// approximately d before exiting, for exercising command timeouts. Returns
// the stub's full path.
func WriteFakeBundleSleep(t *testing.T, dir string, d time.Duration) string {
	t.Helper()
	seconds := int(d.Seconds())
	if seconds < 1 {
		seconds = 1
	}
	if runtime.GOOS == "windows" {
		path := filepath.Join(dir, "bundle.bat")
		// ping's first probe fires immediately, so request one extra to
		// approximate a `seconds`-long sleep.
		script := fmt.Sprintf("@echo off\r\n@ping -n %d 127.0.0.1 >nul\r\n", seconds+1)
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	path := filepath.Join(dir, "bundle")
	script := fmt.Sprintf("#!/bin/sh\nsleep %d\n", seconds)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}
