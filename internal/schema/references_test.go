package schema

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/pluralize"
)

// referenceLines renders relationships as short lines, such as "> posts(user_id) users(id) cascade". The marker is > for outgoing, < for incoming and = for a self-reference, with ~ if it is inferred.
func referenceLines(tables []TableReferences) string {
	markers := map[string]string{Outgoing: ">", Incoming: "<", Self: "="}
	var lines []string
	for _, table := range tables {
		for _, ref := range table.References {
			marker := markers[ref.Direction]
			if ref.Inferred {
				marker += "~"
			}
			line := fmt.Sprintf("%s %s(%s) %s(%s)", marker, ref.FromTable, strings.Join(ref.FromColumns, ","), ref.ToTable, strings.Join(ref.ToColumns, ","))
			for _, extra := range []string{ref.Name, ref.OnDelete} {
				if extra != "" {
					line += " " + extra
				}
			}
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func references(t *testing.T, filename, src string, plurals map[string]string, names ...string) (lines string, warnings []string) {
	t.Helper()
	tables, diagnostics, err := mustParseStructure(t, filename, src).References(names, pluralize.New(plurals))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range diagnostics {
		warnings = append(warnings, fmt.Sprintf("%d: %s", d.Line, d.Message))
	}
	return referenceLines(tables), warnings
}

type referenceCase struct {
	name, table, src, want string
}

func runReferenceCases(t *testing.T, filename string, cases []referenceCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, warnings := references(t, filename, tc.src, nil, tc.table)
			if got != tc.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tc.want)
			}
			if len(warnings) > 0 {
				t.Errorf("unexpected warnings: %v", warnings)
			}
		})
	}
}

func TestReferencesRuby(t *testing.T) {
	table := func(name, body string) string {
		return `create_table "` + name + `", force: :cascade do |t|` + "\n" + body + "\nend\n"
	}
	users := table("users", "")
	runReferenceCases(t, "schema.rb", []referenceCase{
		{"default column", "users", users + table("posts", `t.bigint "user_id"`) + `add_foreign_key "posts", "users"`, "< posts(user_id) users(id)"},
		{"custom columns", "users", users + table("posts", `t.string "mail"`) + `add_foreign_key "posts", "users", column: "mail", primary_key: "email", name: "fk", on_delete: :cascade, on_update: :cascade`, "< posts(mail) users(email) fk cascade"},
		{"symbols", "users", users + table("posts", `t.bigint "author_id"`) + `add_foreign_key :posts, :users, column: :author_id, primary_key: :uid, name: :fk, on_delete: nil`, "< posts(author_id) users(uid) fk"},
		{"composite", "items", table("items", "") + `add_foreign_key "items", "orders", column: ["shop_id", "order_id"], primary_key: [:shop_id, :id]`, "> items(shop_id,order_id) orders(shop_id,id)"},
		{"several lines and comments", "posts", table("posts", `t.bigint "user_id"`) + "# add_foreign_key \"posts\", \"tags\"\nadd_foreign_key \"posts\",\n  \"users\", # x\n  on_delete:\n    :nullify", "> posts(user_id) users(id) nullify"},
		{"schema names", "audit.logs", table("public.users", "") + table("audit.logs", `t.bigint "user_id"`) + `add_foreign_key "audit.logs", "public.users"`, "> audit.logs(user_id) public.users(id)"},
		{"self-reference", "users", table("users", `t.bigint "manager_id"`) + `add_foreign_key "users", "users", column: "manager_id"`, "= users(manager_id) users(id)"},
		{"inferred self-reference", "users", table("users", `t.bigint "user_id"`), "=~ users(user_id) users(id)"},
		{"two constraints", "users", users + table("posts", `t.bigint "a"`+"\n"+`t.bigint "b"`) + `add_foreign_key "posts", "users", column: "b"` + "\n" + `add_foreign_key "posts", "users", column: "a"`, "< posts(a) users(id)\n< posts(b) users(id)"},
		{"declared before inferred", "users", users + table("a", `t.bigint "user_id"`) + table("b", `t.bigint "user_id"`) + `add_foreign_key "b", "users"`, "< b(user_id) users(id)\n<~ a(user_id) users(id)"},
		{"declared wins", "posts", users + table("customers", "") + table("posts", `t.bigint "user_id"`) + `add_foreign_key "posts", "customers", column: "user_id"`, "> posts(user_id) customers(id)"},
		{"composite key to the same table", "items", table("orders", "") + table("items", `t.bigint "order_id"`) + `add_foreign_key "items", "orders", column: ["shop_id", "order_id"], primary_key: ["shop_id", "id"]`, "> items(shop_id,order_id) orders(shop_id,id)"},
		{"composite key to another table", "items", table("orders", "") + table("items", `t.bigint "order_id"`) + `add_foreign_key "items", "lots", column: ["shop_id", "order_id"], primary_key: ["shop_id", "id"]`, "> items(shop_id,order_id) lots(shop_id,id)\n>~ items(order_id) orders(id)"},
		{"integer types", "users", users + table("posts", `t.integer "user_id", limit: 2`), "<~ posts(user_id) users(id)"},
		{"different types", "sessions", table("sessions", "") + table("posts", `t.string "session_id"`) + table("hits", `t.bigint "session_id", array: true`), ""},
		{"uuid", "users", `create_table "users", id: :uuid do |t| end` + "\n" + table("a", `t.uuid "user_id"`) + table("b", `t.bigint "user_id"`), "<~ a(user_id) users(id)"},
		{"type in a hash", "users", `create_table "users", id: { type: :string, limit: 9 } do |t| end` + "\n" + table("a", `t.string "user_id", limit: 36`), "<~ a(user_id) users(id)"},
		{"no id column", "users", `create_table "users", id: false do |t| end` + "\n" + table("posts", `t.bigint "user_id"`), ""},
		{"polymorphic", "users", users + table("posts", `t.bigint "user_id"`+"\n"+`t.string "user_type"`), ""},
		{"declared on a polymorphic column", "users", users + table("posts", `t.bigint "user_id"`+"\n"+`t.string "user_type"`) + `add_foreign_key "posts", "users"`, "< posts(user_id) users(id)"},
		{"name must match in full", "users", users + table("posts", `t.bigint "billing_user_id"`), ""},
		{"irregular last part", "order_people", table("order_people", "") + table("notes", `t.bigint "order_person_id"`), "<~ notes(order_person_id) order_people(id)"},
		{"join table", "posts_tags", table("posts", "") + table("tags", "") + `create_join_table :tags, :posts`, ">~ posts_tags(post_id) posts(id)\n>~ posts_tags(tag_id) tags(id)"},
		{"join table with a constraint", "posts_tags", table("posts", "") + `create_join_table :posts, :tags` + "\n" + `add_foreign_key "posts_tags", "posts"`, "> posts_tags(post_id) posts(id)"},
		{"join table with an index", "caches", table("caches", "") + "create_join_table :caches, :tags do |t|\nt.index [:cache_id]\nend", "<~ caches_tags(cache_id) caches(id)"},
		{"join table with a column type", "tags", `create_table "tags", id: :uuid do |t| end` + "\n" + `create_join_table :posts, :tags, column_options: { type: :uuid }`, "<~ posts_tags(tag_id) tags(id)"},
		{"none", "users", users, ""},
	})
}

func TestReferencesRubyFindsOmittedColumn(t *testing.T) {
	for table, column := range map[string]string{
		"cases": "case_id", "movies": "movie_id", "purchases": "purchase_id", "statuses": "status_id", "people": "person_id",
		"order_people": "order_person_id", "companies": "company_id", "news": "news_id", "public.cases": "case_id", "cacti": "cactus_id", "Users": "User_id",
	} {
		src := fmt.Sprintf("create_table \"notes\" do |t|\nt.bigint \"x_id\"\nt.bigint %q\nend\nadd_foreign_key \"notes\", %q", column, table)
		got, warnings := references(t, "schema.rb", src, map[string]string{"cactus": "cacti"}, "notes")
		if want := fmt.Sprintf("> notes(%s) %s(id)", column, table); got != want || len(warnings) > 0 {
			t.Errorf("%s: got %q, warnings %v", table, got, warnings)
		}
	}
}

func TestReferencesRubyWarnings(t *testing.T) {
	src := `create_table "cacti" do |t| end
create_table "users" do |t| end
create_table "notes" do |t|
  t.bigint "cactus_id"
  t.bigint "user_id"
end
add_foreign_key "notes", "cacti"
add_foreign_key "notes", TABLE
add_foreign_key "notes", "users", column: COLUMN
add_foreign_key TABLE, "users"
add_foreign_key "notes"
`
	skipped := []string{
		"8: add_foreign_key was skipped because its referenced table is not a plain string",
		"9: add_foreign_key was skipped because its column is not a plain value",
		"10: add_foreign_key was skipped because its table name is not a plain string",
		"11: add_foreign_key was skipped because it has no referenced table",
	}
	got, warnings := references(t, "schema.rb", src, nil, "cacti", "notes")
	if want := "< notes() cacti(id)\n> notes() cacti(id)\n>~ notes(user_id) users(id)"; got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if len(warnings) != 5 || !slices.Equal(warnings[:4], skipped) || !strings.HasPrefix(warnings[4], "7: ") || !strings.Contains(warnings[4], "plurals in .rails-kit.yml") {
		t.Errorf("warnings = %q", warnings)
	}

	// The unknown column does not concern users.
	if _, warnings := references(t, "schema.rb", src, nil, "users"); !slices.Equal(warnings, skipped) {
		t.Errorf("warnings for users = %q", warnings)
	}
	// --diff compares these calls as text, so nothing is missing there.
	if s := mustParseStructure(t, "schema.rb", src); len(s.Warnings) != 1 {
		t.Errorf("Warnings = %+v", s.Warnings)
	}
}

func TestReferencesSQL(t *testing.T) {
	const users = "CREATE TABLE public.users (id bigint NOT NULL);\nALTER TABLE ONLY public.users ADD CONSTRAINT users_pkey PRIMARY KEY (id);\n"
	posts := func(constraint string) string {
		return users + "CREATE TABLE public.posts (a bigint);\nALTER TABLE ONLY public.posts\n    ADD CONSTRAINT fk FOREIGN KEY (a) REFERENCES public.users(id)" + constraint + ";"
	}
	runReferenceCases(t, "structure.sql", []referenceCase{
		{"cascade", "users", posts(" ON DELETE CASCADE"), "< posts(a) users(id) fk cascade"},
		{"set null", "users", posts(" MATCH FULL ON UPDATE CASCADE ON DELETE SET NULL (a) DEFERRABLE INITIALLY DEFERRED NOT ENFORCED"), "< posts(a) users(id) fk nullify"},
		{"set default", "users", posts(" ON DELETE SET DEFAULT NOT VALID"), "< posts(a) users(id) fk set_default"},
		{"restrict", "users", posts(" ON DELETE RESTRICT"), "< posts(a) users(id) fk restrict"},
		{"no action", "users", posts(" ON UPDATE CASCADE ON DELETE NO ACTION"), "< posts(a) users(id) fk"},
		{"one line", "users", users + "CREATE TABLE posts (a bigint); ALTER TABLE IF EXISTS posts ADD FOREIGN KEY (a) REFERENCES users (id);", "< posts(a) users(id)"},
		{"inline without columns", "users", users + "CREATE TABLE posts (a bigint CONSTRAINT fk REFERENCES users ON DELETE SET NULL NOT NULL, b bigint, FOREIGN KEY (b) REFERENCES users);", "< posts(a) users(id) fk nullify\n< posts(b) users(id)"},
		{"inline primary keys", "posts", "CREATE TABLE posts (a int REFERENCES x, b int REFERENCES y, c int REFERENCES z);\nCREATE TABLE x (k int PRIMARY KEY);\nCREATE TABLE y (k int, PRIMARY KEY (k));\nCREATE TABLE z (k int);", "> posts(a) x(k)\n> posts(b) y(k)\n> posts(c) z()"},
		{"composite", "items", "CREATE TABLE orders (shop int, id int, PRIMARY KEY (shop, id) INCLUDE (x));\nCREATE TABLE items (a int, b int, CONSTRAINT fk FOREIGN KEY (a, b) REFERENCES orders);", "> items(a,b) orders(shop,id) fk"},
		{"temporal", "items", "CREATE TABLE orders (id int, at daterange, PRIMARY KEY (id, at WITHOUT OVERLAPS));\nCREATE TABLE items (a int, period daterange, FOREIGN KEY (a, PERIOD period) REFERENCES orders, FOREIGN KEY (period) REFERENCES orders(id, PERIOD at));", "> items(a,period) orders(id,at)\n> items(period) orders(id,at)"},
		{"quoted names", `odd.na"me x`, `CREATE TABLE public."odd.na""me x" ("a, ""b)" bigint); ALTER TABLE ONLY public."odd.na""me x" ADD CONSTRAINT "f k" FOREIGN KEY ("a, ""b)") REFERENCES audit."User s"("I d");`, `> odd.na"me x(a, "b)) audit.User s(I d) f k`},
		{"same name in two schemas", "audit.users", users + "CREATE TABLE audit.users (id bigint); CREATE TABLE audit.logs (user_id bigint, x bigint REFERENCES audit.users(id)); CREATE TABLE public.logs (user_id bigint); CREATE TABLE other.hits (user_id bigint);", "< audit.logs(x) audit.users(id)\n<~ audit.logs(user_id) audit.users(id)"},
		{"unique name in another schema", "users", users + "CREATE TABLE audit.logs (user_id bigint);", "<~ logs(user_id) users(id)"},
		{"unlogged table", "users", users + "CREATE UNLOGGED TABLE public.caches (user_id integer);", "<~ caches(user_id) users(id)"},
		{"types", "users", users + "CREATE TABLE a (user_id text); CREATE TABLE b (user_id bigint[]); CREATE TABLE c (user_id int4);", "<~ c(user_id) users(id)"},
		{"type limits", "tags", "CREATE TABLE tags (id character varying); CREATE TABLE a (tag_id character varying(9));", "<~ a(tag_id) tags(id)"},
		{
			"partitions", "users",
			users + "CREATE TABLE logs (user_id bigint, at date)\nPARTITION BY RANGE (at);\nCREATE TABLE logs_1 (user_id bigint, at date);\nCREATE TABLE logs_2 PARTITION OF logs FOR VALUES FROM (1) TO (2);\nALTER TABLE ONLY logs ATTACH PARTITION logs_1 FOR VALUES FROM (0) TO (1);\nALTER TABLE logs ADD CONSTRAINT fk FOREIGN KEY (user_id) REFERENCES users(id);",
			"< logs(user_id) users(id) fk",
		},
		{
			"semicolons in text", "users",
			users + "CREATE FUNCTION f() RETURNS void AS $$ ALTER TABLE x ADD FOREIGN KEY (a) REFERENCES users(id); $$;\nCREATE TABLE posts (b text DEFAULT 'x; REFERENCES users', a bigint REFERENCES users);",
			"< posts(a) users(id)",
		},
		{"internal tables", "users", users + "CREATE TABLE schema_migrations (user_id bigint REFERENCES users);", ""},
	})
}

func TestReferencesSameInBothFormats(t *testing.T) {
	ruby := `create_table "companies", force: :cascade do |t| end
create_table "users", force: :cascade do |t|
  t.bigint "company_id"
  t.bigint "manager_id"
  t.bigint "user_id"
end
create_table "logins", force: :cascade do |t|
  t.integer "user_id", null: false
end
add_foreign_key "users", "companies", on_delete: :nullify
add_foreign_key "users", "users", column: "manager_id", name: "fk_manager"
`
	sql := `CREATE TABLE public.companies (id bigint NOT NULL);
CREATE TABLE public.logins (id bigint NOT NULL, user_id integer NOT NULL);
CREATE TABLE public.users (id bigint NOT NULL, company_id bigint, manager_id bigint, user_id bigint);
ALTER TABLE ONLY public.users
    ADD CONSTRAINT fk_manager FOREIGN KEY (manager_id) REFERENCES public.users(id);
ALTER TABLE ONLY public.users
    ADD CONSTRAINT fk_rails_0123456789 FOREIGN KEY (company_id) REFERENCES public.companies(id) ON DELETE SET NULL;
`
	want := "> users(company_id) companies(id) nullify\n= users(manager_id) users(id) fk_manager\n=~ users(user_id) users(id)\n<~ logins(user_id) users(id)\n< users(company_id) companies(id) nullify"
	fromRuby, _ := references(t, "schema.rb", ruby, nil, "users", "companies")
	fromSQL, _ := references(t, "structure.sql", sql, nil, "users", "companies")
	if fromRuby != want {
		t.Errorf("schema.rb:\n%s\nwant:\n%s", fromRuby, want)
	}
	if got := strings.ReplaceAll(fromSQL, " fk_rails_0123456789", ""); got != want {
		t.Errorf("structure.sql:\n%s\nwant:\n%s", got, want)
	}
}

func TestReferencesConfiguredPlural(t *testing.T) {
	src := "CREATE TABLE cacti (id bigint); CREATE TABLE notes (cactus_id bigint, green_cactus_id bigint); CREATE TABLE green_cacti (id bigint);"
	if got, _ := references(t, "structure.sql", src, nil, "notes"); got != "" {
		t.Errorf("unknown plural: %s", got)
	}
	if got, _ := references(t, "structure.sql", src, map[string]string{"cactus": "cacti"}, "notes"); got != ">~ notes(cactus_id) cacti(id)\n>~ notes(green_cactus_id) green_cacti(id)" {
		t.Errorf("configured plural: %s", got)
	}
}

// The first form is what Active Support 8.1 returns. It names the columns of join tables.
func TestSingularForms(t *testing.T) {
	for table, want := range map[string]string{
		"users": "user", "cases": "case", "movies": "movie", "purchases": "purchase", "statuses": "status", "order_people": "order_person",
		"warehouses": "warehouse", "heroes": "hero", "shoes": "shoe", "buses": "bus", "addresses": "address", "boxes": "box",
		"branches": "branch", "categories": "category", "databases": "database", "quizzes": "quiz",
	} {
		if got := singularForms(table, pluralize.Default())[0]; got != want {
			t.Errorf("%s: %s, want %s", table, got, want)
		}
	}
}
