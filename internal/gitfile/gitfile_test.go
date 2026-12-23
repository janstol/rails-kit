package gitfile

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/testutil"
)

func TestReadAtRevision(t *testing.T) {
	repo := t.TempDir()
	dir := filepath.Join(repo, "apps", "shop", "db")
	file := filepath.Join(dir, "schema.rb")
	testutil.InitGitRepo(t, repo)

	testutil.WriteFile(t, file, "first\n")
	testutil.GitCommit(t, repo, "apps")
	testutil.Git(t, repo, "tag", "-a", "v1", "-m", "v1")
	testutil.WriteFile(t, file, "second\n")
	testutil.GitCommit(t, repo, "apps")
	testutil.WriteFile(t, file, "uncommitted\n")

	for revision, want := range map[string]string{"main": "second\n", "HEAD": "second\n", "HEAD~1": "first\n", "v1": "first\n"} {
		commit, err := ResolveCommit(dir, revision)
		if err != nil {
			t.Fatalf("ResolveCommit(%q): %v", revision, err)
		}
		if commit != testutil.Git(t, repo, "rev-parse", revision+"^{commit}") {
			t.Errorf("ResolveCommit(%q) = %q", revision, commit)
		}
		got, err := Read(dir, commit, "schema.rb")
		if err != nil || string(got) != want {
			t.Errorf("Read at %q = %q, %v, want %q", revision, got, err, want)
		}
		if _, err := Read(dir, commit, "structure.sql"); !errors.Is(err, ErrNotExist) {
			t.Errorf("Read of a missing file = %v, want ErrNotExist", err)
		}
	}
}

func TestResolveCommitRejectsOtherNames(t *testing.T) {
	repo := t.TempDir()
	testutil.InitGitRepo(t, repo)
	testutil.WriteFile(t, filepath.Join(repo, "a"), "a")
	testutil.GitCommit(t, repo, "a")

	for _, revision := range []string{"nope", "HEAD~9", "--all", "-h", "^HEAD", "HEAD..HEAD", "HEAD:a", "HEAD^{tree}", " "} {
		if commit, err := ResolveCommit(repo, revision); !errors.Is(err, ErrRevision) {
			t.Errorf("ResolveCommit(%q) = %q, %v, want ErrRevision", revision, commit, err)
		}
	}
}

func TestResolveCommitOutsideRepository(t *testing.T) {
	dir := t.TempDir()
	testutil.IsolateGit(t, dir)
	_, err := ResolveCommit(dir, "HEAD")
	if err == nil || errors.Is(err, ErrRevision) || !strings.Contains(err.Error(), "not a git repository") {
		t.Errorf("error = %v, want Git's message", err)
	}
}

func TestResolveCommitWithoutGit(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := ResolveCommit(t.TempDir(), "HEAD"); err == nil || !strings.Contains(err.Error(), "running git") {
		t.Errorf("error = %v", err)
	}
}
