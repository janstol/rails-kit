package cmd

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/prism"
	"github.com/janstol/rails-kit/internal/source"
)

const declarationsModel = `class Post < ApplicationRecord
  TABLE = self.table_name = "archived_posts"
  belongs_to :user
  validates :name, presence: true, uniqueness: false, length: false
  validate :check_name, :check_title
  def self.foo; end
  class << self
    private :foo
  end
  private_class_method def self.bar; end
end
`

func declarationsRoot(t *testing.T, archivedColumns string) string {
	t.Helper()
	return writeContextRoot(t, map[string]string{
		"app/models/post.rb": declarationsModel,
		"app/models/user.rb": "class User < ApplicationRecord\nend\n",
		"db/schema.rb":       "create_table \"posts\" do |t|\n  t.bigint \"user_id\"\nend\ncreate_table \"archived_posts\" do |t|\n  t.string \"old_title\"\n" + archivedColumns + "end\n",
	})
}

func startLines(locations []source.Location) []int {
	var lines []int
	for _, l := range locations {
		lines = append(lines, l.StartLine)
	}
	return lines
}

func TestModelDeclarations(t *testing.T) {
	t.Cleanup(func() { // the command keeps its flags between tests
		f := modelCmd.Flags().Lookup("locations")
		if err := f.Value.Set(f.DefValue); err != nil {
			t.Fatal(err)
		}
		f.Changed = false
	})
	root := declarationsRoot(t, "")
	out, stderr, code := runTopLevelForTest(t, []string{"model", "post", "--locations", "--root", root, "--color", "never"})
	for _, want := range []string{"archived_posts", "validates :name, presence (line 4)\n", "validate :check_name (custom) (line 5)\n  validate :check_title (custom) (line 5)\n", "foo (line 6)\n", "bar (line 10)\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if code != 0 || stderr != "" {
		t.Errorf("%d %s", code, stderr)
	}

	out, stderr, code = runTopLevelForTest(t, []string{"model", "post", "--locations", "--root", root, "--json"})
	if code != 0 || stderr != "" {
		t.Fatalf("%d %s", code, stderr)
	}
	var data struct {
		TableName   string          `json:"table_name"`
		Validations []string        `json:"validations"`
		Methods     []string        `json:"methods"`
		Locations   model.Locations `json:"locations"`
	}
	unwrapJSONEnvelope(t, out, "model", &data)
	if data.TableName != "archived_posts" ||
		!slices.Equal(data.Validations, []string{"validates :name, presence", "validate :check_name (custom)", "validate :check_title (custom)"}) ||
		!slices.Equal(startLines(data.Locations.Valids), []int{4, 5, 5}) ||
		len(data.Methods) != 2 || !strings.Contains(data.Methods[0], "foo") || !strings.Contains(data.Methods[1], "bar") ||
		!slices.Equal(startLines(data.Locations.Methods), []int{6, 10}) {
		t.Errorf("data = %+v", data)
	}
}

func TestContextAssignedTableName(t *testing.T) {
	root := declarationsRoot(t, "")
	out, stderr, code := runContext(t, root, "post", "--only", "schema")
	if code != 0 || stderr != "" || !strings.Contains(out, "archived_posts") || !strings.Contains(out, "old_title") || strings.Contains(out, "user_id") {
		t.Errorf("%d %s %s", code, stderr, out)
	}
	out, stderr, code = runContext(t, root, "post", "--only", "schema", "--json")
	schema := contextData(t, out).Schema
	if code != 0 || stderr != "" || schema == nil || schema.Table != "archived_posts" || schema.Source != "declared" || schema.Inferred || !strings.Contains(schema.Definition, "old_title") {
		t.Errorf("%d %s %s", code, stderr, out)
	}
}

func TestDoctorAssignedTableName(t *testing.T) {
	root := declarationsRoot(t, "")
	out, stderr, code := runTopLevelForTest(t, []string{"doctor", "--models", "Post", "--root", root, "--color", "never"})
	if code != 1 || stderr == "" || !strings.Contains(out, "[error] missing_foreign_key  app/models/post.rb:3  Post belongs_to :user\n  archived_posts has no column user_id") {
		t.Errorf("%d %s %s", code, stderr, out)
	}
	out, stderr, code = runTopLevelForTest(t, []string{"doctor", "--models", "Post", "--root", root, "--json"})
	if code != 1 {
		t.Errorf("exit %d", code)
	}
	assertJSONErrorEnvelope(t, "", stderr, code, "doctor", codeCheckFailed)
	r := doctorReport(t, out)
	if r.OK || r.Models == nil || len(r.Models.Findings) != 1 {
		t.Fatal(out)
	}
	if f := r.Models.Findings[0]; f.Code != "missing_foreign_key" || f.Location.StartLine != 3 {
		t.Errorf("finding = %+v", f)
	}

	root = declarationsRoot(t, "  t.bigint \"user_id\"\n")
	out, stderr, code = runTopLevelForTest(t, []string{"doctor", "--models", "Post", "--root", root, "--json"})
	if r := doctorReport(t, out); code != 0 || stderr != "" || !r.OK || len(r.Models.Findings) != 0 {
		t.Errorf("%d %s %s", code, stderr, out)
	}
}

func TestSkeletonPrivateClassMethods(t *testing.T) {
	root := declarationsRoot(t, "")
	out, stderr, code := runTopLevelForTest(t, []string{"skeleton", "post", "--root", root, "--json"})
	if code != 0 || stderr != "" {
		t.Fatalf("%d %s", code, stderr)
	}
	var data struct {
		Files []prism.File `json:"files"`
	}
	unwrapJSONEnvelope(t, out, "skeleton", &data)
	if len(data.Files) != 1 {
		t.Fatal(out)
	}
	class := data.Files[0].Classes[0]
	if len(class.Methods) != 2 {
		t.Fatalf("methods = %+v", class.Methods)
	}
	for i, name := range []string{"foo", "bar"} {
		if m := class.Methods[i]; m.Name != name || m.Visibility != "private" || !m.Singleton {
			t.Errorf("method = %+v", m)
		}
	}
	for _, call := range class.Calls {
		if call.Name == "private_class_method" {
			t.Errorf("inline definition is also a call: %+v", call)
		}
	}
	out, _, code = runTopLevelForTest(t, []string{"skeleton", "post", "--root", root, "--color", "never"})
	if code != 0 || strings.Contains(out, "private_class_method") || strings.Count(out, "self.foo") != 1 || strings.Count(out, "self.bar") != 1 {
		t.Errorf("%d %s", code, out)
	}
}

func TestReadersInlineClassMethods(t *testing.T) {
	const body = "  private_class_method def self.build; end\n  def self.make; end\n  def show; end\n  class << self\n    private :make\n  end\nend\n"
	root := writeContextRoot(t, map[string]string{
		"app/services/sync.rb":                 "class Sync\n" + body,
		"app/controllers/orders_controller.rb": "class OrdersController < ApplicationController\n" + body,
		"app/datagrids/orders_grid.rb":         "class OrdersGrid\n" + body,
	})
	for _, tt := range []struct {
		command, name, field string
		want                 int
	}{
		{"services", "sync", "methods", 3},
		{"controllers", "orders", "actions", 1},
		{"datagrids", "orders_grid", "methods", 3},
	} {
		out, stderr, code := runTopLevelForTest(t, []string{tt.command, tt.name, "--root", root, "--json"})
		if code != 0 {
			t.Fatalf("%s: %d %s", tt.command, code, stderr)
		}
		var data map[string]json.RawMessage
		unwrapJSONEnvelope(t, out, tt.command, &data)
		var entries []any
		if err := json.Unmarshal(data[tt.field], &entries); err != nil || len(entries) != tt.want {
			t.Errorf("%s: %s = %s, want %d", tt.command, tt.field, data[tt.field], tt.want)
		}
		if data["macros"] != nil && string(data["macros"]) != "[]" {
			t.Errorf("%s: macros = %s", tt.command, data["macros"])
		}
	}
}
