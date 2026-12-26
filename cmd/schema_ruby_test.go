package cmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/testutil"
)

func TestRubySchemaDiscovery(t *testing.T) {
	const users = `  create_table 'users' do |t|
    t.string :email # end
  end
`
	const posts = `  create_table(
    :posts, force: :cascade
  ) do |t|
    t.bigint "user_id"
  end
`
	const join = `  create_join_table "users", :posts,
    table_name: 'memberships' do |t|
  end
`
	const index = `  add_index(
    'users', [:email],
    unique: true
  ) # original
`
	const key = `  add_foreign_key :posts,
    "users", column: :user_id
`
	const current = users + posts + join + index + key
	old := strings.NewReplacer("'users'", `"users"`, ":posts", `"posts"`, "'memberships'", ":memberships").Replace(current)
	root := writeDiffApp(t, "custom.rb", old, current)
	testutil.WriteFile(t, filepath.Join(root, ".rails-kit.yml"), "schema_path: db/custom.rb\n")
	testutil.WriteFile(t, filepath.Join(root, "app/models/user.rb"), "class User < ApplicationRecord\nend\n")
	if got := mustRunSchema(t, root, "--diff", "main"); got != "No schema changes against main.\n" {
		t.Error(got)
	}
	for table, direction := range map[string]string{"users": "Incoming:", "posts": "Outgoing:"} {
		got := mustRunSchema(t, root, table, "--references")
		if !strings.Contains(got, direction+"\n    posts(user_id) -> users(id)\n") {
			t.Error(got)
		}
	}
	if got := mustRunSchema(t, root); got != "memberships\nposts\nusers\n" {
		t.Errorf("list = %q", got)
	}
	if _, _, code := runSchema(t, root, "posts_users"); code == 0 {
		t.Errorf("unexpected lookup status %d", code)
	}
	for name, want := range map[string]string{"users": users + "\n" + index, "posts": posts + "\n" + key, "memberships": join} {
		if got := mustRunSchema(t, root, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
		var data schemaJSON
		unwrapJSONEnvelope(t, mustRunSchema(t, root, name, "--json"), "schema", &data)
		if len(data.Tables) != 1 || data.Tables[0] != (schemaTableJSON{Name: name, Definition: want}) {
			t.Errorf("JSON = %+v", data)
		}
	}
	out, stderr, code := runContext(t, root, "User", "--only", "schema")
	if code != 0 || !strings.Contains(out, "create_table 'users'") || !strings.Contains(out, "add_index(") {
		t.Errorf("context = %s %s", out, stderr)
	}
	out, stderr, code = runContext(t, root, "User", "--only", "schema", "--json")
	if code != 0 {
		t.Fatal(stderr)
	}
	if got := contextData(t, out).Schema; got == nil || got.Table != "users" || got.Definition != users+"\n"+index {
		t.Errorf("context schema = %+v", got)
	}
}
