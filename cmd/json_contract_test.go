package cmd

import (
	"bytes"
	"encoding/json"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/testutil"
	"github.com/spf13/cobra"
)

// jsonContractCases covers list and detail modes of every JSON-emitting command against the fixture Rails root.
var jsonContractCases = []struct {
	name  string
	cmd   *cobra.Command
	args  []string
	flags map[string]string
}{
	{name: "about", cmd: aboutCmd},
	{name: "doctor", cmd: doctorCmd},
	{name: "version", cmd: versionCmd},
	{name: "schema_list", cmd: schemaCmd},
	{name: "schema_extract", cmd: schemaCmd, args: []string{"users"}},
	{name: "schema_references", cmd: schemaCmd, args: []string{"users"}, flags: map[string]string{"references": "true"}},
	{name: "routes_static", cmd: routesCmd, flags: map[string]string{"static": "true"}},
	{name: "routes_static_locations", cmd: routesCmd, flags: map[string]string{"static": "true", "locations": "true"}},
	{name: "model", cmd: modelCmd, args: []string{"user"}},
	{name: "model_locations", cmd: modelCmd, args: []string{"user"}, flags: map[string]string{"locations": "true"}},
	{name: "model_inherited", cmd: modelCmd, args: []string{"user"}, flags: map[string]string{"inherited": "true"}},
	{name: "model_referenced_by", cmd: modelCmd, args: []string{"user"}, flags: map[string]string{"referenced-by": "true"}},
	{name: "related", cmd: relatedCmd, args: []string{"user"}},
	{name: "context", cmd: contextCmd, args: []string{"user"}},
	{name: "locales_list", cmd: localesCmd},
	{name: "locales_scope", cmd: localesCmd, args: []string{"en.views.users"}},
	{name: "gem_list", cmd: gemCmd},
	{name: "gem_detail", cmd: gemCmd, args: []string{"rails"}},
	{name: "gem_why", cmd: gemCmd, args: []string{"rack"}, flags: map[string]string{"why": "true"}},
	{name: "concerns_list", cmd: concernsCmd},
	{name: "concerns_detail", cmd: concernsCmd, args: []string{"model/searchable"}},
	{name: "fixtures_list", cmd: fixturesCmd},
	{name: "fixtures_detail", cmd: fixturesCmd, args: []string{"users"}},
	{name: "skeleton", cmd: skeletonCmd, args: []string{"app/models/user.rb"}},
	{name: "controllers_list", cmd: controllersCmd},
	{name: "controllers_detail", cmd: controllersCmd, args: []string{"users"}},
	{name: "mailers_list", cmd: mailersCmd},
	{name: "mailers_detail", cmd: mailersCmd, args: []string{"user"}},
	{name: "services_list", cmd: servicesCmd},
	{name: "services_detail", cmd: servicesCmd, args: []string{"user_export_service"}},
	{name: "jobs_list", cmd: jobsCmd},
	{name: "datagrids_list", cmd: datagridsCmd},
	{name: "helpers_list", cmd: helpersCmd},
	{name: "decorators_list", cmd: decoratorsCmd},
	{name: "formers_list", cmd: formersCmd},
	{name: "presenters_list", cmd: presentersCmd},
	{name: "validators_list", cmd: validatorsCmd},
	{name: "concerns_locations", cmd: concernsCmd, args: []string{"model/searchable"}, flags: map[string]string{"locations": "true"}},
	{name: "controllers_locations", cmd: controllersCmd, args: []string{"users"}, flags: map[string]string{"locations": "true"}},
	{name: "mailers_locations", cmd: mailersCmd, args: []string{"user"}, flags: map[string]string{"locations": "true"}},
	{name: "jobs_locations", cmd: jobsCmd, args: []string{"sync_user"}, flags: map[string]string{"locations": "true"}},
	{name: "services_locations", cmd: servicesCmd, args: []string{"user_export_service"}, flags: map[string]string{"locations": "true"}},
	{name: "datagrids_locations", cmd: datagridsCmd, args: []string{"example"}, flags: map[string]string{"locations": "true"}},
	{name: "helpers_locations", cmd: helpersCmd, args: []string{"users"}, flags: map[string]string{"locations": "true"}},
	{name: "decorators_locations", cmd: decoratorsCmd, args: []string{"user"}, flags: map[string]string{"locations": "true"}},
	{name: "formers_locations", cmd: formersCmd, args: []string{"user"}, flags: map[string]string{"locations": "true"}},
	{name: "presenters_locations", cmd: presentersCmd, args: []string{"user"}, flags: map[string]string{"locations": "true"}},
	{name: "validators_locations", cmd: validatorsCmd, args: []string{"email_format"}, flags: map[string]string{"locations": "true"}},
}

// TestJSONContractInvariants guards the invariants that make the --json
// contract simple for consumers: data always decodes as a JSON object, and
// the envelope's schema_version/command fields are always present and
// correct. A clean result has no warnings field and an empty stderr. It exercises both list and detail modes for every JSON-emitting
// command against the shared fixture Rails root under ../testdata.
func TestJSONContractInvariants(t *testing.T) {
	fixtureRoot, err := filepath.Abs("../testdata")
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range jsonContractCases {
		t.Run(tc.name, func(t *testing.T) {
			applyGoldenFlags(t, tc.cmd, tc.flags)

			out, errOut, err := runCmdForTestJSON(t, tc.cmd, fixtureRoot, tc.args)
			if err != nil {
				t.Fatalf("unexpected error: %v\nstderr:%s", err, errOut)
			}

			var data map[string]any
			unwrapJSONEnvelope(t, out, tc.cmd.Name(), &data)

			var envelope map[string]json.RawMessage
			if err := json.Unmarshal([]byte(out), &envelope); err != nil {
				t.Fatal(err)
			}
			if _, ok := envelope["warnings"]; ok || errOut != "" {
				t.Errorf("clean result has warnings: %s\nstderr: %s", envelope["warnings"], errOut)
			}
		})
	}
}

// TestJSONEmptyListsAreArrays compares raw JSON because null and [] both decode to an empty Go slice.
func TestJSONEmptyListsAreArrays(t *testing.T) {
	writeRoot := func(t *testing.T, schemaFile string) string {
		t.Helper()
		root := t.TempDir()
		testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
		testutil.WriteFile(t, filepath.Join(root, "config", "routes.rb"), "Rails.application.routes.draw do\nend\n")
		testutil.WriteFile(t, filepath.Join(root, "Gemfile.lock"), "")
		testutil.WriteFile(t, filepath.Join(root, "db", schemaFile), "")
		for _, dir := range []string{"config/locales", "test/fixtures"} {
			if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		return root
	}

	cases := []struct {
		name       string
		cmd        *cobra.Command
		flags      map[string]string
		schemaFile string
		fields     []string
	}{
		{name: "schema_rb", cmd: schemaCmd, fields: []string{"tables"}},
		{name: "structure_sql", cmd: schemaCmd, schemaFile: "structure.sql", fields: []string{"tables"}},
		{name: "routes_static", cmd: routesCmd, flags: map[string]string{"static": "true"}, fields: []string{"routes"}},
		{name: "routes_static_locations", cmd: routesCmd, flags: map[string]string{"static": "true", "locations": "true"}, fields: []string{"routes"}},
		{name: "fixtures", cmd: fixturesCmd, fields: []string{"files"}},
		{name: "locales", cmd: localesCmd, fields: []string{"scopes"}},
		{name: "gem", cmd: gemCmd, fields: []string{"gems"}},
		{name: "concerns", cmd: concernsCmd, fields: []string{"model_concerns", "controller_concerns"}},
		{name: "controllers", cmd: controllersCmd, fields: []string{"controllers"}},
		{name: "mailers", cmd: mailersCmd, fields: []string{"mailers"}},
		{name: "jobs", cmd: jobsCmd, fields: []string{"jobs"}},
		{name: "services", cmd: servicesCmd, fields: []string{"services"}},
		{name: "datagrids", cmd: datagridsCmd, fields: []string{"datagrids"}},
		{name: "helpers", cmd: helpersCmd, fields: []string{"helpers"}},
		{name: "decorators", cmd: decoratorsCmd, fields: []string{"decorators"}},
		{name: "formers", cmd: formersCmd, fields: []string{"formers"}},
		{name: "presenters", cmd: presentersCmd, fields: []string{"presenters"}},
		{name: "validators", cmd: validatorsCmd, fields: []string{"validators"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			applyGoldenFlags(t, tc.cmd, tc.flags)
			schemaFile := tc.schemaFile
			if schemaFile == "" {
				schemaFile = "schema.rb"
			}
			out, errOut, err := runCmdForTestJSON(t, tc.cmd, writeRoot(t, schemaFile), nil)
			if err != nil {
				t.Fatalf("unexpected error: %v\nstderr:%s", err, errOut)
			}
			var data map[string]json.RawMessage
			unwrapJSONEnvelope(t, out, tc.cmd.Name(), &data)
			if len(data) != len(tc.fields) {
				t.Errorf("data = %s, want only %v", out, tc.fields)
			}
			for _, field := range tc.fields {
				if got := string(data[field]); got != "[]" {
					t.Errorf("%s = %q, want []", field, got)
				}
			}
		})
	}
}

func TestJSONDetailKeepsNullValues(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
	testutil.WriteFile(t, filepath.Join(root, "config", "locales", "en.yml"), "en:\n  foo: ~\n")
	testutil.WriteFile(t, filepath.Join(root, "test", "fixtures", "users.yml"), "alice:\n")

	out, _, err := runCmdForTestJSON(t, localesCmd, root, []string{"en.foo"})
	if err != nil {
		t.Fatal(err)
	}
	var locale map[string]json.RawMessage
	unwrapJSONEnvelope(t, out, "locales", &locale)
	if got := string(locale["value"]); got != "null" {
		t.Errorf("value = %q, want null", got)
	}

	out, _, err = runCmdForTestJSON(t, fixturesCmd, root, []string{"users"})
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Entries map[string]json.RawMessage `json:"entries"`
	}
	unwrapJSONEnvelope(t, out, "fixtures", &fixture)
	if got := string(fixture.Entries["alice"]); got != "null" {
		t.Errorf("alice = %q, want null", got)
	}
}

// runTopLevelForTest drives the real Execute() path (via run()) rather than
// calling a command's RunE directly, so the top-level error-envelope
// formatting in formatExecuteError is under test. cobra's persistent flags
// (rootFlag, jsonFlag, compactFlag, colorFlag) don't reset to default between Parse
// calls, so they're saved and reset here rather than relying on args alone.
func runTopLevelForTest(t *testing.T, args []string) (stdout, stderr string, exitCode int) {
	t.Helper()

	for _, command := range []*cobra.Command{modelCmd, contextCmd, routesCmd} {
		f := command.Flags().Lookup("strict")
		reset := func() {
			if err := f.Value.Set("false"); err != nil {
				t.Fatal(err)
			}
			f.Changed = false
		}
		reset()
		t.Cleanup(reset)
	}

	doctorModels = false
	t.Cleanup(func() { doctorModels = false })

	prevRootFlag, prevJSONFlag, prevCompactFlag, prevColorFlag := rootFlag, jsonFlag, compactFlag, colorFlag
	rootFlag, jsonFlag, compactFlag, colorFlag = "", false, false, "auto"
	t.Cleanup(func() {
		rootFlag, jsonFlag, compactFlag, colorFlag = prevRootFlag, prevJSONFlag, prevCompactFlag, prevColorFlag
	})

	oldStdout, oldStderr := os.Stdout, os.Stderr
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = stdoutW
	os.Stderr = stderrW
	t.Cleanup(func() {
		os.Stdout = oldStdout
		os.Stderr = oldStderr
	})

	var stdoutBytes, stderrBytes []byte
	done := make(chan struct{})
	go func() {
		defer close(done)
		stdoutBytes, _ = io.ReadAll(stdoutR)
	}()
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		stderrBytes, _ = io.ReadAll(stderrR)
	}()

	exitCode = run(args)

	_ = stdoutW.Close()
	_ = stderrW.Close()
	<-done
	<-stderrDone

	return string(stdoutBytes), string(stderrBytes), exitCode
}

type jsonErrorEnvelopeForTest struct {
	SchemaVersion int    `json:"schema_version"`
	Command       string `json:"command"`
	Error         struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func assertJSONErrorEnvelope(t *testing.T, stdout, stderr string, exitCode int, wantCommand, wantCode string) jsonErrorEnvelopeForTest {
	t.Helper()
	if exitCode != 1 {
		t.Fatalf("exit code = %d, want 1", exitCode)
	}
	if stdout != "" {
		t.Fatalf("expected empty stdout, got: %q", stdout)
	}
	var envelope jsonErrorEnvelopeForTest
	if err := json.Unmarshal([]byte(stderr), &envelope); err != nil {
		t.Fatalf("unmarshal error envelope: %v\nstderr:%s", err, stderr)
	}
	if envelope.SchemaVersion != jsonSchemaVersion {
		t.Fatalf("schema_version = %d, want %d", envelope.SchemaVersion, jsonSchemaVersion)
	}
	if envelope.Command != wantCommand {
		t.Fatalf("command = %q, want %q", envelope.Command, wantCommand)
	}
	if envelope.Error.Code != wantCode {
		t.Fatalf("error.code = %q, want %q", envelope.Error.Code, wantCode)
	}
	return envelope
}

func TestJSONErrorEnvelopeMissingModel(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")

	stdout, stderr, exitCode := runTopLevelForTest(t, []string{"--root", root, "--json", "model", "nope"})
	assertJSONErrorEnvelope(t, stdout, stderr, exitCode, "model", codeNotFound)
}

func TestJSONErrorEnvelopeMissingGem(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
	testutil.WriteFile(t, filepath.Join(root, "Gemfile.lock"), testGemfileLock)

	stdout, stderr, exitCode := runTopLevelForTest(t, []string{"--root", root, "--json", "gem", "nonexistent_xyz"})
	assertJSONErrorEnvelope(t, stdout, stderr, exitCode, "gem", codeNotFound)
}

func TestJSONErrorEnvelopeNonRailsRoot(t *testing.T) {
	root := t.TempDir() // no config/application.rb

	stdout, stderr, exitCode := runTopLevelForTest(t, []string{"--root", root, "--json", "about"})
	assertJSONErrorEnvelope(t, stdout, stderr, exitCode, "about", codeNotARailsRoot)
}

func TestJSONErrorEnvelopeArgumentCount(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		command string
		message string
	}{
		{"gem extra", []string{"gem", "a", "b"}, "gem", "accepts at most 1 arg(s), received 2"},
		{"model missing", []string{"model"}, "model", "accepts 1 arg(s), received 0"},
		{"model extra", []string{"model", "a", "b"}, "model", "accepts 1 arg(s), received 2"},
		{"skeleton missing", []string{"skeleton"}, "skeleton", "requires at least 1 arg(s), only received 0"},
		{"about extra", []string{"about", "extra"}, "about", `unknown command "extra" for "rails-kit about"`},
		{"completion bash extra", []string{"completion", "bash", "extra"}, "bash", `unknown command "extra" for "rails-kit completion bash"`},
		{"skill install extra", []string{"skill", "install", "extra"}, "install", `unknown command "extra" for "rails-kit skill install"`},
	}
	for _, tc := range cases {
		for position, args := range map[string][]string{
			"flag first": append([]string{"--json"}, tc.args...),
			"flag last":  append(append([]string{}, tc.args...), "--json"),
		} {
			t.Run(tc.name+"/"+position, func(t *testing.T) {
				stdout, stderr, exitCode := runTopLevelForTest(t, args)
				envelope := assertJSONErrorEnvelope(t, stdout, stderr, exitCode, tc.command, codeInvalidArgument)

				if envelope.Error.Message != tc.message {
					t.Errorf("message = %q, want %q", envelope.Error.Message, tc.message)
				}
			})
		}
	}
}

func TestPlainErrorArgumentCount(t *testing.T) {
	stdout, stderr, exitCode := runTopLevelForTest(t, []string{"gem", "a", "b"})
	if want := "Error: accepts at most 1 arg(s), received 2\n"; exitCode != 1 || stdout != "" || stderr != want {
		t.Errorf("exit = %d, stdout = %q, stderr = %q, want exit 1 and stderr %q", exitCode, stdout, stderr, want)
	}
}

func TestArgumentCountAcceptsBoundaries(t *testing.T) {
	cases := []struct {
		cmd  *cobra.Command
		args []string
	}{
		{gemCmd, nil},
		{gemCmd, []string{"a"}},
		{modelCmd, []string{"a"}},
		{skeletonCmd, []string{"a"}},
		{skeletonCmd, []string{"a", "b"}},
		{aboutCmd, nil},
	}
	for _, tc := range cases {
		if err := tc.cmd.Args(tc.cmd, tc.args); err != nil {
			t.Errorf("%s %v: unexpected error: %v", tc.cmd.Name(), tc.args, err)
		}
	}
}

func TestJSONErrorEnvelopeUncodedErrorIsInternal(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
	testutil.WriteFile(t, filepath.Join(root, ".rails-kit.yml"), "[broken")

	stdout, stderr, exitCode := runTopLevelForTest(t, []string{"--root", root, "--json", "model", "user"})
	assertJSONErrorEnvelope(t, stdout, stderr, exitCode, "model", codeInternal)
}

// Run each invocation in a fresh process because Cobra retains parsed flags between calls.
func TestRoutesCLIHelper(t *testing.T) {
	if os.Getenv("RAILS_KIT_TEST_ROUTES_HELPER") != "1" {
		return
	}
	os.Exit(run(flag.Args()))
}

func runRoutesCLI(t *testing.T, root string, args ...string) (string, string, int) {
	t.Helper()
	argv := []string{"-test.run=^TestRoutesCLIHelper$", "--", "routes", "--root", root}
	cmd := exec.Command(os.Args[0], append(argv, args...)...)
	cmd.Env = append(os.Environ(), "RAILS_KIT_TEST_ROUTES_HELPER=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil && cmd.ProcessState == nil {
		t.Fatal(err)
	}
	return stdout.String(), stderr.String(), cmd.ProcessState.ExitCode()
}

func TestRuntimeRoutesJSON(t *testing.T) {
	for _, mode := range []struct {
		name  string
		flags []string
	}{
		{"cold", nil},
		{"refresh", []string{"--refresh"}},
		{"no-cache", []string{"--no-cache"}},
	} {
		t.Run(mode.name+"/missing", func(t *testing.T) {
			testutil.WriteFakeBundle(t, fakeBundleDir(t), checkClean)
			out, stderr, status := runRoutesCLI(t, writeCheckRoot(t), append([]string{"missing", "--json"}, mode.flags...)...)
			envelope := assertJSONErrorEnvelope(t, out, stderr, status, "routes", codeNotFound)
			if !strings.Contains(envelope.Error.Message, "missing") {
				t.Errorf("missing filter in error: %s", stderr)
			}
		})
		t.Run(mode.name+"/boot", func(t *testing.T) {
			testutil.WriteFakeBundleFailing(t, fakeBundleDir(t), "boot failed\n", 1)
			out, stderr, status := runRoutesCLI(t, writeCheckRoot(t), append([]string{"--json"}, mode.flags...)...)
			envelope := assertJSONErrorEnvelope(t, out, stderr, status, "routes", codeInternal)
			for _, detail := range []string{"boot failed", "try --static"} {
				if !strings.Contains(envelope.Error.Message, detail) {
					t.Errorf("missing %q in error: %s", detail, stderr)
				}
			}
		})
	}
	t.Run("cache write warning", func(t *testing.T) {
		root := writeCheckRoot(t)
		testutil.WriteFakeBundle(t, fakeBundleDir(t), checkClean)
		testutil.WriteFile(t, filepath.Join(root, "tmp"), "not a directory")
		out, stderr, status := runRoutesCLI(t, root, "missing", "--refresh", "--json")
		assertJSONErrorEnvelope(t, out, stderr, status, "routes", codeNotFound)
	})
	t.Run("success", func(t *testing.T) {
		testutil.WriteFakeBundle(t, fakeBundleDir(t), checkClean)
		out, stderr, status := runRoutesCLI(t, writeCheckRoot(t), "--json")
		if status != 0 || stderr != "" {
			t.Fatalf("exit %d, stderr %q", status, stderr)
		}
		var data routesJSON
		unwrapJSONEnvelope(t, out, "routes", &data)
		if len(data.Routes) != 2 {
			t.Errorf("expected two routes, got %s", out)
		}
	})
}

func TestRuntimeRoutesHumanProgress(t *testing.T) {
	root := writeCheckRoot(t)
	testutil.WriteFakeBundle(t, fakeBundleDir(t), checkClean)
	out, stderr, status := runRoutesCLI(t, root)
	if status != 0 || out != checkClean || !strings.Contains(stderr, "Running rails routes") {
		t.Fatalf("cold run: exit %d, stdout %q, stderr %q", status, out, stderr)
	}
	out, stderr, status = runRoutesCLI(t, root)
	if status != 0 || out != checkClean || stderr != "" {
		t.Errorf("cache hit: exit %d, stdout %q, stderr %q", status, out, stderr)
	}
}

func assertCheckFailure(t *testing.T, stderr, command, message string) {
	t.Helper()
	var envelope jsonErrorEnvelope
	if err := json.Unmarshal([]byte(stderr), &envelope); err != nil {
		t.Fatalf("expected one error envelope: %v\n%s", err, stderr)
	}
	if envelope.SchemaVersion != jsonSchemaVersion || envelope.Command != command || envelope.Error != (jsonError{Code: codeCheckFailed, Message: message}) || envelope.Warnings != nil {
		t.Errorf("unexpected check failure: %s", stderr)
	}
}
