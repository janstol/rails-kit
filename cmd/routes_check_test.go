package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/janstol/rails-kit/internal/routes"
	"github.com/janstol/rails-kit/internal/testutil"
)

const (
	checkHeader = "      Prefix Verb URI Pattern            Controller#Action\n"
	checkRoutes = "Rails.application.routes.draw do\n  resources :users, only: [:index]\n  get \"beta\", to: \"beta#show\"\nend\n"
	checkUsers  = "       users GET  /users(.:format)       users#index\n"
	checkBeta   = "        beta GET  /beta(.:format)        beta#show\n"
	checkClean  = checkHeader + checkUsers + checkBeta
)

func writeCheckRoot(t *testing.T) string {
	t.Helper()
	return writeWarningsRoot(t, map[string]string{"config/routes.rb": checkRoutes})
}

// fakeBundleDir puts a new directory first in PATH, for a fake bundle.
func fakeBundleDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

// runRoutesTopLevel runs `routes` through the top-level entry point and resets its flags, which cobra keeps between runs.
func runRoutesTopLevel(t *testing.T, root string, args ...string) (string, string, int) {
	t.Helper()
	reset := func() {
		routesStatic, routesCheck, routesWatch, routesLocations, routesRefresh, routesNoCache, routesShadowed = false, false, false, false, false, false, false
	}
	reset()
	t.Cleanup(reset)
	return runTopLevelForTest(t, append([]string{"routes", "--root", root}, args...))
}

func TestRoutesCheckGolden(t *testing.T) {
	fixtureRoot, err := filepath.Abs("../testdata")
	if err != nil {
		t.Fatal(err)
	}
	goldenDir, err := filepath.Abs("testdata/golden")
	if err != nil {
		t.Fatal(err)
	}
	// The routes of ../testdata, as printed by Rails 8.1.
	const clean = `            Prefix Verb   URI Pattern                            Controller#Action
              root GET    /                                      home#index
             users GET    /users(.:format)                       users#index
              user GET    /users/:id(.:format)                   users#show
     post_comments POST   /posts/:post_id/comments(.:format)     comments#create
      post_comment DELETE /posts/:post_id/comments/:id(.:format) comments#destroy
             posts GET    /posts(.:format)                       posts#index
                   POST   /posts(.:format)                       posts#create
          new_post GET    /posts/new(.:format)                   posts#new
         edit_post GET    /posts/:id/edit(.:format)              posts#edit
              post GET    /posts/:id(.:format)                   posts#show
                   PATCH  /posts/:id(.:format)                   posts#update
                   PUT    /posts/:id(.:format)                   posts#update
                   DELETE /posts/:id(.:format)                   posts#destroy
   admin_dashboard GET    /admin/dashboards/:id(.:format)        admin/dashboards#show
                   GET    /pages/:slug(.:format)                 pages#show
             login POST   /login(.:format)                       sessions#create
            logout DELETE /logout(.:format)                      sessions#destroy
`
	different := strings.NewReplacer(
		"             users GET    /users(.:format)                       users#index\n", "",
		"home#index", "landing#show",
		"            logout DELETE", "          sign_out DELETE",
	).Replace(clean) + `  new_user_session GET    /users/sign_in(.:format)               devise/sessions#new
      user_session POST   /users/sign_in(.:format)               devise/sessions#create
rails_direct_uploads POST /rails/active_storage/direct_uploads(.:format) active_storage/direct_uploads#create
`
	for _, tc := range []struct {
		name, output string
		args         []string
		exitCode     int
	}{
		{"routes_check_clean", clean, nil, 0},
		{"routes_check_clean_json", clean, []string{"--json"}, 0},
		{"routes_check", different, nil, 1},
		{"routes_check_json", different, []string{"--json"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.WriteFakeBundle(t, fakeBundleDir(t), tc.output)
			stdout, stderr, exitCode := runRoutesTopLevel(t, fixtureRoot, append([]string{"--static", "--check"}, tc.args...)...)
			if exitCode != tc.exitCode {
				t.Errorf("exit = %d, want %d", exitCode, tc.exitCode)
			}
			got := stdout
			if stderr != "" {
				got += "--- stderr ---\n" + stderr
			}
			compareGolden(t, filepath.Join(goldenDir, tc.name+".golden"), got)
		})
	}
}

// Each kind of difference alone fails the check.
func TestRoutesCheckDifferences(t *testing.T) {
	for _, tc := range []struct{ name, output, want string }{
		{"only in Rails", checkClean + "         new GET  /new(.:format)         new#show\n", "1 only in Rails"},
		{"only in static", checkHeader + checkUsers, "1 only in --static"},
		{"target", strings.Replace(checkClean, "beta#show", "other#show", 1), "1 different target"},
		{"helper", strings.Replace(checkClean, " beta GET", "gamma GET", 1), "1 different helper"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := writeCheckRoot(t)
			testutil.WriteFakeBundle(t, fakeBundleDir(t), tc.output)
			message := "static routes differ from Rails: " + tc.want

			stdout, stderr, exitCode := runRoutesTopLevel(t, root, "--static", "--check")
			if exitCode != 1 || stdout == "" || !strings.HasSuffix(stderr, "\nError: "+message+"\n") {
				t.Errorf("exit = %d, stdout = %q, stderr = %q", exitCode, stdout, stderr)
			}

			stdout, stderr, exitCode = runRoutesTopLevel(t, root, "--static", "--check", "--json")
			if envelope := decodeWarnings(t, stdout); exitCode != 1 || envelope.Data == nil {
				t.Errorf("exit = %d, stdout = %q", exitCode, stdout)
			}
			if e := decodeWarnings(t, stderr).Error; e == nil || e.Code != codeCheckFailed || e.Message != message {
				t.Errorf("error = %+v", e)
			}
		})
	}
}

func TestRoutesCheckPatterns(t *testing.T) {
	root := writeCheckRoot(t)
	testutil.WriteFakeBundle(t, fakeBundleDir(t), checkHeader+checkUsers)

	stdout, _, exitCode := runRoutesTopLevel(t, root, "users", "--static", "--check")
	if exitCode != 0 || stdout != "Static routes match Rails (1 route).\n" {
		t.Errorf("difference elsewhere: exit = %d, stdout = %q", exitCode, stdout)
	}
	if _, _, exitCode = runRoutesTopLevel(t, root, "beta", "--static", "--check"); exitCode != 1 {
		t.Errorf("difference in the pattern: exit = %d", exitCode)
	}
	stdout, stderr, exitCode := runRoutesTopLevel(t, root, "nope", "--static", "--check", "--json")
	assertRoutesJSONError(t, stdout, stderr, exitCode, codeNotFound, "no routes matching: nope")
}

func TestRoutesCheckWarnings(t *testing.T) {
	root := writeWarningsRoot(t, map[string]string{"config/routes.rb": strings.Replace(checkRoutes, "end\n", unsupportedMount+"end\n", 1)})
	const multiline = "         GET  /multi/:id(.:format)   multi#show {id: /\n    [0-9]+\n  /x}\n"
	const skipped = `skipped lines in the output of "rails routes" (2), starting with: [0-9]+`

	assertWarnings := func(t *testing.T, warnings []map[string]any) {
		t.Helper()
		if len(warnings) != 2 {
			t.Fatalf("warnings = %v", warnings)
		}
		assertWarningLines(t, warnings[:1], "unsupported_route config/routes.rb:4")
		if w := warnings[1]; len(w) != 2 || w["code"] != warningUnreadableOutput || w["message"] != skipped {
			t.Errorf("warning = %v", w)
		}
	}

	t.Run("failed check", func(t *testing.T) {
		testutil.WriteFakeBundle(t, fakeBundleDir(t), checkClean+multiline)
		stdout, stderr, _ := runRoutesTopLevel(t, root, "--static", "--check", "--json")
		assertWarnings(t, decodeWarnings(t, stdout).Warnings)
		if envelope := decodeWarnings(t, stderr); envelope.Error == nil || envelope.Error.Code != codeCheckFailed || envelope.Warnings != nil {
			t.Errorf("stderr = %s", stderr)
		}

		_, stderr, _ = runRoutesTopLevel(t, root, "--static", "--check")
		if strings.Count(stderr, "Warning: ") != 2 || !strings.Contains(stderr, "Warning: "+skipped+"\n") {
			t.Errorf("text stderr = %q", stderr)
		}
	})

	t.Run("passed check", func(t *testing.T) {
		testutil.WriteFakeBundle(t, fakeBundleDir(t), checkClean+"    [0-9]+\n  /x}\n")
		stdout, stderr, exitCode := runRoutesTopLevel(t, root, "--static", "--check", "--json")
		assertWarnings(t, decodeWarnings(t, stdout).Warnings)
		if exitCode != 0 || strings.Count(stderr, "Warning: ") != 2 || strings.Count(stderr, "\n") != 2 {
			t.Errorf("exit = %d, stderr = %q", exitCode, stderr)
		}
	})

	t.Run("no report", func(t *testing.T) {
		testutil.WriteFakeBundleFailing(t, fakeBundleDir(t), "boom\n", 1)
		stdout, stderr, exit := runRoutesTopLevel(t, root, "--static", "--check", "--json")
		strictOut, strictErr, strictExit := runRoutesTopLevel(t, root, "--static", "--check", "--strict", "--json")
		if exit != 1 || strictExit != exit || strictOut != stdout || strictErr != stderr {
			t.Errorf("strict changed boot failure: %d %q %q", strictExit, strictOut, strictErr)
		}
		envelope := decodeWarnings(t, stderr)
		assertWarningLines(t, envelope.Warnings, "unsupported_route config/routes.rb:4")
		if stdout != "" || envelope.Error == nil || envelope.Error.Code != codeInternal {
			t.Errorf("stdout = %q, stderr = %s", stdout, stderr)
		}
	})
}

func TestRoutesCheckFailures(t *testing.T) {
	const needsBoot = `--check needs to boot Rails and run "bundle exec rails routes": `
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, root string)
		code  string
		want  []string
	}{
		{"no bundle", func(t *testing.T, _ string) { t.Setenv("PATH", t.TempDir()) }, codeInternal, []string{needsBoot, "executable file not found"}},
		{"Rails does not boot", func(t *testing.T, _ string) {
			testutil.WriteFakeBundleFailing(t, fakeBundleDir(t), "boom: it's 100% broken\n", 3)
		}, codeInternal, []string{needsBoot, "exit status 3", "boom: it's 100% broken"}},
		{"no table", func(t *testing.T, _ string) {
			testutil.WriteFakeBundle(t, fakeBundleDir(t), "You don't have any routes defined!\n")
		}, codeParseError, []string{needsBoot, "standard tabular format"}},
		{"no rows", func(t *testing.T, _ string) { testutil.WriteFakeBundle(t, fakeBundleDir(t), checkHeader) }, codeParseError, []string{needsBoot, "no route rows"}},
		{"edited route file", func(t *testing.T, root string) {
			testutil.WriteFakeBundleEditing(t, fakeBundleDir(t), filepath.Join(root, "config", "routes.rb"), checkRoutes+"# edited\n", checkClean)
		}, codeInternal, []string{"route files changed while Rails was running"}},
		{"edited route file, same size and time", func(t *testing.T, root string) {
			testutil.WriteFakeBundleEditingInPlace(t, fakeBundleDir(t), filepath.Join(root, "config", "routes.rb"), strings.Replace(checkRoutes, "beta#show", "zeta#show", 1), checkClean)
		}, codeInternal, []string{"route files changed while Rails was running"}},
		{"edited file in a linked directory", func(t *testing.T, root string) {
			target := t.TempDir()
			file := filepath.Join(target, "api.rb")
			testutil.WriteFile(t, file, "# users")
			if err := os.Symlink(target, filepath.Join(root, "config", "routes")); err != nil {
				t.Skipf("cannot create symlinks: %v", err)
			}
			testutil.WriteFakeBundleEditing(t, fakeBundleDir(t), file, "# edited", checkClean)
		}, codeInternal, []string{"route files changed while Rails was running"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := writeCheckRoot(t)
			tc.setup(t, root)
			stdout, stderr, exitCode := runRoutesTopLevel(t, root, "--static", "--check", "--json")
			for _, want := range tc.want {
				assertRoutesJSONError(t, stdout, stderr, exitCode, tc.code, want)
			}
			if strings.Contains(stderr, "hint") {
				t.Errorf("stderr suggests --static: %s", stderr)
			}
		})
	}
}

func TestRoutesCheckTimeout(t *testing.T) {
	root := writeCheckRoot(t)
	testutil.WriteFakeBundleSleep(t, fakeBundleDir(t), 2*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	err := runRoutesCheck(ctx, routesCmd, root, nil)
	if err == nil || !strings.Contains(err.Error(), "timed out after") {
		t.Fatalf("err = %v", err)
	}
	var ce *codedError
	if errors.As(err, &ce) {
		t.Errorf("code = %q, want the internal fallback", ce.code)
	}
}

func TestRoutesCheckIgnoresCache(t *testing.T) {
	root := writeRoutesFilterRoot(t, filterTestTable)
	cachePath := routeCacheFile(t, root)
	original, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	// The cache matches the static routes, a fresh run does not.
	testutil.WriteFakeBundle(t, fakeBundleDir(t), checkHeader+checkBeta)
	if _, stderr, exitCode := runRoutesTopLevel(t, root, "--static", "--check"); exitCode != 1 || !strings.Contains(stderr, "1 only in Rails, 1 only in --static") {
		t.Errorf("exit = %d, stderr = %q", exitCode, stderr)
	}

	after, err := os.Stat(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(filepath.Dir(cachePath))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != string(original) || !after.ModTime().Equal(before.ModTime()) || len(files) != 1 {
		t.Errorf("cache changed: %q, files = %v", content, files)
	}
}

// Problems that can be found without Rails must not boot it. The fake bundle would edit the marker file.
func TestRoutesCheckFailsBeforeBoot(t *testing.T) {
	setup := func(t *testing.T) (root, marker string) {
		root = writeCheckRoot(t)
		marker = filepath.Join(t.TempDir(), "booted")
		testutil.WriteFakeBundleEditing(t, fakeBundleDir(t), marker, "yes", checkClean)
		return root, marker
	}
	assertNotBooted := func(t *testing.T, marker string) {
		t.Helper()
		if _, err := os.Stat(marker); err == nil {
			t.Error("bundle was started")
		}
	}

	for _, tc := range []struct {
		want string
		args []string
	}{
		{"--check requires --static", []string{"--check"}},
		{"--check cannot be combined with --watch", []string{"--static", "--check", "--watch"}},
		{"--check cannot be combined with --locations", []string{"--static", "--check", "--locations"}},
		{"--static cannot be combined with --refresh or --no-cache", []string{"--static", "--check", "--refresh"}},
		{"--static cannot be combined with --refresh or --no-cache", []string{"--static", "--check", "--no-cache"}},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			root, marker := setup(t)
			stdout, stderr, exitCode := runRoutesTopLevel(t, root, append(tc.args, "--json")...)
			assertRoutesJSONError(t, stdout, stderr, exitCode, codeInvalidArgument, tc.want)
			assertNotBooted(t, marker)

			// The flags are checked before the Rails root.
			stdout, stderr, exitCode = runRoutesTopLevel(t, t.TempDir(), append(tc.args, "--json")...)
			assertRoutesJSONError(t, stdout, stderr, exitCode, codeInvalidArgument, tc.want)
		})
	}

	t.Run("missing routes.rb", func(t *testing.T) {
		root, marker := setup(t)
		if err := os.Remove(filepath.Join(root, "config", "routes.rb")); err != nil {
			t.Fatal(err)
		}
		stdout, stderr, exitCode := runRoutesTopLevel(t, root, "--static", "--check", "--json")
		assertRoutesJSONError(t, stdout, stderr, exitCode, codeParseError, "routes.rb")
		assertNotBooted(t, marker)
	})

	t.Run("control", func(t *testing.T) {
		root, marker := setup(t)
		if _, stderr, exitCode := runRoutesTopLevel(t, root, "--static", "--check"); exitCode != 0 {
			t.Errorf("exit = %d, stderr = %q", exitCode, stderr)
		}
		if _, err := os.Stat(marker); err != nil {
			t.Error("the fake bundle leaves no marker")
		}
	})
}

func TestRoutesJSONIncludesRoutesWithoutVerb(t *testing.T) {
	root := writeRoutesFilterRoot(t, "Prefix  Verb  URI Pattern       Controller#Action\n"+
		"   any        /any(.:format)    any#thing\n"+
		"blorgh        /blog             Blorgh::Engine\n")
	for _, args := range [][]string{{"--json"}, {"--json", "blog", "any"}} {
		stdout, stderr, exitCode := runRoutesTopLevel(t, root, args...)
		if exitCode != 0 {
			t.Fatalf("exit = %d, stderr = %q", exitCode, stderr)
		}
		var data routesJSON
		unwrapJSONEnvelope(t, stdout, "routes", &data)
		got, err := json.Marshal(data.Routes)
		if err != nil {
			t.Fatal(err)
		}
		if want := `[{"prefix":"any","verb":"","uri_pattern":"/any(.:format)","controller_action":"any#thing"},{"prefix":"blorgh","verb":"","uri_pattern":"/blog","controller_action":"Blorgh::Engine"}]`; string(got) != want {
			t.Errorf("routes = %s", got)
		}
	}
}

func TestRoutesCheckStrict(t *testing.T) {
	const skipped = "    [0-9]+\n  /x}\n"
	const difference = "static routes differ from Rails: 1 only in --static"
	for _, tc := range []struct{ name, output, reason string }{
		{"clean", checkClean, ""},
		{"warning", checkClean + skipped, strictFailure},
		{"difference", checkHeader + checkUsers, difference},
		{"both", checkHeader + checkUsers + skipped, difference + "; " + strictFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := writeCheckRoot(t)
			testutil.WriteFakeBundle(t, fakeBundleDir(t), tc.output)
			for _, format := range []string{"text", "json"} {
				args := []string{"--static", "--check", "--strict"}
				if format == "json" {
					args = append(args, "--json")
				}
				stdout, stderr, exit := runRoutesTopLevel(t, root, args...)
				if stdout == "" {
					t.Fatalf("missing report: %s", stderr)
				}
				if tc.reason == "" {
					want := ""
					if format == "text" {
						want = "Running rails routes (this may take a moment)...\n"
					}
					if exit != 0 || stderr != want {
						t.Errorf("exit %d, stderr %q", exit, stderr)
					}
					continue
				}
				if exit != 1 {
					t.Errorf("exit %d, want 1", exit)
				}
				warned := strings.HasSuffix(tc.output, skipped)
				if format == "json" {
					assertCheckFailure(t, stderr, "routes", tc.reason)
					warnings := decodeWarnings(t, stdout).Warnings
					if warned && (len(warnings) != 1 || warnings[0]["code"] != warningUnreadableOutput) {
						t.Errorf("warnings %v", warnings)
					}
				} else if !strings.HasSuffix(stderr, "Error: "+tc.reason+"\n") || (warned && strings.Count(stderr, "Warning: ") != 1) {
					t.Errorf("stderr %q", stderr)
				}
			}
		})
	}
}

// Rails has only the routes of the branch that ran.
func TestRoutesCheckOtherBranch(t *testing.T) {
	root := writeWarningsRoot(t, map[string]string{"config/routes.rb": "Rails.application.routes.draw do\n  if ENV[\"ALPHA\"]\n    get \"alpha\", to: \"alpha#show\"\n  else\n    get \"beta\", to: \"beta#show\"\n  end\nend\n"})
	testutil.WriteFakeBundle(t, fakeBundleDir(t), checkHeader+checkBeta)
	stdout, _, exitCode := runRoutesTopLevel(t, root, "--static", "--check", "--json")
	var data routes.Comparison
	if err := json.Unmarshal(decodeWarnings(t, stdout).Data, &data); err != nil {
		t.Fatal(err)
	}
	if exitCode != 1 || data.Matching != 1 || len(data.OnlyInRails) != 0 || len(data.OnlyInStatic) != 1 || data.OnlyInStatic[0].URIPattern != "/alpha" {
		t.Errorf("exit = %d, comparison = %+v", exitCode, data)
	}
}

func TestRoutesCheckDirectConstraint(t *testing.T) {
	root := writeWarningsRoot(t, map[string]string{"config/routes.rb": "Rails.application.routes.draw do\n  get \"/a/:id\", id: /\\d+/, to: \"a#show\"\nend\n"})
	testutil.WriteFakeBundle(t, fakeBundleDir(t), checkHeader+"             GET  /a/:id(.:format)       a#show {id: /\\d+/}\n")
	stdout, stderr, exitCode := runRoutesTopLevel(t, root, "--static", "--check")
	if exitCode != 0 || !strings.Contains(stdout, "Static routes match Rails (1 route") {
		t.Errorf("exit = %d, stdout = %q, stderr = %q", exitCode, stdout, stderr)
	}
}
