package cmd

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/janstol/rails-kit/internal/routes"
	"github.com/janstol/rails-kit/internal/testutil"
)

const filterTestTable = "Prefix  Verb  URI Pattern       Controller#Action\n" +
	" users  GET   /users(.:format)  users#index\n"

// writeRoutesFilterRoot creates a Rails root with one route and, for runtime mode, a fresh routes cache holding cache, so Rails is never run.
func writeRoutesFilterRoot(t *testing.T, cache string) string {
	t.Helper()
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
	routesRb := filepath.Join(root, "config", "routes.rb")
	testutil.WriteFile(t, routesRb, "Rails.application.routes.draw do\n  resources :users, only: [:index]\nend\n")
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(routesRb, past, past); err != nil {
		t.Fatal(err)
	}
	testutil.WriteFakeBundle(t, fakeBundleDir(t), cache)
	if _, err := routes.Refresh(t.Context(), root, io.Discard); err != nil {
		t.Fatal(err)
	}
	return root
}

// runRoutesFilter runs `routes` through the top-level entry point and restores the route flags, which runTopLevelForTest does not reset.
func runRoutesFilter(t *testing.T, root string, args ...string) (string, string, int) {
	t.Helper()
	prevStatic, prevNoCache := routesStatic, routesNoCache
	t.Cleanup(func() { routesStatic, routesNoCache = prevStatic, prevNoCache })
	routesStatic, routesNoCache = false, false
	return runTopLevelForTest(t, append([]string{"routes", "--root", root}, args...))
}

func assertRoutesJSONError(t *testing.T, stdout, stderr string, exitCode int, wantCode, wantMessage string) {
	t.Helper()
	if exitCode != 1 {
		t.Errorf("exit code = %d, want 1", exitCode)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want empty", stdout)
	}
	// json.Unmarshal rejects anything before or after a single envelope.
	var envelope struct {
		SchemaVersion int    `json:"schema_version"`
		Command       string `json:"command"`
		Error         struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(stderr), &envelope); err != nil {
		t.Fatalf("stderr is not one JSON envelope: %v\nstderr: %s", err, stderr)
	}
	if envelope.SchemaVersion != jsonSchemaVersion || envelope.Command != "routes" {
		t.Errorf("unexpected envelope: %+v", envelope)
	}
	if envelope.Error.Code != wantCode {
		t.Errorf("code = %q, want %q", envelope.Error.Code, wantCode)
	}
	if !strings.Contains(envelope.Error.Message, wantMessage) {
		t.Errorf("message = %q, want it to contain %q", envelope.Error.Message, wantMessage)
	}
}

func TestRoutesFilter(t *testing.T) {
	const noMatch = "filtering routes: no routes matching: nonexistent"

	for name, modeArgs := range map[string][]string{"static": {"--static"}, "runtime": nil} {
		t.Run(name, func(t *testing.T) {
			root := writeRoutesFilterRoot(t, filterTestTable)

			t.Run("no match json", func(t *testing.T) {
				stdout, stderr, exitCode := runRoutesFilter(t, root, append([]string{"nonexistent", "--json"}, modeArgs...)...)
				assertRoutesJSONError(t, stdout, stderr, exitCode, codeNotFound, noMatch)
			})

			t.Run("no match text", func(t *testing.T) {
				stdout, stderr, exitCode := runRoutesFilter(t, root, append([]string{"nonexistent"}, modeArgs...)...)
				if exitCode != 1 || stdout != "" || stderr != "Error: "+noMatch+"\n" {
					t.Errorf("exit = %d, stdout = %q, stderr = %q", exitCode, stdout, stderr)
				}
			})

			t.Run("match", func(t *testing.T) {
				stdout, stderr, exitCode := runRoutesFilter(t, root, append([]string{"users", "--json"}, modeArgs...)...)
				if exitCode != 0 || stderr != "" {
					t.Fatalf("exit = %d, stderr = %q", exitCode, stderr)
				}
				var data routesJSON
				unwrapJSONEnvelope(t, stdout, "routes", &data)
				if len(data.Routes) != 1 || data.Routes[0].ControllerAction != "users#index" {
					t.Errorf("unexpected routes: %+v", data.Routes)
				}
			})
		})
	}
}

func TestRoutesFilterKeepsParseErrors(t *testing.T) {
	t.Run("runtime output is not a table", func(t *testing.T) {
		root := writeRoutesFilterRoot(t, "Loading app...\nno table here\n")
		stdout, stderr, exitCode := runRoutesFilter(t, root, "nonexistent", "--json")
		assertRoutesJSONError(t, stdout, stderr, exitCode, codeParseError, "not in the standard tabular format")
	})

	t.Run("empty runtime output", func(t *testing.T) {
		root := writeRoutesFilterRoot(t, "")
		stdout, stderr, exitCode := runRoutesFilter(t, root, "nonexistent", "--json")
		assertRoutesJSONError(t, stdout, stderr, exitCode, codeParseError, "empty routes output")
	})

	t.Run("static routes file is missing", func(t *testing.T) {
		root := writeRoutesFilterRoot(t, filterTestTable)
		if err := os.Remove(filepath.Join(root, "config", "routes.rb")); err != nil {
			t.Fatal(err)
		}
		stdout, stderr, exitCode := runRoutesFilter(t, root, "nonexistent", "--static", "--json")
		assertRoutesJSONError(t, stdout, stderr, exitCode, codeParseError, "routes.rb")
	})
}

func TestRoutesStaticUsesConfiguredPlurals(t *testing.T) {
	root := writeRoutesFilterRoot(t, filterTestTable)
	testutil.WriteFile(t, filepath.Join(root, "config", "routes.rb"), "Rails.application.routes.draw do\n  resource :cactus, only: :show\nend\n")
	testutil.WriteFile(t, filepath.Join(root, ".rails-kit.yml"), "plurals:\n  cactus: cacti\n")

	stdout, stderr, exitCode := runRoutesFilter(t, root, "--static", "--json")
	if exitCode != 0 {
		t.Fatalf("exit = %d, stderr = %q", exitCode, stderr)
	}
	var data routesJSON
	unwrapJSONEnvelope(t, stdout, "routes", &data)
	if len(data.Routes) != 1 || data.Routes[0].ControllerAction != "cacti#show" {
		t.Errorf("routes = %+v, want cacti#show", data.Routes)
	}
}

func TestRoutesInvalidConfigOnlyAffectsStaticMode(t *testing.T) {
	root := writeRoutesFilterRoot(t, filterTestTable)
	testutil.WriteFile(t, filepath.Join(root, ".rails-kit.yml"), "unknown_key: 1\n")

	if stdout, stderr, exitCode := runRoutesFilter(t, root, "--static"); exitCode != 1 || stdout != "" || !strings.Contains(stderr, "loading config") {
		t.Errorf("static: exit = %d, stdout = %q, stderr = %q", exitCode, stdout, stderr)
	}
	if stdout, stderr, exitCode := runRoutesFilter(t, root); exitCode != 0 || stdout != filterTestTable || stderr != "" {
		t.Errorf("runtime: exit = %d, stdout = %q, stderr = %q", exitCode, stdout, stderr)
	}
}
