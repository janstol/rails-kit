package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/source"
	"github.com/janstol/rails-kit/internal/testutil"
)

const (
	diffSchemaOld = `ActiveRecord::Schema[8.1].define(version: 2026_01_01_000000) do
  create_table "carts", force: :cascade do |t|
  end

  create_table "posts", force: :cascade do |t|
    t.string "title"
  end

  create_table "users", force: :cascade do |t|
    t.string "nickname"
    t.integer "status", default: 0
  end
end
`
	diffSchemaNew = `ActiveRecord::Schema[8.1].define(version: 2026_02_02_000000) do
  create_table "invoices", id: :uuid, default: -> { "gen_random_uuid()" }, force: :cascade do |t|
    t.decimal "total", precision: 10, scale: 2, null: false
  end

  create_table "posts", force: :cascade do |t|
    t.string "title", null: true
  end

  create_table "users", comment: "People", force: :cascade do |t|
    t.string "email", null: false
    t.integer "status", default: 1, null: false
    t.index ["email"], name: "index_users_on_email", unique: true
  end
end
`
)

// writeDiffApp commits schemaFile with the old content in a new repository and then writes the new content.
func writeDiffApp(t *testing.T, schemaFile, old, current string) string {
	t.Helper()
	root := t.TempDir()
	testutil.InitGitRepo(t, root)
	testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
	testutil.WriteFile(t, filepath.Join(root, "db", schemaFile), old)
	testutil.GitCommit(t, root, "config", "db")
	testutil.WriteFile(t, filepath.Join(root, "db", schemaFile), current)
	return root
}

// runSchema runs `schema` through the top-level entry point. Its flags keep their value and Changed state between runs, so both are reset.
func runSchema(t *testing.T, root string, args ...string) (stdout, stderr string, exitCode int) {
	t.Helper()
	defer func() {
		for _, name := range []string{"diff", "references"} {
			f := schemaCmd.Flags().Lookup(name)
			_ = f.Value.Set(f.DefValue)
			f.Changed = false
		}
	}()
	return runTopLevelForTest(t, append([]string{"--root", root, "schema"}, args...))
}

func mustRunSchema(t *testing.T, root string, args ...string) string {
	t.Helper()
	stdout, stderr, exitCode := runSchema(t, root, args...)
	if exitCode != 0 || stderr != "" {
		t.Fatalf("schema %v: exit code %d, stderr: %s", args, exitCode, stderr)
	}
	return stdout
}

func TestSchemaDiffGolden(t *testing.T) {
	goldenDir, err := filepath.Abs("testdata/golden")
	if err != nil {
		t.Fatal(err)
	}
	root := writeDiffApp(t, "schema.rb", diffSchemaOld, diffSchemaNew)
	commit := testutil.Git(t, root, "rev-parse", "HEAD")
	for name, args := range map[string][]string{
		"schema_diff":      {"--diff", "main"},
		"schema_diff_json": {"--diff", "main", "--json"},
	} {
		out := mustRunSchema(t, root, args...)
		out = strings.ReplaceAll(strings.ReplaceAll(out, commit, "<commit>"), commit[:7], "<commit>")
		compareGolden(t, filepath.Join(goldenDir, name+".golden"), out)
	}
}

func TestSchemaDiffRevisionsAndNames(t *testing.T) {
	root := writeDiffApp(t, "schema.rb", diffSchemaOld, diffSchemaNew)
	testutil.Git(t, root, "tag", "v1")
	testutil.GitCommit(t, root, "db")

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--diff", "main"}, "No schema changes against main.\n"},
		{[]string{"posts", "--diff", "v1"}, "No schema changes against v1 in posts.\n"},
		{[]string{"carts", "--diff", "HEAD~1"}, "Dropped tables:\n  carts\n"},
		{[]string{"invoices", "--diff", "HEAD~1"}, "Added tables:\n  invoices\n"},
	} {
		if out := mustRunSchema(t, root, tc.args...); !strings.HasSuffix(out, tc.want) {
			t.Errorf("schema %v = %q, want suffix %q", tc.args, out, tc.want)
		}
	}
}

func TestSchemaDiffColor(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	root := writeDiffApp(t, "schema.rb", diffSchemaOld, diffSchemaNew)
	if out := mustRunSchema(t, root, "--diff", "main", "--color", "always"); !strings.Contains(out, "\033[1mAdded tables:\033[0m\n  \033[36minvoices\033[0m\n") {
		t.Errorf("output is not styled: %q", out)
	}
}

func TestSchemaDiffShowsLineBreaksInText(t *testing.T) {
	root := writeDiffApp(t, "structure.sql", "CREATE TABLE a (x text);", "CREATE TABLE a (x text DEFAULT 'b\nc');")
	if out := mustRunSchema(t, root, "--diff", "main"); !strings.Contains(out, `~ x default: none -> 'b\nc'`) {
		t.Errorf("output = %q", out)
	}
}

func TestSchemaDiffAppInSubdirectoryAndAbsolutePath(t *testing.T) {
	repo := t.TempDir()
	testutil.InitGitRepo(t, repo)
	root := filepath.Join(repo, "apps", "shop")
	shared := filepath.Join(repo, "shared", "schema.rb")
	testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
	testutil.WriteFile(t, filepath.Join(root, "db", "schema.rb"), diffSchemaOld)
	testutil.WriteFile(t, shared, `create_table "shared" do |t| end`)
	testutil.GitCommit(t, repo, "apps", "shared")

	testutil.WriteFile(t, filepath.Join(root, "db", "schema.rb"), diffSchemaNew)
	if out := mustRunSchema(t, root, "--diff", "HEAD"); !strings.Contains(out, "Comparing db/schema.rb with HEAD") || !strings.Contains(out, "invoices") {
		t.Errorf("subdirectory: %q", out)
	}

	testutil.WriteFile(t, filepath.Join(root, ".rails-kit.yml"), "schema_path: "+filepath.ToSlash(shared)+"\n")
	testutil.WriteFile(t, shared, "")
	if out := mustRunSchema(t, root, "--diff", "HEAD"); !strings.Contains(out, "Dropped tables:\n  shared\n") {
		t.Errorf("absolute path: %q", out)
	}
}

func TestSchemaDiffLeavesRepositoryAlone(t *testing.T) {
	root := writeDiffApp(t, "schema.rb", diffSchemaOld, diffSchemaNew)
	state := func() string {
		index, err := os.ReadFile(filepath.Join(root, ".git", "index"))
		if err != nil {
			t.Fatal(err)
		}
		schema, err := os.ReadFile(filepath.Join(root, "db", "schema.rb"))
		if err != nil {
			t.Fatal(err)
		}
		return string(index) + string(schema) + testutil.Git(t, root, "--no-optional-locks", "status", "--porcelain") + testutil.Git(t, root, "rev-parse", "HEAD")
	}
	before := state()
	mustRunSchema(t, root, "--diff", "main")
	if state() != before {
		t.Error("the repository changed")
	}
}

func TestSchemaDiffErrors(t *testing.T) {
	mysql := "CREATE TABLE `a` (\n  `b` int\n);\n"
	for _, tc := range []struct {
		name, schemaFile, old, current string
		args                           []string
		code, message                  string
	}{
		{name: "empty revision", args: []string{"--diff", ""}, code: codeInvalidArgument, message: "needs a Git revision"},
		{name: "unknown revision", args: []string{"--diff", "nope"}, code: codeInvalidArgument, message: "does not name a commit"},
		{name: "option as revision", args: []string{"--diff=--all"}, code: codeInvalidArgument, message: "does not name a commit"},
		{name: "tree", args: []string{"--diff", "HEAD^{tree}"}, code: codeInvalidArgument, message: "does not name a commit"},
		{name: "unknown table", args: []string{"nope", "--diff", "main"}, code: codeNotFound, message: "nope"},
		{name: "ambiguous table", schemaFile: "structure.sql", old: "CREATE TABLE a.x ();", current: "CREATE TABLE a.x (); CREATE TABLE b.x ();", args: []string{"x", "--diff", "main"}, code: codeNotFound, message: "ambiguous"},
		{name: "syntax error in the old file", old: "create_table(", args: []string{"--diff", "main"}, code: codeParseError, message: "db/schema.rb at main: line 1"},
		{name: "syntax error in the new file", current: "create_table(", args: []string{"--diff", "main"}, code: codeParseError, message: "db/schema.rb: line 1"},
		{name: "MySQL", schemaFile: "structure.sql", old: mysql, current: mysql, args: []string{"--diff", "main"}, code: codeParseError, message: "only PostgreSQL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := tc.schemaFile
			if file == "" {
				file = "schema.rb"
			}
			root := writeDiffApp(t, file, tc.old, tc.current)
			stdout, stderr, exitCode := runSchema(t, root, append([]string{"--json"}, tc.args...)...)
			assertJSONErrorEnvelope(t, stdout, stderr, exitCode, "schema", tc.code)
			if !strings.Contains(stderr, tc.message) {
				t.Errorf("stderr = %s, want %q", stderr, tc.message)
			}
		})
	}
}

func TestSchemaDiffMissingFiles(t *testing.T) {
	root := writeDiffApp(t, "schema.rb", diffSchemaOld, diffSchemaNew)
	assertError := func(root, code, message string) {
		t.Helper()
		stdout, stderr, exitCode := runSchema(t, root, "--json", "--diff", "main")
		assertJSONErrorEnvelope(t, stdout, stderr, exitCode, "schema", code)
		if !strings.Contains(stderr, message) {
			t.Errorf("stderr = %s, want %q", stderr, message)
		}
	}

	if err := os.Remove(filepath.Join(root, "db", "schema.rb")); err != nil {
		t.Fatal(err)
	}
	assertError(root, codeParseError, "cannot open schema")

	testutil.WriteFile(t, filepath.Join(root, "db", "structure.sql"), "CREATE TABLE a ();")
	assertError(root, codeNotFound, "main has schema.rb instead of structure.sql")

	testutil.WriteFile(t, filepath.Join(root, ".rails-kit.yml"), "schema_path: db/other.rb\n")
	testutil.WriteFile(t, filepath.Join(root, "db", "other.rb"), "")
	assertError(root, codeNotFound, "db/other.rb does not exist at main")

	plain := t.TempDir()
	testutil.IsolateGit(t, plain)
	testutil.WriteFile(t, filepath.Join(plain, "config", "application.rb"), "")
	testutil.WriteFile(t, filepath.Join(plain, "db", "schema.rb"), "")
	assertError(plain, codeInternal, "not a git repository")
}

func TestSchemaDiffWarnings(t *testing.T) {
	root := writeDiffApp(t, "schema.rb", "create_table name do |t| end\n", "\ncreate_table name do |t| end\n")
	const message = "create_table was skipped because its table name is not a plain string"
	want := []jsonWarning{
		{Code: warningUnsupportedSchema, Message: message + " (in the version at main)", Location: source.Location{Path: "db/schema.rb", StartLine: 1}},
		{Code: warningUnsupportedSchema, Message: message, Location: source.Location{Path: "db/schema.rb", StartLine: 2}},
	}
	path := filepath.Join(root, "db", "schema.rb")
	wantText := fmt.Sprintf("Warning: %s:1: %s\nWarning: %s:2: %s\n", path, want[0].Message, path, want[1].Message)

	stdout, stderr, exitCode := runSchema(t, root, "--diff", "main")
	if exitCode != 0 || stdout != "No schema changes against main.\n" || stderr != wantText {
		t.Errorf("exit code %d\nstdout: %s\nstderr: %s", exitCode, stdout, stderr)
	}

	var envelope struct {
		Warnings []jsonWarning `json:"warnings"`
	}
	stdout, stderr, exitCode = runSchema(t, root, "--diff", "main", "--json")
	if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
		t.Fatal(err)
	}
	if exitCode != 0 || stderr != wantText || !slices.Equal(envelope.Warnings, want) {
		t.Errorf("exit code %d\nwarnings: %+v\nstderr: %s", exitCode, envelope.Warnings, stderr)
	}

	// With an error, the warnings are part of the JSON object on stderr.
	envelope.Warnings = nil
	stdout, stderr, exitCode = runSchema(t, root, "users", "--diff", "main", "--json")
	if err := json.Unmarshal([]byte(stderr), &envelope); err != nil {
		t.Fatalf("stderr is not one JSON object: %v\n%s", err, stderr)
	}
	if exitCode != 1 || stdout != "" || !slices.Equal(envelope.Warnings, want) {
		t.Errorf("exit code %d\nstdout: %s\nwarnings: %+v", exitCode, stdout, envelope.Warnings)
	}
}
