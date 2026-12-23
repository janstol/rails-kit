package cmd

import (
	"path/filepath"
	"testing"

	"github.com/janstol/rails-kit/internal/testutil"
)

func writeMultiSchemaFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
	testutil.WriteFile(t, filepath.Join(root, "db", "structure.sql"), `CREATE TABLE public.users (
    id bigint
);

CREATE TABLE audit.users (
    event text
);

CREATE TABLE audit.events (
    name text
);

CREATE INDEX index_users_on_id ON public.users USING btree (id);
`)
	return root
}

func TestSchemaQualifiedTableTextMatchesJSON(t *testing.T) {
	root := writeMultiSchemaFixture(t)
	for requested, listed := range map[string]string{
		"public.users": "public.users",
		"audit.users":  "audit.users",
		"audit.events": "events",
	} {
		t.Run(requested, func(t *testing.T) {
			text, _, err := runCmdForTest(t, schemaCmd, root, []string{requested})
			if err != nil {
				t.Fatal(err)
			}
			out, _, err := runCmdForTestJSON(t, schemaCmd, root, []string{requested})
			if err != nil {
				t.Fatal(err)
			}
			var data schemaJSON
			unwrapJSONEnvelope(t, out, "schema", &data)
			if len(data.Tables) != 1 || data.Tables[0].Name != listed || data.Tables[0].Definition != text {
				t.Errorf("%s: JSON = %#v\ntext = %q", requested, data.Tables, text)
			}
		})
	}
}

func TestSchemaLookupErrorsAreNotFound(t *testing.T) {
	root := writeMultiSchemaFixture(t)
	for _, name := range []string{"users", "nonexistent"} {
		t.Run(name, func(t *testing.T) {
			stdout, stderr, exitCode := runTopLevelForTest(t, []string{"--root", root, "--json", "schema", name})
			assertJSONErrorEnvelope(t, stdout, stderr, exitCode, "schema", codeNotFound)
		})
	}
}

func TestSchemaMissingFileIsParseError(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")

	stdout, stderr, exitCode := runTopLevelForTest(t, []string{"--root", root, "--json", "schema", "users"})
	assertJSONErrorEnvelope(t, stdout, stderr, exitCode, "schema", codeParseError)
}

func TestCompleteSchemaTablesQualifiesAmbiguousNames(t *testing.T) {
	root := writeMultiSchemaFixture(t)
	candidates, _, _, _ := runCompletionForTest(t, schemaCmd, root, nil, "")
	mustEqualStrings(t, candidates, []string{"audit.users", "events", "public.users"})
}
