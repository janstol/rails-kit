package cmd

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/gem"
	"github.com/janstol/rails-kit/internal/testutil"
)

const testGemfileLock = `GIT
  remote: https://github.com/example/my_gem.git
  revision: abc123def456abc123def456abc123def456abc1
  branch: main
  specs:
    my_gem (0.1.0)
      activesupport (>= 6.0)

GEM
  remote: https://rubygems.org/
  specs:
    activesupport (7.1.3)
    rails (7.1.3)
      activesupport (= 7.1.3)

PLATFORMS
  ruby

DEPENDENCIES
  my_gem!
  rails (~> 7.1)

BUNDLED WITH
   2.5.6
`

func setupGemRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
	testutil.WriteFile(t, filepath.Join(root, "Gemfile.lock"), testGemfileLock)
	return root
}

func TestGemCommandListPlain(t *testing.T) {
	root := setupGemRoot(t)

	out, errOut, err := runCmdForTest(t, gemCmd, root, []string{})
	if err != nil {
		t.Fatalf("unexpected error: %v\nstderr: %s", err, errOut)
	}
	if !strings.Contains(out, "rails (7.1.3)") {
		t.Errorf("expected 'rails (7.1.3)' in output:\n%s", out)
	}
	if !strings.Contains(out, "my_gem (0.1.0)") {
		t.Errorf("expected 'my_gem (0.1.0)' in output:\n%s", out)
	}
}

func TestGemCommandListJSON(t *testing.T) {
	root := setupGemRoot(t)

	out, errOut, err := runCmdForTestJSON(t, gemCmd, root, []string{})
	if err != nil {
		t.Fatalf("unexpected error: %v\nstderr: %s", err, errOut)
	}
	var payload struct {
		Gems []struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"gems"`
	}
	unwrapJSONEnvelope(t, out, "gem", &payload)
	entries := payload.Gems
	if len(entries) == 0 {
		t.Fatal("expected non-empty gem list")
	}
	found := false
	for _, e := range entries {
		if e.Name == "rails" && e.Version == "7.1.3" {
			found = true
		}
	}
	if !found {
		t.Errorf("rails 7.1.3 not in JSON output: %s", out)
	}
}

func TestGemCommandDetailPlain(t *testing.T) {
	root := setupGemRoot(t)

	out, errOut, err := runCmdForTest(t, gemCmd, root, []string{"rails"})
	if err != nil {
		t.Fatalf("unexpected error: %v\nstderr: %s", err, errOut)
	}
	if !strings.Contains(out, "rails (7.1.3)") {
		t.Errorf("expected name/version in output:\n%s", out)
	}
	if !strings.Contains(out, "rubygems") {
		t.Errorf("expected source type in output:\n%s", out)
	}
	if !strings.Contains(out, "rubygems.org") {
		t.Errorf("expected source URL in output:\n%s", out)
	}
	if !strings.Contains(out, "activesupport") {
		t.Errorf("expected dependency in output:\n%s", out)
	}
}

func TestGemCommandDetailJSON(t *testing.T) {
	root := setupGemRoot(t)

	out, errOut, err := runCmdForTestJSON(t, gemCmd, root, []string{"my_gem"})
	if err != nil {
		t.Fatalf("unexpected error: %v\nstderr: %s", err, errOut)
	}
	var g struct {
		Name      string `json:"name"`
		Version   string `json:"version"`
		Source    string `json:"source"`
		SourceURL string `json:"source_url"`
		Revision  string `json:"revision"`
		Branch    string `json:"branch"`
	}
	unwrapJSONEnvelope(t, out, "gem", &g)
	if g.Name != "my_gem" {
		t.Errorf("name = %q, want my_gem", g.Name)
	}
	if g.Source != "git" {
		t.Errorf("source = %q, want git", g.Source)
	}
	if g.Branch != "main" {
		t.Errorf("branch = %q, want main", g.Branch)
	}
}

func TestGemCommandNotFound(t *testing.T) {
	root := setupGemRoot(t)

	_, _, err := runCmdForTest(t, gemCmd, root, []string{"nonexistent_xyz"})
	if err == nil {
		t.Fatal("expected error for missing gem")
	}
	if !strings.Contains(err.Error(), "nonexistent_xyz") {
		t.Errorf("error should mention gem name: %v", err)
	}
}

func TestGemCommandNotFoundSuggestsNearbyGems(t *testing.T) {
	root := setupGemRoot(t)

	_, _, err := runCmdForTest(t, gemCmd, root, []string{"rals"})
	if err == nil || !strings.HasSuffix(err.Error(), "; did you mean 'rails'?") {
		t.Errorf("got %v, want a hint for rails", err)
	}
}

func TestGemCommandCustomLockPath(t *testing.T) {
	root := t.TempDir()
	external := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
	testutil.WriteFile(t, filepath.Join(root, ".rails-kit.yml"), "gemfile_lock_path: "+filepath.Join(external, "Gemfile.lock")+"\n")
	testutil.WriteFile(t, filepath.Join(external, "Gemfile.lock"), testGemfileLock)

	out, errOut, err := runCmdForTest(t, gemCmd, root, []string{})
	if err != nil {
		t.Fatalf("unexpected error: %v\nstderr: %s", err, errOut)
	}
	if !strings.Contains(out, "rails") {
		t.Errorf("expected rails in output:\n%s", out)
	}
}

func TestGemCommandFileNotFound(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
	// No Gemfile.lock created

	_, _, err := runCmdForTest(t, gemCmd, root, []string{})
	if err == nil {
		t.Fatal("expected error when Gemfile.lock is missing")
	}
}

func TestGemCommandWhyNoPaths(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
	testutil.WriteFile(t, filepath.Join(root, "Gemfile.lock"), "GEM\n  specs:\n    orphan (1.0)\n\nDEPENDENCIES\n  rails\n")
	applyGoldenFlags(t, gemCmd, map[string]string{"why": "true"})

	out, _, err := runCmdForTest(t, gemCmd, root, []string{"orphan"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "orphan (1.0)\n  direct dependency: no\n  no direct dependency requires this gem\n"; out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}

	out, _, err = runCmdForTestJSON(t, gemCmd, root, []string{"orphan"})
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]json.RawMessage
	unwrapJSONEnvelope(t, out, "gem", &data)
	if string(data["paths"]) != "[]" || string(data["other_paths"]) != "false" || string(data["direct"]) != "false" {
		t.Errorf("unexpected data: %s", out)
	}
}

func TestGemCommandWhyWithoutLockedVersion(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
	testutil.WriteFile(t, filepath.Join(root, ".rails-kit.yml"), "gemfile_lock_path: gems.locked\n")
	testutil.WriteFile(t, filepath.Join(root, "gems.locked"), testGemfileLock+"\nDEPENDENCIES\n  bundler (>= 2)\n")
	applyGoldenFlags(t, gemCmd, map[string]string{"why": "true"})

	out, _, err := runCmdForTest(t, gemCmd, root, []string{"bundler"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "bundler (no locked version)\n  direct dependency: yes\n  paths:\n    bundler (>= 2)\n"; out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}

	out, _, err = runCmdForTestJSON(t, gemCmd, root, []string{"bundler"})
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]json.RawMessage
	unwrapJSONEnvelope(t, out, "gem", &data)
	if _, ok := data["version"]; ok {
		t.Errorf("version should be absent: %s", out)
	}
}

func TestGemCommandWhyErrors(t *testing.T) {
	cases := []struct {
		name        string
		lockfile    string
		args        []string
		wantCode    string
		wantMessage string
	}{
		{"unknown gem", testGemfileLock, []string{"rals"}, codeNotFound, `gem "rals" not found in Gemfile.lock; did you mean 'rails'?`},
		{"suggestion without a locked version", "DEPENDENCIES\n  bundler\n", []string{"bundlr"}, codeNotFound, `gem "bundlr" not found in Gemfile.lock; did you mean 'bundler'?`},
		{"no gem name", testGemfileLock, nil, codeInvalidArgument, "--why needs a gem name"},
		{"missing lockfile", "", []string{"rails"}, codeParseError, "parsing Gemfile.lock: "},
		{"conflict markers", "<<<<<<< HEAD\n" + testGemfileLock, []string{"rails"}, codeParseError, "parsing Gemfile.lock: Gemfile.lock contains merge conflict markers"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
			if tc.lockfile != "" {
				testutil.WriteFile(t, filepath.Join(root, "Gemfile.lock"), tc.lockfile)
			}
			t.Cleanup(func() { gemWhy = false })

			stdout, stderr, exitCode := runTopLevelForTest(t, append([]string{"--root", root, "--json", "gem", "--why"}, tc.args...))
			assertJSONErrorEnvelope(t, stdout, stderr, exitCode, "gem", tc.wantCode)
			var envelope jsonErrorEnvelopeForTest
			if err := json.Unmarshal([]byte(stderr), &envelope); err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(envelope.Error.Message, tc.wantMessage) {
				t.Errorf("message = %q, want %q", envelope.Error.Message, tc.wantMessage)
			}
		})
	}
}

func TestGemCommandFailsOnConflictMarkers(t *testing.T) {
	const message = "parsing Gemfile.lock: Gemfile.lock contains merge conflict markers"
	lockfiles := map[string]string{
		"in the specs":    strings.Replace(testGemfileLock, "    rails (7.1.3)\n", "<<<<<<< HEAD\n    rails (7.1.3)\n=======\n    rails (7.2.0)\n>>>>>>> topic\n", 1),
		"around sections": "<<<<<<< HEAD\n" + testGemfileLock + "=======\n" + strings.ReplaceAll(testGemfileLock, "7.1.3", "7.2.0") + ">>>>>>> topic\n",
	}
	for name, lockfile := range lockfiles {
		for _, args := range [][]string{{"gem"}, {"gem", "rails"}} {
			t.Run(name+"/"+strings.Join(args, " "), func(t *testing.T) {
				root := setupGemRoot(t)
				testutil.WriteFile(t, filepath.Join(root, "Gemfile.lock"), lockfile)

				stdout, stderr, exitCode := runTopLevelForTest(t, append([]string{"--root", root}, args...))
				if stdout != "" || stderr != "Error: "+message+"\n" || exitCode != 1 {
					t.Errorf("stdout = %q, stderr = %q, exit code = %d", stdout, stderr, exitCode)
				}

				stdout, stderr, exitCode = runTopLevelForTest(t, append([]string{"--root", root, "--json"}, args...))
				assertJSONErrorEnvelope(t, stdout, stderr, exitCode, "gem", codeParseError)
				if !strings.Contains(stderr, message) {
					t.Errorf("stderr = %q, want %q", stderr, message)
				}
			})
		}
	}
}

func TestGemVariantOutput(t *testing.T) {
	root := setupGemRoot(t)
	const summary = "nokogiri (1.18.0, 1.18.0-x86_64-linux)"
	versions := []string{"1.18.0", "1.18.0-x86_64-linux"}
	for _, tc := range []struct {
		mode, name string
		why        bool
		plain      string
	}{
		{"list", "", false, summary},
		{"detail", "nokogiri", false, "mini_portile2 (~> 2.8.2)\n    racc (~> 1.4)\nnokogiri (1.18.0-x86_64-linux)"},
		{"why", "nokogiri", true, summary},
		{"transitive", "mini_portile2", true, "nokogiri -> mini_portile2 (~> 2.8.2)"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Cleanup(func() { gemWhy = false })
			gemWhy = tc.why
			var args []string
			if tc.name != "" {
				args = []string{tc.name}
			}
			output := func(asJSON bool) string {
				t.Helper()
				run := runCmdForTest
				if asJSON {
					run = runCmdForTestJSON
				}
				var first string
				for i, lock := range testutil.VariantLockfiles() {
					testutil.WriteFile(t, filepath.Join(root, "Gemfile.lock"), lock)
					out, stderr, err := run(t, gemCmd, root, args)
					if err != nil {
						t.Fatalf("%v: %s", err, stderr)
					}
					if i == 0 {
						first = out
					} else if out != first {
						t.Fatalf("output changed with spec order:\n%s\n%s", first, out)
					}
				}
				return first
			}
			if plain := output(false); !strings.Contains(plain, tc.plain) {
				t.Fatalf("missing %s in %s", tc.plain, plain)
			}
			out := output(true)
			switch tc.mode {
			case "list":
				var list gemListJSON
				unwrapJSONEnvelope(t, out, "gem", &list)
				if len(list.Gems) != 3 || list.Gems[1].Name != "nokogiri" || !slices.Equal(list.Gems[1].Variants, versions) {
					t.Fatal(out)
				}
			case "detail":
				var g gem.Gem
				unwrapJSONEnvelope(t, out, "gem", &g)
				if !slices.Equal(g.VariantVersions(), versions) || len(g.Variants[0].Dependencies) != 2 || g.Variants[0].Dependencies[0].Name != "mini_portile2" || len(g.Variants[1].Dependencies) != 1 || g.Variants[1].Dependencies[0].Name != "racc" {
					t.Fatal(out)
				}
			case "why", "transitive":
				var why gem.Explanation
				unwrapJSONEnvelope(t, out, "gem", &why)
				if tc.mode == "why" {
					if !why.Direct || !slices.Equal(why.Variants, versions) {
						t.Fatal(out)
					}
				} else if len(why.Paths) != 1 || !slices.Equal(why.Paths[0], []gem.Dependency{{Name: "nokogiri"}, {Name: "mini_portile2", Constraint: "~> 2.8.2"}}) {
					t.Fatal(out)
				}
			}
		})
	}
}
