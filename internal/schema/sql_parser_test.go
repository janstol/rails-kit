package schema_test

import (
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/schema"
	"github.com/janstol/rails-kit/internal/testutil"
)

const testdataStructureSQL = "../../testdata/db/structure.sql"

func TestSQLListTables(t *testing.T) {
	tables, err := schema.ListTables(testdataStructureSQL)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"comments", "posts", "posts_tags", "tags", "users"}
	if len(tables) != len(want) {
		t.Fatalf("got %v, want %v", tables, want)
	}
	for i, w := range want {
		if tables[i] != w {
			t.Errorf("tables[%d] = %q, want %q", i, tables[i], w)
		}
	}
}

func TestSQLExcludesInternalTables(t *testing.T) {
	tables, err := schema.ListTables(testdataStructureSQL)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, name := range tables {
		if name == "schema_migrations" || name == "ar_internal_metadata" {
			t.Errorf("internal table %q should not appear in ListTables output", name)
		}
	}
}

func TestSQLExtractTables(t *testing.T) {
	t.Run("single table", func(t *testing.T) {
		out, err := schema.ExtractTables(testdataStructureSQL, []string{"users"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "CREATE TABLE users") {
			t.Error("output does not contain CREATE TABLE users")
		}
		if !strings.Contains(out, "index_users_on_email") {
			t.Error("output does not contain email index")
		}
	})

	t.Run("table with foreign keys", func(t *testing.T) {
		out, err := schema.ExtractTables(testdataStructureSQL, []string{"comments"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "FOREIGN KEY") {
			t.Error("output does not contain FOREIGN KEY for comments")
		}
		if !strings.Contains(out, "posts") {
			t.Error("output does not reference posts in foreign key")
		}
	})

	t.Run("unknown table", func(t *testing.T) {
		_, err := schema.ExtractTables(testdataStructureSQL, []string{"nonexistent"})
		if err == nil {
			t.Error("expected error for unknown table")
		}
	})

	t.Run("multiple tables", func(t *testing.T) {
		out, err := schema.ExtractTables(testdataStructureSQL, []string{"users", "posts"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "CREATE TABLE users") {
			t.Error("missing users table")
		}
		if !strings.Contains(out, "CREATE TABLE posts") {
			t.Error("missing posts table")
		}
	})

	t.Run("join table", func(t *testing.T) {
		out, err := schema.ExtractTables(testdataStructureSQL, []string{"posts_tags"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out, "CREATE TABLE posts_tags") {
			t.Error("output does not contain CREATE TABLE posts_tags")
		}
		if !strings.Contains(out, "index_posts_tags_on_post_id_and_tag_id") {
			t.Error("output does not contain unique index for posts_tags")
		}
	})
}

func TestSQLExtractTableMap(t *testing.T) {
	t.Run("single table", func(t *testing.T) {
		result, err := schema.ExtractTableMap(testdataStructureSQL, []string{"users"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(result) != 1 {
			t.Fatalf("expected 1 entry, got %d", len(result))
		}
		v, ok := result["users"]
		if !ok {
			t.Fatal("missing 'users' key")
		}
		if !strings.Contains(v, "CREATE TABLE users") {
			t.Error("output does not contain CREATE TABLE users")
		}
	})

	t.Run("unknown table", func(t *testing.T) {
		_, err := schema.ExtractTableMap(testdataStructureSQL, []string{"nonexistent"})
		if err == nil {
			t.Error("expected error for unknown table")
		}
	})
}

func TestSQLForeignKeyMultiLine(t *testing.T) {
	out, err := schema.ExtractTables(testdataStructureSQL, []string{"comments"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// The FK statement should be multi-line (ALTER TABLE ... \n    ADD CONSTRAINT ...)
	if !strings.Contains(out, "ALTER TABLE ONLY comments") {
		t.Error("output does not contain ALTER TABLE ONLY comments")
	}
	if !strings.Contains(out, "ADD CONSTRAINT") {
		t.Error("output does not contain ADD CONSTRAINT")
	}
	// Both FKs for comments should be present
	if !strings.Contains(out, "REFERENCES posts") {
		t.Error("missing FK to posts")
	}
	if !strings.Contains(out, "REFERENCES users") {
		t.Error("missing FK to users")
	}
}

const publicUsersSQL = `CREATE TABLE public.users (
    id bigint NOT NULL
);

CREATE INDEX index_public_users ON public.users USING btree (id);

ALTER TABLE ONLY public.users
    ADD CONSTRAINT fk_public_users FOREIGN KEY (id) REFERENCES public.accounts(id);

`

const auditUsersSQL = `CREATE TABLE audit.users (
    event text
);

CREATE INDEX index_audit_users ON ONLY audit.users USING btree (event);

ALTER TABLE ONLY audit.users
    ADD CONSTRAINT fk_audit_users FOREIGN KEY (event) REFERENCES audit.events(name);

`

const singleSchemaSQL = `CREATE TABLE public.accounts (
    id bigint
);

CREATE TABLE audit.events (
    name text
);

CREATE TABLE audit.schema_migrations (
    version character varying NOT NULL
);

`

func writeStructureSQL(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "structure.sql")
	testutil.WriteFile(t, path, content)
	return path
}

func TestSQLSameTableNameInSeveralSchemas(t *testing.T) {
	wantDefinitions := map[string]string{
		"public.users": publicUsersSQL,
		"audit.users":  auditUsersSQL,
	}
	for order, content := range map[string]string{
		"public first": publicUsersSQL + auditUsersSQL + singleSchemaSQL,
		"audit first":  auditUsersSQL + publicUsersSQL + singleSchemaSQL,
	} {
		t.Run(order, func(t *testing.T) {
			path := writeStructureSQL(t, content)

			tables, err := schema.ListTables(path)
			if err != nil {
				t.Fatal(err)
			}
			if want := []string{"accounts", "audit.users", "events", "public.users"}; !slices.Equal(tables, want) {
				t.Errorf("tables = %v, want %v", tables, want)
			}

			for name, sql := range wantDefinitions {
				want := strings.TrimSuffix(sql, "\n")
				out, err := schema.ExtractTables(path, []string{name})
				if err != nil {
					t.Fatal(err)
				}
				if out != want {
					t.Errorf("%s text =\n%s\nwant\n%s", name, out, want)
				}
				byName, err := schema.ExtractTableMap(path, []string{name})
				if err != nil {
					t.Fatal(err)
				}
				if len(byName) != 1 || byName[name] != want {
					t.Errorf("%s map = %#v", name, byName)
				}
			}
		})
	}
}

func TestSQLTableLookupErrors(t *testing.T) {
	path := writeStructureSQL(t, publicUsersSQL+auditUsersSQL+singleSchemaSQL)
	const ambiguous = "table name is ambiguous: users (use 'audit.users' or 'public.users')"
	tests := []struct {
		names []string
		want  string
	}{
		{[]string{"users"}, ambiguous},
		{[]string{"acounts", "users", "zzzzzz"}, "table(s) not found in schema: acounts (did you mean 'accounts'?), zzzzzz; " + ambiguous},
		{[]string{"audit.userz"}, "table(s) not found in schema: audit.userz; did you mean 'audit.users'?"},
		{[]string{"audit.evnts"}, "table(s) not found in schema: audit.evnts; did you mean 'audit.events'?"},
		{[]string{"public.events"}, "table(s) not found in schema: public.events"},
	}
	for _, tt := range tests {
		_, textErr := schema.ExtractTables(path, tt.names)
		_, mapErr := schema.ExtractTableMap(path, tt.names)
		for _, err := range []error{textErr, mapErr} {
			var lookupErr *schema.LookupError
			if !errors.As(err, &lookupErr) || err.Error() != tt.want {
				t.Errorf("%v: got %v\nwant %s", tt.names, err, tt.want)
			}
		}
	}
}

func TestSQLUniqueTableAcceptsShortAndQualifiedName(t *testing.T) {
	path := writeStructureSQL(t, publicUsersSQL+auditUsersSQL+singleSchemaSQL)
	want := "CREATE TABLE audit.events (\n    name text\n);\n"
	for _, names := range [][]string{{"events"}, {"audit.events"}, {"events", "audit.events"}} {
		out, err := schema.ExtractTables(path, names)
		if err != nil || out != want {
			t.Errorf("%v: text = %q, %v", names, out, err)
		}
		byName, err := schema.ExtractTableMap(path, names)
		if err != nil || len(byName) != 1 || byName["events"] != want {
			t.Errorf("%v: map = %#v, %v", names, byName, err)
		}
	}
}

func TestSQLQuotedNames(t *testing.T) {
	path := writeStructureSQL(t, `CREATE TABLE "my-app"."odd ""name""" (
    id bigint
);

CREATE INDEX index_odd ON "my-app"."odd ""name""" USING btree (id);

ALTER TABLE ONLY "my-app"."odd ""name"""
    ADD CONSTRAINT fk_odd FOREIGN KEY (id) REFERENCES public.users(id);
`)
	tables, err := schema.ListTables(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{`odd "name"`}; !slices.Equal(tables, want) {
		t.Fatalf("tables = %q, want %q", tables, want)
	}
	out, err := schema.ExtractTables(path, []string{`my-app.odd "name"`})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "index_odd") || !strings.Contains(out, "fk_odd") {
		t.Errorf("missing index or foreign key:\n%s", out)
	}
}

func TestSQLUnqualifiedStatementsAttachToOnlyMatchingTable(t *testing.T) {
	path := writeStructureSQL(t, publicUsersSQL+auditUsersSQL+singleSchemaSQL+
		"CREATE INDEX index_events ON events USING btree (name);\nCREATE INDEX index_unclear ON users USING btree (id);\n")
	out, err := schema.ExtractTables(path, []string{"events", "public.users", "audit.users"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "index_events") {
		t.Errorf("missing index_events:\n%s", out)
	}
	if strings.Contains(out, "index_unclear") {
		t.Errorf("an index on an ambiguous table must not be attached:\n%s", out)
	}
}

func TestSQLTableEndsAtItsOwnSemicolon(t *testing.T) {
	const afterLogs = "CREATE TABLE public.after_logs (\n    id bigint\n);\n"
	const last = "CREATE TABLE public.last (\n    id bigint\n);\n"
	const partitioned = "CREATE TABLE public.logs (\n    id bigint\n)\nPARTITION BY RANGE (id);\n"

	tests := []struct {
		name string
		sql  string
		want map[string]string // definitions besides after_logs and last; defaults to logs with sql as its text
	}{
		{name: "PARTITION BY", sql: partitioned},
		{name: "INHERITS", sql: "CREATE TABLE public.logs (\n    id bigint\n)\nINHERITS (public.events);\n"},
		{name: "WITH", sql: "CREATE TABLE public.logs (\n    id bigint\n)\nWITH (fillfactor='70');\n"},
		{name: "PARTITION BY and WITH", sql: "CREATE TABLE public.logs (\n    id bigint\n)\nPARTITION BY RANGE (id)\nWITH (fillfactor='70');\n"},
		{name: "no columns", sql: "CREATE TABLE public.logs (\n)\nINHERITS (public.events);\n"},
		{name: "one line", sql: "CREATE TABLE public.logs (id bigint);\n"},
		{name: "semicolon in a default", sql: "CREATE TABLE public.logs (\n    body text DEFAULT 'first;\nsecond;\n'::text,\n    id bigint\n)\nPARTITION BY RANGE (id);\n"},
		{name: "CRLF", sql: strings.ReplaceAll(partitioned, "\n", "\r\n")},
		{
			name: "internal table",
			sql:  "CREATE TABLE public.schema_migrations (\n    version character varying NOT NULL\n)\nWITH (fillfactor='70');\n",
			want: map[string]string{},
		},
		{
			name: "foreign table",
			sql:  "CREATE FOREIGN TABLE public.remote (\n    id bigint\n)\nSERVER other\nOPTIONS (\n    table_name 'remote'\n);\n",
			want: map[string]string{},
		},
		{name: "unlogged table", sql: "CREATE UNLOGGED TABLE public.logs (\n    id bigint\n)\nWITH (fillfactor='70');\n"},
		{
			name: "unlogged table with index and foreign key",
			sql: "CREATE UNLOGGED TABLE public.logs (\n    id bigint\n);\n" +
				"\nCREATE INDEX index_logs ON public.logs USING btree (id);\n" +
				"\nALTER TABLE ONLY public.logs\n    ADD CONSTRAINT fk_logs FOREIGN KEY (id) REFERENCES public.last(id);\n",
		},
		{
			name: "partition with index and foreign key",
			sql: partitioned +
				"\nCREATE TABLE public.logs_1 (\n    id bigint\n);\n" +
				"\nALTER TABLE ONLY public.logs ATTACH PARTITION public.logs_1 FOR VALUES FROM ('1') TO ('2');\n" +
				"\nCREATE INDEX index_logs ON ONLY public.logs USING btree (id);\n" +
				"\nALTER TABLE public.logs\n    ADD CONSTRAINT fk_logs FOREIGN KEY (id) REFERENCES public.last(id);\n",
			want: map[string]string{
				"logs": partitioned +
					"\nCREATE INDEX index_logs ON ONLY public.logs USING btree (id);\n" +
					"\nALTER TABLE public.logs\n    ADD CONSTRAINT fk_logs FOREIGN KEY (id) REFERENCES public.last(id);\n",
				"logs_1": "CREATE TABLE public.logs_1 (\n    id bigint\n);\n",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := map[string]string{"after_logs": afterLogs, "last": last}
			if tt.want == nil {
				want["logs"] = tt.sql
			}
			maps.Copy(want, tt.want)
			assertSQLDefinitions(t, tt.sql+"\n"+afterLogs+"\n"+last, want)
		})
	}

	t.Run("unterminated last table", func(t *testing.T) {
		const unterminated = "CREATE TABLE public.last (\n    id bigint\n)\nPARTITION BY RANGE (id)\n"
		assertSQLDefinitions(t, partitioned+"\n"+unterminated, map[string]string{"logs": partitioned, "last": unterminated})
	})
}

// assertSQLDefinitions checks that structure.sql with the given content has exactly the wanted tables and definitions.
func assertSQLDefinitions(t *testing.T, content string, want map[string]string) {
	t.Helper()
	path := writeStructureSQL(t, content)
	tables, err := schema.ListTables(path)
	if err != nil {
		t.Fatal(err)
	}
	if names := slices.Sorted(maps.Keys(want)); !slices.Equal(tables, names) {
		t.Fatalf("tables = %v, want %v", tables, names)
	}
	got, err := schema.ExtractTableMap(path, tables)
	if err != nil {
		t.Fatal(err)
	}
	for name, sql := range want {
		if got[name] != sql {
			t.Errorf("%s =\n%q\nwant\n%q", name, got[name], sql)
		}
	}
}
