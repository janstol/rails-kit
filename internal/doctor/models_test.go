package doctor_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/doctor"
	"github.com/janstol/rails-kit/internal/testutil"
)

const ordersSchema = `ActiveRecord::Schema[8.0].define(version: 1) do
  create_table "orders", force: :cascade do |t|
    t.bigint "account_id"
    t.bigint "shop_id", null: false
    t.bigint "subject_id"
    t.string "subject_type"
    t.integer "status", default: 0, null: false
  end
  create_table "admin_reports", force: :cascade do |t|
    t.string "name"
  end
  create_table "people", force: :cascade do |t|
    t.string "name"
  end
end
`

// inspectModels writes the files to a new project and inspects the named model files, or all.
func inspectModels(t *testing.T, files map[string]string, names ...string) doctor.Report {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		testutil.WriteFile(t, filepath.Join(root, filepath.FromSlash(name)), content)
	}
	cfg, paths, err := config.LoadWithPaths(root)
	if err != nil {
		t.Fatal(err)
	}
	report, d := doctor.Inspect(root, cfg, paths)
	if d.SchemaPath != "" { // the models have to use the structure that was parsed once
		if err := os.Remove(d.SchemaPath); err != nil {
			t.Fatal(err)
		}
	}
	var selected []string
	for _, name := range names {
		selected = append(selected, filepath.Join(root, "app/models", name+".rb"))
	}
	if _, err := report.InspectModels(cfg, d, selected); err != nil {
		t.Fatal(err)
	}
	m := report.Models
	if m.Selected != m.Checked+m.Skipped+m.Unresolved {
		t.Errorf("counts don't add up: %+v", m)
	}
	hasError := slices.ContainsFunc(m.Findings, func(f doctor.Finding) bool { return f.Severity == doctor.SeverityError })
	if report.OK == hasError {
		t.Errorf("ok = %t with findings %+v", report.OK, m.Findings)
	}
	return report
}

// brief renders findings as "severity code line column".
func brief(findings []doctor.Finding) []string {
	lines := []string{}
	for _, f := range findings {
		lines = append(lines, strings.TrimSpace(fmt.Sprintf("%s %s %d %s", f.Severity, f.Code, f.Location.StartLine, f.Column)))
	}
	return lines
}

func TestModelDeclarations(t *testing.T) {
	tests := []struct {
		name     string
		body     string // of class Order
		want     []string
		declared int // declarations compared with the schema
	}{
		{"present without a constraint", "belongs_to :account", nil, 1},
		{"missing", "belongs_to :user", []string{"error missing_foreign_key 2 user_id"}, 1},
		{"override present", "belongs_to :user, foreign_key: :account_id", nil, 1},
		{"override missing", "belongs_to :account, foreign_key: 'owner_id'", []string{"error missing_foreign_key 2 owner_id"}, 1},
		{"nil override", "belongs_to :account, foreign_key: nil", nil, 1},
		{"composite", "belongs_to :user, foreign_key: [:shop_id, :user_no]", []string{"error missing_foreign_key 2 user_no"}, 1},
		{"string name", "belongs_to 'user'", []string{"error missing_foreign_key 2 user_id"}, 1},
		{"two on one line", "belongs_to :account; belongs_to :user", []string{"error missing_foreign_key 2 user_id"}, 2},
		{"declared again", "belongs_to :user\nbelongs_to :user, foreign_key: :account_id", nil, 1},
		{"computed key", "belongs_to :user, foreign_key: KEY", []string{"unresolved unresolved_declaration 2"}, 0},
		{"unsupported key", "belongs_to :user, foreign_key: 1", []string{"unresolved unresolved_declaration 2"}, 0},
		{"double splat", "belongs_to :user, **opts", []string{"unresolved unresolved_declaration 2"}, 0},
		{"query constraints", "belongs_to :user, query_constraints: [:shop_id, :user_id]", []string{"unresolved unresolved_declaration 2"}, 0},
		{"computed name", "belongs_to name", []string{"unresolved unresolved_declaration 2"}, 0},
		{"with_options", "with_options foreign_key: :account_id do\nbelongs_to :user\nend", []string{"unresolved unresolved_declaration 3"}, 0},
		{"with_options and a variable", "with_options foreign_key: :account_id do |a|\na.belongs_to :user\nend", []string{"unresolved unresolved_declaration 3"}, 0},
		{"condition", "belongs_to :user if LEGACY", []string{"unresolved unresolved_declaration 2"}, 0},
		{"method", "def self.link\nbelongs_to :user\nend", nil, 0},
		{"deferred calls cannot replace a declaration", "belongs_to :user\ndefine_method(:go) { belongs_to(:user) }\nbefore_save Proc.new { belongs_to :user }", []string{"error missing_foreign_key 2 user_id"}, 1},
		{"another class", "Other.belongs_to :user", nil, 0},
		{"has_many", "has_many :users, foreign_key: :nothing", nil, 0},
		{"nested class", "class Line < ApplicationRecord\nbelongs_to :user\nenum :kind, [:a]\nend\nbelongs_to :account", nil, 1},
		{"class_eval", "end\nOrder.class_eval do\nbelongs_to :user", []string{"error missing_foreign_key 4 user_id"}, 1},

		{"optional and nullable", "belongs_to :account, optional: true", nil, 1},
		{"optional and not null", "belongs_to :shop, optional: true", []string{"warning optional_not_null 2 shop_id"}, 1},
		{"required and not null", "belongs_to :shop, optional: false", nil, 1},
		{"computed optional", "belongs_to :shop, optional: flag", []string{"unresolved unresolved_declaration 2 shop_id"}, 1},
		{"optional composite with a nullable part", "belongs_to :account, foreign_key: [:shop_id, :account_id], optional: true", nil, 1},

		{"polymorphic", "belongs_to :subject, polymorphic: true", nil, 1},
		{"polymorphic without a type", "belongs_to :account, polymorphic: true", []string{"error missing_foreign_type 2 account_type"}, 1},
		{"polymorphic with foreign_type", "belongs_to :account, polymorphic: true, foreign_type: :subject_type", nil, 1},
		{"polymorphic with a computed type", "belongs_to :account, polymorphic: true, foreign_type: TYPE", []string{"unresolved unresolved_declaration 2"}, 0},

		{"enum", "enum :status, { open: 0 }", nil, 1},
		{"enum missing", "enum :state, { open: 0 }", []string{"warning missing_enum_column 2 state"}, 1},
		{"enum hash form", "enum status: [:open], state: [:new], _prefix: true", []string{"warning missing_enum_column 2 state"}, 2},
		{"enum over lines", "enum(\n:state,\n[:a]\n)", []string{"warning missing_enum_column 2 state"}, 1},
		{"enum with a non-word name", "enum :'status-code', [:a]", []string{"warning missing_enum_column 2 status-code"}, 1},
		{"virtual enum", "attribute :state, :integer\nenum :state, [:a]", []string{"unresolved virtual_attribute 3 state"}, 0},
		{"computed enum", "enum NAME => [:a]", []string{"unresolved unresolved_declaration 2"}, 0},
		{"aliased key", "alias_attribute :user_id, :account_id\nbelongs_to :user", []string{"unresolved virtual_attribute 3 user_id"}, 0},

		{"unknown concern", "include Vendor::Thing\nbelongs_to :user", []string{"warning missing_foreign_key 3 user_id"}, 1},
		{"declared table", "self.table_name = 'people'\nbelongs_to :user", []string{"error missing_foreign_key 3 user_id"}, 1},
		{"declared table outside the schema", "self.table_name = 'legacy'\nbelongs_to :user", []string{"unresolved unresolved_table 1"}, 0},
		{"computed table", "self.table_name = NAME\nbelongs_to :user", []string{"unresolved unresolved_table 1"}, 0},
		{"conditional table", "self.table_name = 'people' if LEGACY\nbelongs_to :user", []string{"unresolved unresolved_table 1"}, 0},
		{"table prefix", "self.table_name_prefix = 'x_'\nbelongs_to :user", []string{"warning missing_foreign_key 3 user_id"}, 1},
		{"another database", "establish_connection :other\nbelongs_to :user", []string{"unresolved unresolved_table 1"}, 0},
		{"syntax error", "belongs_to :user\nbelongs_to :", []string{"unresolved syntax_error 3"}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := inspectModels(t, map[string]string{
				"db/schema.rb":        ordersSchema,
				"app/models/order.rb": "class Order < ApplicationRecord\n" + tt.body + "\nend\n",
			})
			got := brief(r.Models.Findings)
			if tt.name == "syntax error" { // Prism decides on the exact line
				got = []string{strings.Join(strings.Fields(got[0])[:2], " ")}
				tt.want = []string{"unresolved syntax_error"}
			}
			if !slices.Equal(got, tt.want) || r.Models.Declarations != tt.declared {
				t.Errorf("got %q and %d declarations, want %q and %d\n%+v", got, r.Models.Declarations, tt.want, tt.declared, r.Models.Findings)
			}
		})
	}
}

func TestModelTables(t *testing.T) {
	const parent = "class Order < ApplicationRecord\nend\n"
	tests := []struct {
		name   string
		models map[string]string
		want   []string
	}{
		{"namespaced", map[string]string{"admin/report": "class Admin::Report < ApplicationRecord\nbelongs_to :user\nend"}, []string{"warning missing_foreign_key 2 user_id"}},
		{"namespace collision", map[string]string{"admin/order": "class Admin::Order < ApplicationRecord\nbelongs_to :user\nend"}, []string{"warning missing_foreign_key 2 user_id"}},
		{"two candidates", map[string]string{"admin/thing": "class Admin::Thing < ApplicationRecord\nbelongs_to :user\nend"}, []string{"unresolved unresolved_table 1"}},
		{"custom plural", map[string]string{"persona": "class Persona < ApplicationRecord\nbelongs_to :user\nend"}, []string{"error missing_foreign_key 2 user_id"}},
		{"single-table inheritance", map[string]string{"order": parent, "rush": "class Rush < Order\nbelongs_to :user\nbelongs_to :account\nend"}, []string{"warning missing_foreign_key 2 user_id"}},
		{"single-table inheritance with its own name in the schema", map[string]string{"order": parent, "thing": "class Thing < Order\nbelongs_to :user\nend"}, []string{"unresolved unresolved_table 1"}},
		{"abstract parent", map[string]string{"base": "class Base < ApplicationRecord\nself.abstract_class = true\nbelongs_to :nothing\nend", "order": "class Order < Base\nbelongs_to :user\nend"}, []string{"error missing_foreign_key 2 user_id"}},
		{"abstract parent in another database", map[string]string{"base": "class Base < ApplicationRecord\nself.abstract_class = true\nconnects_to database: { writing: :x }\nend", "order": "class Order < Base\nbelongs_to :user\nend"}, []string{"unresolved unresolved_table 1"}},
		{"application record with a replica", map[string]string{"application_record": "class ApplicationRecord < ActiveRecord::Base\nprimary_abstract_class\nconnects_to database: { writing: :primary }\nend", "order": "class Order < ApplicationRecord\nbelongs_to :user\nend"}, []string{"error missing_foreign_key 2 user_id"}},
		{"parent from a gem", map[string]string{"order": "class Order < Vendor::Base\nbelongs_to :user\nend"}, []string{"unresolved unclassified_model 1"}},
		{"assigned class", map[string]string{"order": "Order = Class.new(ApplicationRecord) do\nbelongs_to :user\nend"}, []string{"unresolved unclassified_model 1"}},
		{"reopened class", map[string]string{"order": "class Order\nbelongs_to :user\nend"}, []string{"unresolved unclassified_model 1"}},
		{"other files", map[string]string{"plain": "class Plain\nend", "mod": "module Mod\nend", "point": "class Point < Struct.new(:x)\nend"}, nil},
		{"concern sets the table", map[string]string{"concerns/tabled": "module Tabled\nextend ActiveSupport::Concern\nincluded do\nself.table_name = 'people'\nend\nend", "order": "class Order < ApplicationRecord\ninclude Tabled\nbelongs_to :user\nend"}, []string{"unresolved unresolved_table 1"}},
		{"concern defines the attribute", map[string]string{"concerns/owned": "module Owned\ndef user_id = 1\nend", "order": "class Order < ApplicationRecord\ninclude Owned\nbelongs_to :user\nend"}, []string{"unresolved virtual_attribute 3 user_id"}},
	}
	schema := strings.TrimSuffix(ordersSchema, "end\n") + "  create_table \"things\" do |t|\n    t.string \"name\"\n  end\n  create_table \"admin_things\" do |t|\n    t.string \"name\"\n  end\nend\n"
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{"db/schema.rb": schema, ".rails-kit.yml": "plurals:\n  persona: people\n"}
			for name, content := range tt.models {
				files["app/models/"+name+".rb"] = content + "\n"
			}
			r := inspectModels(t, files)
			if got := brief(r.Models.Findings); !slices.Equal(got, tt.want) {
				t.Errorf("got %q, want %q\n%+v", got, tt.want, r.Models.Findings)
			}
		})
	}
}

func TestModelSchemas(t *testing.T) {
	const table = "    t.string \"name\"\n"
	ruby := func(body string) string { return "create_table \"orders\" do |t|\n" + body + "end\n" }
	tests := []struct{ name, file, schema, want string }{
		{"dynamic column", "schema.rb", ruby(table + "t.bigint NAME\n"), "unresolved incomplete_table 2 user_id"},
		{"references", "schema.rb", ruby("t.references \"user\"\n"), "unresolved incomplete_table 2 user_id"},
		{"dynamic table", "schema.rb", "create_table NAME do |t|\nend\n", "unresolved unresolved_table 1"},
		{"sql", "structure.sql", "CREATE TABLE public.orders (\n    id bigint NOT NULL\n);\n", "error missing_foreign_key 2 user_id"},
		{"sql not null", "structure.sql", "CREATE TABLE public.orders (\n    user_id bigint NOT NULL\n);\n", "warning optional_not_null 2 user_id"},
		{"sql inherits", "structure.sql", "CREATE TABLE public.orders (\n    id bigint\n)\nINHERITS (public.base);\n", "unresolved incomplete_table 2 user_id"},
		{"sql in two schemas", "structure.sql", "CREATE TABLE public.orders (\n    id bigint\n);\nCREATE TABLE audit.orders (\n    id bigint\n);\n", "unresolved unresolved_table 1"},
		{"sql in another schema", "structure.sql", "CREATE TABLE audit.orders (\n    id bigint\n);\n", "warning missing_foreign_key 2 user_id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := inspectModels(t, map[string]string{
				"db/" + tt.file:       tt.schema,
				"app/models/order.rb": "class Order < ApplicationRecord\nbelongs_to :user, optional: true\nend\n",
			})
			if got := brief(r.Models.Findings); !slices.Equal(got, []string{tt.want}) {
				t.Errorf("got %q, want %q\n%+v", got, tt.want, r.Models.Findings)
			}
			for _, f := range r.Models.Findings {
				if f.Declaration != "" && f.SchemaPath != "db/"+tt.file {
					t.Errorf("schema path = %q", f.SchemaPath)
				}
			}
		})
	}
}

func TestModelsWithoutSchema(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"missing": {},
		"broken":  {"db/schema.rb": "create_table ("},
	} {
		t.Run(name, func(t *testing.T) {
			for _, model := range []string{"order", "user"} {
				files["app/models/"+model+".rb"] = "class X < ApplicationRecord\nbelongs_to :nothing\nend\n"
			}
			root := t.TempDir()
			for file, content := range files {
				testutil.WriteFile(t, filepath.Join(root, file), content)
			}
			cfg, paths, err := config.LoadWithPaths(root)
			if err != nil {
				t.Fatal(err)
			}
			r, d := doctor.Inspect(root, cfg, paths)
			ok := r.OK
			if _, err := r.InspectModels(cfg, d, nil); err != nil {
				t.Fatal(err)
			}
			if got := brief(r.Models.Findings); !slices.Equal(got, []string{"unresolved schema_unavailable 0"}) || r.Models.Unresolved != 2 || r.OK != ok {
				t.Errorf("got %q, %+v", got, r.Models)
			}
		})
	}
}

func TestModelSelection(t *testing.T) {
	files := map[string]string{
		"db/schema.rb":                 ordersSchema,
		"app/models/order.rb":          "class Order < ApplicationRecord\nbelongs_to :b\nbelongs_to :a\nend\n",
		"app/models/person.rb":         "class Person < ApplicationRecord\nbelongs_to :c\nend\n",
		"app/models/base.rb":           "class Base < ApplicationRecord\nself.abstract_class = true\nend\n",
		"app/models/concerns/thing.rb": "module Thing\nend\n",
	}
	r := inspectModels(t, files)
	want := []string{"error missing_foreign_key 2 b_id", "error missing_foreign_key 3 a_id", "error missing_foreign_key 2 c_id"}
	if got := brief(r.Models.Findings); !slices.Equal(got, want) || r.Models.Checked != 2 || r.Models.Skipped != 2 {
		t.Errorf("got %q, %+v", got, r.Models)
	}
	if again := inspectModels(t, files); !reflect.DeepEqual(again.Models, r.Models) {
		t.Errorf("not deterministic: %+v", again.Models)
	}

	r = inspectModels(t, files, "person", "person", "base", "concerns/thing")
	want = []string{"unresolved not_a_model 1", "unresolved not_a_model 1", "error missing_foreign_key 2 c_id"}
	if got := brief(r.Models.Findings); r.Models.Selected != 3 || !slices.Equal(got, want) {
		t.Errorf("got %q, %+v", got, r.Models)
	}
}
