package schema

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustParseStructure(t *testing.T, filename, src string) *Structure {
	t.Helper()
	s, err := ParseStructure(filename, []byte(src))
	if err != nil {
		t.Fatalf("ParseStructure: %v\n%s", err, src)
	}
	return s
}

func compareSources(t *testing.T, filename, old, current string, names ...string) Diff {
	t.Helper()
	diff, err := Compare(mustParseStructure(t, filename, old), mustParseStructure(t, filename, current), names)
	if err != nil {
		t.Fatal(err)
	}
	return diff
}

func ruby(body string) string {
	return "ActiveRecord::Schema[8.1].define(version: 2026_01_01_000000) do\n" + body + "\nend\n"
}

// summary renders a diff as short lines, such as "users ~status null true>false".
func summary(diff Diff) string {
	var lines []string
	add := func(parts ...string) { lines = append(lines, strings.Join(parts, " ")) }
	text := func(s *string) string {
		if s == nil {
			return "-"
		}
		return *s
	}
	for _, table := range diff.Added {
		add("+" + table.Name)
	}
	for _, table := range diff.Dropped {
		add("-" + table.Name)
	}
	for _, table := range diff.Changed {
		for _, c := range table.AddedColumns {
			add(table.Name, "+"+c.Name, c.Type)
		}
		for _, c := range table.DroppedColumns {
			add(table.Name, "-"+c.Name, c.Type)
		}
		for _, c := range table.ChangedColumns {
			for _, v := range c.Changes {
				add(table.Name, "~"+c.Name, v.Attribute, text(v.From)+">"+text(v.To))
			}
		}
		for _, v := range table.ChangedOptions {
			add(table.Name, "~", v.Attribute, text(v.From)+">"+text(v.To))
		}
		for _, d := range table.AddedDefinitions {
			add(table.Name, "+", d.Kind, d.Definition)
		}
		for _, d := range table.DroppedDefinitions {
			add(table.Name, "-", d.Kind, d.Definition)
		}
	}
	return strings.Join(lines, "\n")
}

type diffCase struct {
	name, old, current, want string
}

func runDiffCases(t *testing.T, filename string, wrap func(string) string, cases []diffCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := summary(compareSources(t, filename, wrap(tc.old), wrap(tc.current))); got != tc.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}

func TestCompareRuby(t *testing.T) {
	users := func(body string) string {
		return `create_table "users", force: :cascade do |t|` + "\n" + body + "\nend"
	}
	runDiffCases(t, "schema.rb", ruby, []diffCase{
		{"tables", `create_table "carts" do |t| end`, `create_table "invoices" do |t| end`, "+invoices\n-carts"},
		{"columns", users(`t.string "nickname"`), users(`t.string "email", null: false`), "users +email string\nusers -nickname string"},
		{
			"changed column",
			users(`t.integer "status", default: 0, limit: 2`),
			users(`t.bigint "status", default: 1, null: false`),
			"users ~status default 0>1\nusers ~status limit 2>-\nusers ~status null true>false\nusers ~status type integer>bigint",
		},
		{"explicit defaults", users(`t.string "a", null: true, default: nil`), users(`t.string "a"`), ""},
		{"empty string is a default", users(`t.string "a"`), users(`t.string "a", default: ""`), `users ~a default ->""`},
		{
			"formatting only",
			"# old\n" + users(`t.string "a", limit: 5, null: false
				t.text "b", default: -> { "now()" }
				t.index ["a", "b"], name: "i", order: { a: :desc, b: :asc }, unique: true`) + "\n" + `create_table "posts" do |t| end`,
			`create_table("posts") { |t| }` + "\n" + `create_table 'users', :force => true do |x|
				x.index [ :a,
					:b ], unique: true, order: {b: :asc, a: :desc}, name: 'i' # comment
				x.column "b", "text", default: ->{ 'now()' }
				x.string "a", :null => false, limit: 5
			end`,
			"",
		},
		{
			"option-like text in defaults",
			users(`t.string "a", default: "x, null: false # end"`),
			users(`t.string "a", default: "x, null: true # end"`),
			`users ~a default "x, null: false # end">"x, null: true # end"`,
		},
		{"whitespace in strings", users(`t.string "a", default: "x  y"`), users(`t.string "a", default: "x y"`), `users ~a default "x  y">"x y"`},
		{"whitespace in lambdas", users(`t.string "a", default: -> { "'x  y'" }`), users(`t.string "a", default: -> { "'x y'" }`), `users ~a default -> { "'x  y'" }>-> { "'x y'" }`},
		{"heredoc text", users("t.string \"a\", comment: <<~X\n  one\n  two\nX"), users("t.string \"a\", comment: <<~X\n  one\n  three\nX"), "users ~a comment <<~X><<~X"},
		{"array default", users(`t.string "a", default: ["x", "y"], array: true`), users(`t.string "a", default: ["x"], array: true`), `users ~a default ["x", "y"]>["x"]`},
		{"virtual column", users(`t.virtual "a", type: :string, as: "x", stored: true`), users(`t.virtual "a", type: :text, as: "x", stored: true`), "users ~a type string>text"},
		{"primary key type", `create_table "a" do |t| end`, `create_table "a", id: :uuid, default: -> { "gen()" } do |t| end`, "a ~id default ->-> { \"gen()\" }\na ~id type bigint>uuid"},
		{"primary key hash", `create_table "a", id: :uuid do |t| end`, `create_table "a", id: { type: :uuid, comment: "x" } do |t| end`, `a ~id comment ->"x"`},
		{"primary key name", `create_table "a", primary_key: "x" do |t| end`, `create_table "a", primary_key: "y" do |t| end`, "a +y bigint\na -x bigint\na + primary_key \"y\"\na - primary_key \"x\""},
		{"no primary key", `create_table "a" do |t| end`, "create_table \"a\", id: false do |t|\nt.bigint \"id\", null: false\nend", `a - primary_key "id"`},
		{"composite primary key", `create_table "a", primary_key: ["x", "y"] do |t| end`, `create_table "a", primary_key: ["x"] do |t| end`, `a + primary_key ["x"]` + "\n" + `a - primary_key ["x", "y"]`},
		{"table comment", users(""), `create_table "users", comment: "People" do |t| end`, `users ~ comment ->"People"`},
		{"index only", users(`t.index ["a"], name: "i"`), users(`t.index ["a"], name: "i", unique: true`), "users + index [\"a\"], name: \"i\", unique: true\nusers - index [\"a\"], name: \"i\""},
		{"index in or after the table", users(`t.index ["a"], name: "i"`), users("") + "\n" + `add_index "users", ["a"], name: "i"`, ""},
		{"foreign key only", users(""), users("") + "\n" + `add_foreign_key "users", "companies", on_delete: :cascade`, `users + foreign_key "companies", on_delete: :cascade`},
		{"check constraint", users(`t.check_constraint "a > 0", name: "c"`), users("") + "\n" + `add_check_constraint "users", "a > 0", name: "c", validate: false`, "users + check_constraint \"a > 0\", name: \"c\", validate: false\nusers - check_constraint \"a > 0\", name: \"c\""},
		{"join table", `create_join_table :posts, :tags do |t| end`, "create_join_table :posts, :tags do |t|\nt.index [:post_id]\nend", "posts_tags + index [:post_id]"},
		{"join table name", ``, `create_join_table :posts, :tags, table_name: :labels`, "+labels"},
		{"call without a column name", users(""), users("t.timestamps"), "users + timestamps "},
		{"table with a schema", `create_table "audit.users" do |t| end`, `create_table "public.users" do |t| end`, "+public.users\n-audit.users"},
		{"index of a view", ``, `add_index "views", ["a"]`, ""},
	})
}

func TestCompareSQL(t *testing.T) {
	table := func(body string) string { return "CREATE TABLE public.users (\n" + body + "\n);\n" }
	runDiffCases(t, "structure.sql", func(s string) string { return s }, []diffCase{
		{"tables", "CREATE TABLE public.carts (id bigint);", "CREATE TABLE public.invoices (id bigint);", "+invoices\n-carts"},
		{"columns", table("a text"), table("b character varying(255) NOT NULL"), "users +b character varying(255)\nusers -a text"},
		{
			"changed column",
			table("a numeric(10,2) DEFAULT 0"),
			table("a numeric(12, 2) DEFAULT 1.5 NOT NULL"),
			"users ~a default 0>1.5\nusers ~a null true>false\nusers ~a type numeric(10,2)>numeric(12, 2)",
		},
		{
			"formatting only",
			"CREATE TABLE a (x int);\n" + table("a numeric(10,2) DEFAULT 'x'::text NOT NULL,\n \"value\" timestamp(6) with time zone"),
			"-- comment; ;\n" + `create table public."users"("value" timestamp(6)  with time zone, a numeric(10, 2) not null /* ; */ default 'x' :: text);` + "\nCREATE TABLE a (x int);",
			"",
		},
		{"null default", table("a text DEFAULT NULL::character varying NULL"), table("a text"), ""},
		{"commas and keywords in defaults", table("a text DEFAULT 'x, b int NOT NULL; ''y'')'::text,\n b int"), table("a text DEFAULT 'x'::text,\n b int"), "users ~a default 'x, b int NOT NULL; ''y'')'::text>'x'::text"},
		{"escape string", table(`a text DEFAULT E'it\'s; ,' NOT NULL`), table("a text NOT NULL"), `users ~a default E'it\'s; ,'>-`},
		{"expression defaults", table("a boolean DEFAULT (1 IS NOT NULL) NOT NULL, b int[] DEFAULT ARRAY[1, 2]"), table("a boolean NOT NULL, b int[]"), "users ~a default (1 IS NOT NULL)>-\nusers ~b default ARRAY[1, 2]>-"},
		{"SET DEFAULT", table("id bigint NOT NULL"), table("id bigint NOT NULL") + "ALTER TABLE ONLY public.users ALTER COLUMN id SET DEFAULT nextval('public.users_id_seq'::regclass);", "users ~id default ->nextval('public.users_id_seq'::regclass)"},
		{"identity", table("id bigint NOT NULL"), table("id bigint NOT NULL") + "ALTER TABLE public.users ALTER COLUMN id ADD GENERATED BY DEFAULT AS IDENTITY (\n    START WITH 1\n);", "users ~id generated ->BY DEFAULT AS IDENTITY (START WITH 1)"},
		{"generated and collation", table(`a text COLLATE "C"`), table("a text GENERATED ALWAYS AS (upper(b)) STORED"), "users ~a collate \"C\">-\nusers ~a generated ->ALWAYS AS (upper(b)) STORED"},
		{"generated by default", table("a int"), table("a int GENERATED BY DEFAULT AS IDENTITY NOT NULL"), "users ~a generated ->BY DEFAULT AS IDENTITY\nusers ~a null true>false"},
		{"primary key", table("id bigint"), table("id bigint") + "ALTER TABLE ONLY public.users\n    ADD CONSTRAINT users_pkey PRIMARY KEY (id);", "users + primary_key CONSTRAINT users_pkey PRIMARY KEY (id)"},
		{"foreign key on one line without ONLY", table("a int"), table("a int") + "ALTER TABLE public.users ADD CONSTRAINT fk FOREIGN KEY (a) REFERENCES public.b(id);", "users + foreign_key CONSTRAINT fk FOREIGN KEY (a) REFERENCES public.b(id)"},
		{"inline constraints", table("a int"), table("a int CONSTRAINT fk REFERENCES b(id) ON DELETE SET NULL NOT NULL, CONSTRAINT c CHECK ((a > 0)), UNIQUE (a)"), "users ~a constraint ->CONSTRAINT fk REFERENCES b(id) ON DELETE SET NULL\nusers ~a null true>false\nusers + check_constraint CONSTRAINT c CHECK ((a > 0))\nusers + unique_constraint UNIQUE (a)"},
		{"not null constraint", table("a int, CONSTRAINT n NOT NULL a"), table("a int NOT NULL"), ""},
		{"invalid not null constraint", table("a int"), table("a int") + "ALTER TABLE public.users ADD CONSTRAINT n NOT NULL a NOT VALID;", "users + not_null_constraint CONSTRAINT n NOT NULL a NOT VALID"},
		{"column named exclude", table("exclude boolean"), table("exclude text"), "users ~exclude type boolean>text"},
		{"index", table("a int"), table("a int") + "CREATE UNIQUE INDEX i ON public.users USING btree (a) WHERE (a > 0);", "users + index CREATE UNIQUE INDEX i ON public.users USING btree (a) WHERE (a > 0)"},
		{"quoted names", `CREATE TABLE public."odd.name" ("a "" b" int);`, `CREATE TABLE public."odd.name" ("a "" b" text);`, `odd.name ~a " b type int>text`},
		{"comments", table("a int") + "COMMENT ON COLUMN public.users.a IS 'x';", table("a int") + "COMMENT ON TABLE public.users IS 'y';", "users ~a comment 'x'>-\nusers ~ comment ->'y'"},
		{"unlogged table", "CREATE UNLOGGED TABLE a (x int);", "CREATE TABLE a (x text);", "a ~x type int>text\na ~ unlogged true>-"},
		{
			"partitioned table",
			"CREATE TABLE logs (\n    at date\n)\nPARTITION BY RANGE (at);\nCREATE TABLE logs_1 (at date);\nCREATE TABLE z (a int);",
			"CREATE TABLE logs (\n    at date\n)\nPARTITION BY LIST (at)\nWITH (fillfactor='70');\nCREATE TABLE logs_1 (at date);\nCREATE TABLE z (a int);\nALTER TABLE ONLY logs ATTACH PARTITION logs_1 FOR VALUES IN ('2026-01-01');",
			"logs ~ partition BY RANGE (at)>BY LIST (at)\nlogs ~ with ->(fillfactor='70')\nlogs + partition logs_1 FOR VALUES IN ('2026-01-01')",
		},
		{"empty and compact tables", "CREATE TABLE a ();", "CREATE TABLE a (x int);", "a +x int"},
		{
			"statements in functions",
			table("a int") + "CREATE FUNCTION f() RETURNS void AS $_$ BEGIN; CREATE TABLE IF NOT EXISTS x (`a` int); END $_$;",
			"\\restrict it's\n" + table("a int") + "CREATE FUNCTION f() RETURNS void AS $$ CREATE TABLE y (a int); $$;\n\\unrestrict it's\n",
			"",
		},
		{"internal tables and views", "", "CREATE TABLE public.schema_migrations (version text);\nCREATE MATERIALIZED VIEW v AS SELECT 1;\nCREATE INDEX i ON v (a);\nALTER TABLE ONLY public.schema_migrations ADD CONSTRAINT p PRIMARY KEY (version);", ""},
		{"line endings", table("a text DEFAULT 'x\ny'"), strings.ReplaceAll(table("a text DEFAULT 'x\ny'"), "\n", "\r\n"), ""},
	})
}

func TestCompareNames(t *testing.T) {
	old := `CREATE TABLE public.users (a int); CREATE TABLE public.carts (a int); CREATE TABLE public.logs (a int);`
	current := `CREATE TABLE public.users (a text); CREATE TABLE audit.logs (a int); CREATE TABLE public.invoices (a int); CREATE TABLE public.logs (a text);`

	for names, want := range map[string]string{
		"users":                  "users ~a type int>text",
		"public.users,users":     "users ~a type int>text",
		"carts,invoices":         "+invoices\n-carts",
		"audit.logs":             "+audit.logs",
		"public.logs,invoices":   "+invoices\npublic.logs ~a type int>text",
		"users,carts,audit.logs": "+audit.logs\n-carts\nusers ~a type int>text",
	} {
		if got := summary(compareSources(t, "structure.sql", old, current, strings.Split(names, ",")...)); got != want {
			t.Errorf("%s: got:\n%s\nwant:\n%s", names, got, want)
		}
	}

	for name, want := range map[string]string{
		"logs": "ambiguous",
		"cart": "did you mean 'carts'?",
	} {
		_, err := Compare(mustParseStructure(t, "structure.sql", old), mustParseStructure(t, "structure.sql", current), []string{name})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error = %v, want %q", name, err, want)
		}
	}
}

func TestParseStructureErrors(t *testing.T) {
	for _, tc := range []struct{ name, filename, src, want string }{
		{"ruby syntax", "schema.rb", "create_table \"a\" do |t|\n  t.string \"b\",\nend\n", "Ruby syntax error"},
		{"mysql", "structure.sql", "DROP TABLE IF EXISTS `a`;\nCREATE TABLE `a` (\n  `b` varchar(9) DEFAULT 'it\\'s'\n);\n", "only PostgreSQL is supported"},
		{"sqlite", "structure.sql", `CREATE TABLE IF NOT EXISTS "a" ("id" integer PRIMARY KEY AUTOINCREMENT NOT NULL);`, "only PostgreSQL is supported"},
		{"truncated table", "structure.sql", "CREATE TABLE a (x int);\nCREATE TABLE b (\n  x int,\n", "line 2: parenthesis in the statement is not closed"},
		{"truncated string", "structure.sql", "\nCREATE TABLE a (x text DEFAULT 'b", "line 2: quoted text is not closed"},
		{"truncated comment", "structure.sql", "/* /* */ ", "comment is not closed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseStructure(tc.filename, []byte(tc.src)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestParseStructureWarnsAboutComputedNames(t *testing.T) {
	s := mustParseStructure(t, "schema.rb", "create_table name do |t| end\nadd_index name, [\"a\"]\ncreate_join_table a, :b\ncreate_table \"ok\" do |t| end\n")
	if len(s.Warnings) != 3 || s.Warnings[0].Line != 1 || !strings.HasPrefix(s.Warnings[0].Message, "create_table was skipped") {
		t.Errorf("Warnings = %+v", s.Warnings)
	}
	if len(s.tables) != 1 {
		t.Errorf("tables = %v", s.tables)
	}
}

// The structured readers must know every table that the plain listing shows.
func TestParseStructureMatchesParse(t *testing.T) {
	for _, name := range []string{"schema.rb", "structure.sql"} {
		path := filepath.Join("..", "..", "testdata", "db", name)
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		listed, err := ListTables(path)
		if err != nil {
			t.Fatal(err)
		}
		s := mustParseStructure(t, name, string(src))
		if got := s.names.ListTables(); strings.Join(got, ",") != strings.Join(listed, ",") {
			t.Errorf("%s: tables = %v, want %v", name, got, listed)
		}
		if diff := compareSources(t, name, string(src), string(src)); !diff.Empty() {
			t.Errorf("%s differs from itself: %s", name, summary(diff))
		}
	}
}

func TestParseStructureMatchesParseForUnloggedAndForeignTables(t *testing.T) {
	const src = "CREATE TABLE public.users (\n    id bigint\n);\n\nCREATE UNLOGGED TABLE public.caches (\n    id bigint\n);\n\nCREATE FOREIGN TABLE public.remotes (\n    id bigint\n)\nSERVER other;\n"
	path := filepath.Join(t.TempDir(), "structure.sql")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	listed, err := ListTables(path)
	if err != nil {
		t.Fatal(err)
	}
	structured := mustParseStructure(t, "structure.sql", src).names.ListTables()
	const want = "caches,users"
	if strings.Join(listed, ",") != want || strings.Join(structured, ",") != want {
		t.Errorf("ListTables = %v, ParseStructure = %v, want %s", listed, structured, want)
	}
}

func TestEmptyDiffJSONHasNoNulls(t *testing.T) {
	for _, diff := range []Diff{
		compareSources(t, "schema.rb", "", ""),
		compareSources(t, "schema.rb", `create_table "a", id: false`, `create_table "a", id: false, comment: "x"`),
		compareSources(t, "structure.sql", "", "CREATE TABLE a ();"),
	} {
		out, err := json.Marshal(diff)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.ReplaceAll(string(out), `"from":null`, ""); strings.Contains(got, "null") {
			t.Errorf("JSON contains null: %s", out)
		}
	}
}
