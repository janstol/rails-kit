package cmd

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/testutil"
)

const referencesSchema = `ActiveRecord::Schema[8.1].define(version: 2026_01_01_000000) do
  create_table "companies", force: :cascade do |t|
  end

  create_table "posts", force: :cascade do |t|
    t.bigint "reviewer_id"
    t.bigint "user_id"
  end

  create_table "tags", force: :cascade do |t|
  end

  create_table "users", force: :cascade do |t|
    t.bigint "company_id"
    t.bigint "manager_id"
  end

  add_foreign_key "posts", "users", column: "reviewer_id", name: "fk_posts_reviewer", on_delete: :cascade
  add_foreign_key "users", "companies", on_delete: :nullify
  add_foreign_key "users", "users", column: "manager_id"
end
`

func writeSchemaApp(t *testing.T, schemaFile, content string) string {
	t.Helper()
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
	testutil.WriteFile(t, filepath.Join(root, "db", schemaFile), content)
	return root
}

func TestSchemaReferencesText(t *testing.T) {
	root := writeSchemaApp(t, "schema.rb", referencesSchema)
	want := `users
  Outgoing:
    users(company_id) -> companies(id)  on_delete: nullify
  Self-references:
    users(manager_id) -> users(id)
  Incoming:
    posts(reviewer_id) -> users(id)  on_delete: cascade  name: "fk_posts_reviewer"
    posts(user_id) -> users(id)  inferred from the column name, no declared constraint

tags
  none found

companies
  Incoming:
    users(company_id) -> companies(id)  on_delete: nullify
`
	if got := mustRunSchema(t, root, "users", "tags", "users", "companies", "--references"); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestSchemaReferencesHidesGeneratedNames(t *testing.T) {
	root := writeSchemaApp(t, "structure.sql", "CREATE TABLE a (b_id int CONSTRAINT fk_rails_0123456789 REFERENCES b, c_id int CONSTRAINT fk_rails_c REFERENCES c);")
	if got, want := mustRunSchema(t, root, "a", "--references"), "a\n  Outgoing:\n    a(b_id) -> b(?)\n    a(c_id) -> c(?)  name: \"fk_rails_c\"\n"; got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if got := mustRunSchema(t, root, "a", "--references", "--json"); !strings.Contains(got, `"name": "fk_rails_0123456789"`) || !strings.Contains(got, `"to_columns": []`) {
		t.Errorf("JSON = %s", got)
	}
}

func TestSchemaReferencesColor(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	root := writeSchemaApp(t, "schema.rb", referencesSchema)
	got := mustRunSchema(t, root, "users", "--references", "--color", "always")
	if !strings.HasPrefix(got, "\033[1musers\033[0m\n") || !strings.Contains(got, "users(id)  \033[2minferred from the column name") {
		t.Errorf("output is not styled: %q", got)
	}
}

func TestSchemaReferencesEmptyListIsArray(t *testing.T) {
	root := writeSchemaApp(t, "schema.rb", referencesSchema)
	var data struct {
		Tables []map[string]json.RawMessage `json:"tables"`
	}
	unwrapJSONEnvelope(t, mustRunSchema(t, root, "tags", "--references", "--json"), "schema", &data)
	if len(data.Tables) != 1 || string(data.Tables[0]["name"]) != `"tags"` || string(data.Tables[0]["references"]) != "[]" {
		t.Errorf("tables = %s", data.Tables)
	}
}

func TestSchemaReferencesErrors(t *testing.T) {
	const ambiguous = "CREATE TABLE a.x (); CREATE TABLE b.x (); CREATE TABLE y ();"
	for _, tc := range []struct {
		name, schemaFile, content string
		args                      []string
		code, message             string
	}{
		{"no table", "schema.rb", referencesSchema, nil, codeInvalidArgument, "--references needs at least one table"},
		{"with --diff", "schema.rb", referencesSchema, []string{"users", "--diff", "main"}, codeInvalidArgument, "cannot be used together"},
		{"unknown table", "schema.rb", referencesSchema, []string{"users", "compnies"}, codeNotFound, "did you mean 'companies'?"},
		{"ambiguous table", "structure.sql", ambiguous, []string{"y", "x"}, codeNotFound, "use 'a.x' or 'b.x'"},
		{"MySQL", "structure.sql", "CREATE TABLE `a` (\n  `b` int\n);\n", []string{"nope"}, codeParseError, "only PostgreSQL"},
		{"SQLite", "structure.sql", `CREATE TABLE IF NOT EXISTS "a" ("id" integer);`, []string{"nope"}, codeParseError, "only PostgreSQL"},
		{"syntax error", "schema.rb", "create_table(", []string{"users"}, codeParseError, "db/schema.rb: line 1"},
		{"missing file", "other.rb", "", []string{"users"}, codeParseError, "cannot open schema"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := writeSchemaApp(t, tc.schemaFile, tc.content)
			stdout, stderr, exitCode := runSchema(t, root, append([]string{"--json", "--references"}, tc.args...)...)
			assertJSONErrorEnvelope(t, stdout, stderr, exitCode, "schema", tc.code)
			if !strings.Contains(stderr, tc.message) {
				t.Errorf("stderr = %s, want %q", stderr, tc.message)
			}
		})
	}
}

func TestSchemaReferencesWarnings(t *testing.T) {
	root := writeSchemaApp(t, "schema.rb", `create_table "cacti" do |t| end
create_table "notes" do |t|
  t.bigint "cactus_id"
end
add_foreign_key "notes", "cacti"
`)
	stdout, stderr, exitCode := runSchema(t, root, "cacti", "--references")
	if exitCode != 0 || stdout != "cacti\n  Incoming:\n    notes(?) -> cacti(id)\n" || !strings.HasPrefix(stderr, "Warning: "+filepath.Join(root, "db", "schema.rb")+":5: ") {
		t.Errorf("exit code %d\nstdout: %s\nstderr: %s", exitCode, stdout, stderr)
	}

	stdout, _, _ = runSchema(t, root, "cacti", "--references", "--json")
	var envelope struct {
		Warnings []jsonWarning `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
		t.Fatal(err)
	}
	if len(envelope.Warnings) != 1 || envelope.Warnings[0].Code != warningUnsupportedSchema || envelope.Warnings[0].Location.StartLine != 5 || !strings.Contains(stdout, `"from_columns": []`) {
		t.Errorf("JSON = %s", stdout)
	}

	testutil.WriteFile(t, filepath.Join(root, ".rails-kit.yml"), "plurals:\n  cactus: cacti\n")
	if got := mustRunSchema(t, root, "cacti", "--references"); !strings.Contains(got, "notes(cactus_id) -> cacti(id)\n") {
		t.Errorf("configured plural: %s", got)
	}
}
