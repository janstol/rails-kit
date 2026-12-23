package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// InitGitRepo creates a Git repository in dir. For the rest of the test, Git uses a fixed identity and ignores the user's configuration and any repository named in the environment, such as the one whose hook runs the tests.
func InitGitRepo(t *testing.T, dir string) {
	t.Helper()
	IsolateGit(t, dir)
	Git(t, dir, "init", "--quiet", "--initial-branch=main")
}

// IsolateGit sets up the environment described for InitGitRepo. Git doesn't look for a repository above dir.
func IsolateGit(t *testing.T, dir string) {
	t.Helper()
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasPrefix(name, "GIT_") {
			t.Setenv(name, "") // restores the value after the test
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "gitconfig")
	WriteFile(t, config, "")
	for name, value := range map[string]string{
		"GIT_CEILING_DIRECTORIES": parent,
		"GIT_CONFIG_GLOBAL":       config,
		"GIT_CONFIG_NOSYSTEM":     "1",
		"GIT_AUTHOR_NAME":         "Test",
		"GIT_AUTHOR_EMAIL":        "test@example.com",
		"GIT_COMMITTER_NAME":      "Test",
		"GIT_COMMITTER_EMAIL":     "test@example.com",
	} {
		t.Setenv(name, value)
	}
}

// Git runs git in dir and returns its output without the final line break.
func Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "commit.gpgSign=false", "-c", "tag.gpgSign=false"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// GitCommit stages the files in paths and commits them.
func GitCommit(t *testing.T, dir string, paths ...string) {
	t.Helper()
	Git(t, dir, append([]string{"add", "--"}, paths...)...)
	Git(t, dir, "commit", "--quiet", "-m", "Test")
}
