package cmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/janstol/rails-kit/internal/testutil"
)

// assertCompactOf checks that compact is pretty without its whitespace, on a single line.
func assertCompactOf(t *testing.T, pretty, compact string) {
	t.Helper()
	var want bytes.Buffer
	if err := json.Compact(&want, []byte(pretty)); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, pretty)
	}
	if strings.Count(pretty, "\n") < 2 {
		t.Errorf("default output is not indented: %s", pretty)
	}
	if compact != strings.TrimSuffix(want.String(), "\n")+"\n" {
		t.Errorf("compact = %q, want %q", compact, want.String())
	}
	if strings.Count(compact, "\n") != 1 {
		t.Errorf("compact output is not one line: %q", compact)
	}
}

func TestCompactJSONMatchesPretty(t *testing.T) {
	fixtureRoot, err := filepath.Abs("../testdata")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range jsonContractCases {
		t.Run(tc.name, func(t *testing.T) {
			applyGoldenFlags(t, tc.cmd, tc.flags)
			t.Cleanup(func() { compactFlag = false })
			outputs := map[bool]string{}
			for _, compact := range []bool{false, true} {
				compactFlag = compact
				out, stderr, err := runCmdForTestJSON(t, tc.cmd, fixtureRoot, tc.args)
				if err != nil {
					t.Fatalf("unexpected error: %v\nstderr: %s", err, stderr)
				}
				outputs[compact] = out
			}
			assertCompactOf(t, outputs[false], outputs[true])
		})
	}
}

func writeBrokenModelRoot(t *testing.T) string {
	t.Helper()
	return writeWarningsRoot(t, map[string]string{"app/models/broken.rb": "class Broken\n  X = [1\nend\n"})
}

func TestCompactKeepsWarnings(t *testing.T) {
	root := writeBrokenModelRoot(t)
	pretty, prettyErr, code := runTopLevelForTest(t, []string{"model", "broken", "--root", root, "--json"})
	if code != 0 {
		t.Fatal(prettyErr)
	}
	compact, compactErr, code := runTopLevelForTest(t, []string{"model", "broken", "--root", root, "--json", "--compact"})
	if code != 0 || compactErr != prettyErr {
		t.Fatalf("exit %d, stderr %q, want %q", code, compactErr, prettyErr)
	}
	assertCompactOf(t, pretty, compact)
	want, got := decodeWarnings(t, pretty).Warnings, decodeWarnings(t, compact).Warnings
	if len(got) == 0 || !reflect.DeepEqual(got, want) {
		t.Errorf("warnings = %v, want %v", got, want)
	}
}

func TestCompactErrorEnvelope(t *testing.T) {
	root := writeBrokenModelRoot(t)
	run := func(args ...string) (string, string, int) {
		t.Helper()
		return runTopLevelForTest(t, append([]string{"--root", root, "--json"}, args...))
	}

	t.Run("not_found", func(t *testing.T) {
		_, pretty, _ := run("model", "nope")
		stdout, compact, code := run("--compact", "model", "nope")
		assertJSONErrorEnvelope(t, stdout, compact, code, "model", codeNotFound)
		assertCompactOf(t, pretty, compact)
	})

	t.Run("check_failed", func(t *testing.T) {
		prettyOut, prettyErr, _ := run("model", "broken", "--strict")
		stdout, stderr, code := run("--compact", "model", "broken", "--strict")
		if code != 1 || jsonErrorOf(t, stderr).Code != codeCheckFailed {
			t.Fatalf("exit %d, stderr %q", code, stderr)
		}
		assertCompactOf(t, prettyOut, stdout)
		assertCompactOf(t, prettyErr, stderr)
	})
}

func TestCompactRequiresJSON(t *testing.T) {
	const want = "Error: --compact requires --json\n"
	for _, args := range [][]string{
		{"version", "--compact"},
		{"version", "--compact", "--json=false"},
	} {
		stdout, stderr, code := runTopLevelForTest(t, args)
		if code != 1 || stdout != "" || stderr != want {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
	}
}

func TestCompactFlagParseErrorOrder(t *testing.T) {
	_, pretty, code := runTopLevelForTest(t, []string{"--json", "model", "user", "--bogus", "--compact"})
	assertJSONErrorEnvelope(t, "", pretty, code, "model", codeInternal)
	_, compact, code := runTopLevelForTest(t, []string{"--json", "--compact", "model", "user", "--bogus"})
	assertJSONErrorEnvelope(t, "", compact, code, "model", codeInternal)
	assertCompactOf(t, pretty, compact)

	_, plain, code := runTopLevelForTest(t, []string{"model", "user", "--bogus", "--json", "--compact"})
	if code != 1 || plain != "Error: unknown flag: --bogus\n" {
		t.Errorf("exit %d, stderr %q", code, plain)
	}
}

// Run the watch in a child process, so that each edit can wait for the render before it.
func TestRoutesWatchCompact(t *testing.T) {
	root := writeWarningsRoot(t, nil)
	writeRoutes := func(body string) {
		t.Helper()
		testutil.WriteFile(t, filepath.Join(root, "config", "routes.rb"), "Rails.application.routes.draw do\n"+body+"end\n")
	}
	writeRoutes("  get \"users\", to: \"users#index\"\n")

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRoutesCLIHelper$", "--",
		"routes", "users", "--root", root, "--static", "--watch", "--watch-interval=100ms", "--json", "--compact")
	cmd.Env = append(os.Environ(), "RAILS_KIT_TEST_ROUTES_HELPER=1")
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = cmd.Wait()
	})
	stdout, stderr := bufio.NewScanner(stdoutPipe), bufio.NewScanner(stderrPipe)

	nextRoutes := func() []string {
		t.Helper()
		if !stdout.Scan() {
			t.Fatalf("no output line: %v", stdout.Err())
		}
		var data routesJSON
		unwrapJSONEnvelope(t, stdout.Text(), "routes", &data)
		var actions []string
		for _, r := range data.Routes {
			actions = append(actions, r.ControllerAction)
		}
		return actions
	}

	if got := nextRoutes(); !slices.Equal(got, []string{"users#index"}) {
		t.Fatalf("first render = %v", got)
	}

	// No route matches the pattern now, so this render fails.
	writeRoutes("  get \"posts\", to: \"posts#index\"\n")
	failed := false
	for !failed && stderr.Scan() {
		failed = strings.Contains(stderr.Text(), "users")
	}
	if !failed {
		t.Fatal("the failing render was not reported on stderr")
	}

	// The next line on stdout has to come from this render, not from the failed one.
	writeRoutes("  get \"users\", to: \"users#list\"\n")
	if got := nextRoutes(); !slices.Equal(got, []string{"users#list"}) {
		t.Fatalf("render after the failure = %v", got)
	}
}

func TestCapabilitiesCompact(t *testing.T) {
	inventory := capabilityInventory(t)
	for path, c := range inventory {
		i := slices.IndexFunc(c.Flags, func(f flagCapability) bool { return f.Name == "compact" })
		if i < 0 {
			t.Errorf("%s does not list --compact", path)
			continue
		}
		if f := c.Flags[i]; !f.Inherited || f.Type != "bool" || !slices.Equal(f.Requires, []string{"json"}) {
			t.Errorf("%s: unexpected flag %+v", path, f)
		}
	}
	for _, args := range [][]string{{"--compact"}, {"--compact", "--json=false"}, {"--compact=false"}, {"--compact", "--json"}} {
		accepted := acceptsInvocation(t, inventory["version"], args)
		_, stderr, code := runTopLevelForTest(t, append([]string{"version"}, args...))
		if accepted != (code == 0) {
			t.Errorf("version %v: metadata accepts it: %t, exit %d, stderr %q", args, accepted, code, stderr)
		}
	}
}
