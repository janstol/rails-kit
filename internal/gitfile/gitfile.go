// Package gitfile reads files as they were at a Git revision. It disables optional writes so the checkout and the index stay as they are.
package gitfile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// A partial clone can fetch missing objects over the network, so this is generous.
const timeout = 30 * time.Second

var (
	// ErrRevision means that the revision does not name a commit.
	ErrRevision = errors.New("not a commit")
	// ErrNotExist means that the file does not exist at the commit.
	ErrNotExist = errors.New("file does not exist")

	errSilentExit = errors.New("git exited with status 1")
	reObjectID    = regexp.MustCompile(`^[0-9a-f]{40,64}$`)
)

// ResolveCommit returns the full commit ID of revision in the repository that contains dir.
func ResolveCommit(dir, revision string) (string, error) {
	if strings.HasPrefix(revision, "-") {
		return "", fmt.Errorf("%q: %w", revision, ErrRevision)
	}
	out, err := run(dir, "rev-parse", "--verify", "--quiet", revision+"^{commit}")
	commit := strings.TrimSpace(string(out))
	if errors.Is(err, errSilentExit) || (err == nil && !reObjectID.MatchString(commit)) {
		return "", fmt.Errorf("%q: %w", revision, ErrRevision)
	}
	return commit, err
}

// Read returns the content of the file name in dir at commit.
func Read(dir, commit, name string) ([]byte, error) {
	blob, err := run(dir, "rev-parse", "--verify", "--quiet", commit+":./"+name)
	if errors.Is(err, errSilentExit) {
		return nil, ErrNotExist
	}
	if err != nil {
		return nil, err
	}
	return run(dir, "cat-file", "blob", strings.TrimSpace(string(blob)))
}

func run(dir string, args ...string) ([]byte, error) {
	return runInput(dir, "", args...)
}

func runInput(dir, input string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	cmd.Stdin = strings.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err == nil {
		return out, nil
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("git %s timed out after %s", args[0], timeout)
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return nil, fmt.Errorf("running git: %w", err)
	}
	// With --verify --quiet, status 1 means that the name was not found. Real failures exit with 128.
	if exitErr.ExitCode() == 1 {
		return nil, errSilentExit
	}
	return nil, fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(stderr.String()))
}
