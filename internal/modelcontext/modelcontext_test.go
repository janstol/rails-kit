package modelcontext_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/modelcontext"
	"github.com/janstol/rails-kit/internal/testutil"
)

func writeRoot(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		testutil.WriteFile(t, filepath.Join(root, filepath.FromSlash(name)), content)
	}
	return root
}

func only(sections ...string) map[string]bool {
	selected := map[string]bool{}
	for _, section := range sections {
		selected[section] = true
	}
	return selected
}

func schemaWith(tables ...string) string {
	var sb strings.Builder
	for _, table := range tables {
		sb.WriteString("  create_table \"" + table + "\" do |t|\n    t.string \"name\"\n  end\n")
	}
	return sb.String()
}

func TestCollect_Table(t *testing.T) {
	const appRecord = "class Order < ApplicationRecord\nend\n"
	tests := []struct {
		name    string
		models  map[string]string
		input   string
		tables  []string
		plurals map[string]string
		want    modelcontext.Table
		reason  string // set when the section is unavailable
	}{
		{
			name: "convention", models: map[string]string{"order": appRecord}, input: "order", tables: []string{"orders"},
			want: modelcontext.Table{Name: "orders", Source: modelcontext.SourceClassName},
		},
		{
			name: "declared", models: map[string]string{"order": "class Order < ApplicationRecord\n  self.table_name = \"purchases\"\nend\n"}, input: "order", tables: []string{"orders", "purchases"},
			want: modelcontext.Table{Name: "purchases", Source: modelcontext.SourceDeclared},
		},
		{
			name: "declared but not in the schema", models: map[string]string{"order": "class Order < ApplicationRecord\n  self.table_name = \"legacy.orders\"\nend\n"}, input: "order", tables: []string{"orders"},
			reason: "table(s) not found in schema: legacy.orders",
		},
		{
			name: "interpolated table name", models: map[string]string{"order": "class Order < ApplicationRecord\n  self.table_name = \"#{PREFIX}orders\"\nend\n"}, input: "order", tables: []string{"orders"},
			reason: "app/models/order.rb sets table_name to something other than a plain string",
		},
		{
			name: "table_name method", models: map[string]string{"order": "class Order < ApplicationRecord\n  def self.table_name\n    compute\n  end\nend\n"}, input: "order", tables: []string{"orders"},
			reason: "other than a plain string",
		},
		{
			name: "namespace prefix", models: map[string]string{"admin/order": "class Admin::Order < ApplicationRecord\nend\n"}, input: "Admin::Order", tables: []string{"admin_orders"},
			want: modelcontext.Table{Name: "admin_orders", Source: modelcontext.SourceClassName},
		},
		{
			name: "namespace without prefix", models: map[string]string{"admin/order": "class Admin::Order < ApplicationRecord\nend\n"}, input: "Admin::Order", tables: []string{"orders"},
			want: modelcontext.Table{Name: "orders", Source: modelcontext.SourceClassName},
		},
		{
			name: "both namespace candidates", models: map[string]string{"admin/order": "class Admin::Order < ApplicationRecord\nend\n"}, input: "Admin::Order", tables: []string{"orders", "admin_orders"},
			want: modelcontext.Table{Name: "admin_orders", Source: modelcontext.SourceClassName, OtherCandidates: []string{"orders"}},
		},
		{
			name: "parent model", models: map[string]string{"order": appRecord, "rush_order": "class RushOrder < Order\nend\n"}, input: "rush_order", tables: []string{"orders"},
			want: modelcontext.Table{Name: "orders", Source: modelcontext.SourceParentModel},
		},
		{
			name: "grandparent with declared table",
			models: map[string]string{
				"order":        "class Order < ApplicationRecord\n  self.table_name = \"purchases\"\nend\n",
				"rush_order":   "class RushOrder < Order\nend\n",
				"urgent_order": "class UrgentOrder < RushOrder\nend\n",
			},
			input: "urgent_order", tables: []string{"purchases"},
			want: modelcontext.Table{Name: "purchases", Source: modelcontext.SourceParentModel},
		},
		{
			name:   "parent in the same namespace",
			models: map[string]string{"admin/order": "class Admin::Order < ApplicationRecord\nend\n", "admin/rush_order": "module Admin\n  class RushOrder < Order\n  end\nend\n", "order": appRecord},
			input:  "admin/rush_order", tables: []string{"admin_orders"},
			want: modelcontext.Table{Name: "admin_orders", Source: modelcontext.SourceParentModel},
		},
		{
			name: "parent with the same name", models: map[string]string{"order": appRecord, "admin/order": "class Admin::Order < Order\n  self.abstract_class = false\nend\n"}, input: "admin/order", tables: []string{"orders"},
			want: modelcontext.Table{Name: "orders", Source: modelcontext.SourceClassName},
		},
		{
			name: "top-level parent", models: map[string]string{"user": "class User < ApplicationRecord\nend\n", "vip": "class Vip < ::User\nend\n"}, input: "vip", tables: []string{"users"},
			want: modelcontext.Table{Name: "users", Source: modelcontext.SourceParentModel},
		},
		{
			name: "top-level parent skips the namespace",
			models: map[string]string{
				"user":       "class User < ApplicationRecord\nend\n",
				"admin/user": "class Admin::User < ApplicationRecord\nend\n",
				"admin/vip":  "module Admin\n  class Vip < ::User\n  end\nend\n",
			},
			input: "admin/vip", tables: []string{"admin_users", "users"},
			want: modelcontext.Table{Name: "users", Source: modelcontext.SourceParentModel},
		},
		{
			name: "top-level ApplicationRecord",
			models: map[string]string{
				"application_record": "class ApplicationRecord < ActiveRecord::Base\n  self.table_name = \"users\"\nend\n",
				"order":              "class Order < ::ApplicationRecord\nend\n",
			},
			input: "order", tables: []string{"users"},
			reason: "no matching table in the schema (tried orders)",
		},
		{
			name: "cycle", models: map[string]string{"a": "class A < B\nend\n", "b": "class B < A\nend\n"}, input: "a", tables: []string{"orders"},
			reason: "no matching table in the schema (tried as, bs)",
		},
		{
			name: "custom plural", models: map[string]string{"cactus": "class Cactus < ApplicationRecord\nend\n"}, input: "cactus", tables: []string{"cacti"}, plurals: map[string]string{"cactus": "cacti"},
			want: modelcontext.Table{Name: "cacti", Source: modelcontext.SourceClassName},
		},
		{
			name: "no table", models: map[string]string{"admin/order": "class Admin::Order\nend\n"}, input: "admin/order", tables: []string{"users"},
			reason: "no matching table in the schema (tried admin_orders, orders)",
		},
		{
			name: "nested class after the declared table", models: map[string]string{"order": "class Order < ApplicationRecord\n  self.table_name = \"purchases\"\n  class Row < ApplicationRecord\n    self.table_name = \"rows\"\n  end\nend\n"}, input: "order", tables: []string{"orders", "purchases", "rows"},
			want: modelcontext.Table{Name: "purchases", Source: modelcontext.SourceDeclared},
		},
		{
			name: "nested class before the declared table", models: map[string]string{"order": "class Order < ApplicationRecord\n  class Row < ApplicationRecord\n    self.table_name = \"rows\"\n  end\n  self.table_name = \"purchases\"\nend\n"}, input: "order", tables: []string{"orders", "purchases", "rows"},
			want: modelcontext.Table{Name: "purchases", Source: modelcontext.SourceDeclared},
		},
		{
			name: "table_name method in a nested class", models: map[string]string{"order": "class Order < ApplicationRecord\n  class Row < ApplicationRecord\n    def self.table_name\n      compute\n    end\n  end\nend\n"}, input: "order", tables: []string{"orders"},
			want: modelcontext.Table{Name: "orders", Source: modelcontext.SourceClassName},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{"db/schema.rb": schemaWith(tt.tables...)}
			for name, content := range tt.models {
				files["app/models/"+name+".rb"] = content
			}
			cfg := config.Defaults()
			cfg.Plurals = tt.plurals
			c, err := modelcontext.Collect(writeRoot(t, files), cfg, tt.input, only(modelcontext.SectionSchema))
			if err != nil {
				t.Fatal(err)
			}

			if tt.reason != "" {
				if c.Schema != nil || len(c.Unavailable) != 1 || !strings.Contains(c.Unavailable[0].Reason, tt.reason) {
					t.Fatalf("schema = %+v, unavailable = %+v, want reason %q", c.Schema, c.Unavailable, tt.reason)
				}
				return
			}
			if c.Schema == nil {
				t.Fatalf("schema is unavailable: %+v", c.Unavailable)
			}
			if tt.want.OtherCandidates == nil {
				tt.want.OtherCandidates = []string{}
			}
			if !reflect.DeepEqual(c.Schema.Table, tt.want) {
				t.Errorf("table = %+v, want %+v", c.Schema.Table, tt.want)
			}
			if !strings.Contains(c.Schema.Definition, `create_table "`+tt.want.Name+`"`) {
				t.Errorf("definition = %q", c.Schema.Definition)
			}
		})
	}
}

func TestCollect_StructureSQL(t *testing.T) {
	model := map[string]string{"app/models/order.rb": "class Order < ApplicationRecord\nend\n"}
	collect := func(t *testing.T, sql string) *modelcontext.Context {
		t.Helper()
		model["db/structure.sql"] = sql
		c, err := modelcontext.Collect(writeRoot(t, model), config.Defaults(), "order", only(modelcontext.SectionSchema))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	c := collect(t, "CREATE TABLE sales.orders (\n    id bigint\n);\n")
	if c.Schema == nil || c.Schema.Name != "orders" {
		t.Errorf("schema = %+v, unavailable = %+v", c.Schema, c.Unavailable)
	}
	c = collect(t, "CREATE TABLE sales.orders (\n    id bigint\n);\nCREATE TABLE audit.orders (\n    id bigint\n);\n")
	if len(c.Unavailable) != 1 || !strings.Contains(c.Unavailable[0].Reason, "ambiguous") {
		t.Errorf("unavailable = %+v, want an ambiguous table", c.Unavailable)
	}
}

func TestCollect_Routes(t *testing.T) {
	root := writeRoot(t, map[string]string{
		"app/models/order.rb":       "class Order\nend\n",
		"app/models/admin/order.rb": "class Admin::Order\nend\n",
		"app/models/tag.rb":         "class Tag\nend\n",
		"config/routes.rb": `Rails.application.routes.draw do
  resources :orders, only: [:index, :show], constraints: { id: /\d+/ }
  resources :purchase_orders, only: :index
  resource :order, only: :show
  namespace(:admin) { resources :ignored }
  namespace :admin do
    resources :orders, only: :index
  end
end
`,
	})
	for input, want := range map[string]struct {
		controller string
		paths      []string
	}{
		"order":        {"orders", []string{"/orders", "/orders/:id", "/order"}},
		"Admin::Order": {"admin/orders", []string{"/admin/orders"}},
		"tag":          {"tags", []string{}},
	} {
		c, err := modelcontext.Collect(root, config.Defaults(), input, only(modelcontext.SectionRoutes))
		if err != nil {
			t.Fatal(err)
		}
		if c.Routes == nil {
			t.Fatalf("%s: unavailable: %+v", input, c.Unavailable)
		}
		paths := []string{}
		for _, entry := range c.Routes.Entries {
			paths = append(paths, entry.URIPattern)
		}
		if c.Routes.Controller != want.controller || !reflect.DeepEqual(paths, want.paths) {
			t.Errorf("%s: controller %s, paths %v, want %+v", input, c.Routes.Controller, paths, want)
		}
	}
}

func TestCollect_Name(t *testing.T) {
	root := writeRoot(t, map[string]string{
		"app/models/order.rb":       "class Order\nend\n",
		"app/models/admin/order.rb": "class Admin::Order\nend\n",
	})
	for input, want := range map[string]string{
		"Order": "order", "order": "order", "orders": "order", "app/models/order.rb": "order",
		filepath.Join(root, "app", "models", "order.rb"): "order",
		"Admin::Order": "admin/order", "admin/orders": "admin/order",
	} {
		c, err := modelcontext.Collect(root, config.Defaults(), input, nil)
		if err != nil {
			t.Fatalf("%s: %v", input, err)
		}
		if c.Name != want {
			t.Errorf("%s: name = %q, want %q", input, c.Name, want)
		}
	}

	if _, err := modelcontext.Collect(root, config.Defaults(), "invoice", nil); !errors.Is(err, modelcontext.ErrModelNotFound) {
		t.Errorf("error = %v, want ErrModelNotFound", err)
	}
}

func TestCollect_Related(t *testing.T) {
	root := writeRoot(t, map[string]string{
		"app/models/order.rb":                        "class Order\nend\n",
		"app/controllers/orders_controller.rb":       "",
		"app/services/order_export_service.rb":       "",
		"test/services/order_export_service_test.rb": "",
	})
	c, err := modelcontext.Collect(root, config.Defaults(), "order", only(modelcontext.SectionRelated))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, category := range c.Related {
		got[category.Label] = string(category.Match)
	}
	want := map[string]string{"Controller": "exact_name", "Service": "name_segment", "Service test": "name_segment"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("categories = %v, want %v", got, want)
	}
}
