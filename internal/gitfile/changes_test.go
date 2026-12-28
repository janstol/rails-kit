package gitfile

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/testutil"
)

func TestGitChangesNested(t *testing.T) {
	repo := t.TempDir()
	testutil.InitGitRepo(t, repo)
	root := filepath.Join(repo, "my app")
	const name = "app/models/order copy.rb"
	testutil.WriteFile(t, filepath.Join(root, name), "base")
	testutil.WriteFile(t, filepath.Join(repo, "outside"), "outside")
	testutil.GitCommit(t, repo, "my app", "outside")
	testutil.Git(t, root, "mv", name, "app/models/order.rb")
	testutil.WriteFile(t, filepath.Join(repo, "outside"), "different")
	testutil.WriteFile(t, filepath.Join(root, "untracked"), "untracked")
	c, err := Compare(root, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Changes) != 1 || c.Changes[0] != (Change{"R", name, "app/models/order.rb"}) {
		t.Fatal(c.Changes)
	}
	dest := t.TempDir()
	if err := c.Before.Project(dest, []string{name}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dest, name)); err != nil || string(data) != "base" {
		t.Fatal(string(data), err)
	}
	if err := c.After.Project(dest, []string{"../outside"}); err == nil {
		t.Fatal("accepted escape")
	}
	testutil.Git(t, root, "add", "untracked")
	if err := c.Verify(); err == nil {
		t.Fatal("missed index change")
	}
}

func TestGitChangesConflict(t *testing.T) {
	repo := t.TempDir()
	testutil.InitGitRepo(t, repo)
	commit := func(value string) {
		testutil.WriteFile(t, filepath.Join(repo, "a"), value)
		testutil.GitCommit(t, repo, "a")
	}
	commit("base")
	testutil.Git(t, repo, "switch", "-c", "other")
	commit("other")
	testutil.Git(t, repo, "switch", "main")
	commit("main")
	if err := exec.Command("git", "-C", repo, "merge", "other").Run(); err == nil {
		t.Fatal("expected conflict")
	}
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join(repo, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	index, head, file := read(".git/index"), read(".git/HEAD"), read("a")
	if _, err := Compare(repo, "", true); err == nil || !strings.Contains(err.Error(), "unmerged") {
		t.Fatal(err)
	}
	if !bytes.Equal(index, read(".git/index")) || !bytes.Equal(head, read(".git/HEAD")) || !bytes.Equal(file, read("a")) {
		t.Fatal("conflict changed")
	}
}
