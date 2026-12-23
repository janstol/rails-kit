package cmd

import (
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"

	"github.com/janstol/rails-kit/internal/testutil"
)

func TestLocalesUnknownLocaleWithDottedLocaleName(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
	testutil.WriteFile(t, filepath.Join(root, "config", "locales", "en.us.yml"), "en.us:\n  title: Hello\n")

	stdout, stderr, exitCode := runTopLevelForTest(t, []string{"--root", root, "--json", "locales", "xx.foo"})
	assertJSONErrorEnvelope(t, stdout, stderr, exitCode, "locales", codeNotFound)

	candidates, directive, _, _ := runCompletionForTest(t, localesCmd, root, nil, "xx.")
	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Errorf("directive = %v, want NoFileComp", directive)
	}
	mustEqualStrings(t, candidates, nil)
}
