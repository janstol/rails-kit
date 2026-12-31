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
			name: "irregular last word", models: map[string]string{"visited_person": "class VisitedPerson < ApplicationRecord\nend\n"}, input: "visited_person", tables: []string{"visited_people"},
			want: modelcontext.Table{Name: "visited_people", Source: modelcontext.SourceClassName},
		},
		{
			name: "irregular last word in a namespace", models: map[string]string{"admin/visited_person": "class Admin::VisitedPerson < ApplicationRecord\nend\n"}, input: "admin/visited_person", tables: []string{"admin_visited_people"},
			want: modelcontext.Table{Name: "admin_visited_people", Source: modelcontext.SourceClassName},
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
			name: "compact name does not open the namespace",
			models: map[string]string{
				"base":        "class Base < ApplicationRecord\n  self.table_name = \"top_things\"\nend\n",
				"admin/base":  "class Admin::Base < ApplicationRecord\n  self.table_name = \"admin_things\"\nend\n",
				"admin/order": "class Admin::Order < Base\nend\n",
			},
			input: "admin/order", tables: []string{"top_things", "admin_things"},
			want: modelcontext.Table{Name: "top_things", Source: modelcontext.SourceParentModel},
		},
		{
			name: "module opens the namespace",
			models: map[string]string{
				"base":        "class Base < ApplicationRecord\n  self.table_name = \"top_things\"\nend\n",
				"admin/base":  "class Admin::Base < ApplicationRecord\n  self.table_name = \"admin_things\"\nend\n",
				"admin/order": "module Admin\n  class Order < Base\n  end\nend\n",
			},
			input: "admin/order", tables: []string{"top_things", "admin_things"},
			want: modelcontext.Table{Name: "admin_things", Source: modelcontext.SourceParentModel},
		},
		{
			name: "compact module is one level",
			models: map[string]string{
				"base":         "class Base < ApplicationRecord\n  self.table_name = \"top_things\"\nend\n",
				"outer/base":   "class Outer::Base < ApplicationRecord\n  self.table_name = \"outer_things\"\nend\n",
				"outer/deep/c": "module Outer::Deep\n  class C < Base\n  end\nend\n",
			},
			input: "outer/deep/c", tables: []string{"top_things", "outer_things"},
			want: modelcontext.Table{Name: "top_things", Source: modelcontext.SourceParentModel},
		},
		{
			name: "compact class in a module",
			models: map[string]string{
				"base":         "class Base < ApplicationRecord\n  self.table_name = \"top_things\"\nend\n",
				"outer/base":   "class Outer::Base < ApplicationRecord\n  self.table_name = \"outer_things\"\nend\n",
				"outer/deep/c": "module Outer\n  class Deep::C < Base\n  end\nend\n",
			},
			input: "outer/deep/c", tables: []string{"top_things", "outer_things"},
			want: modelcontext.Table{Name: "outer_things", Source: modelcontext.SourceParentModel},
		},
		{
			name: "parent with the short name of the model", models: map[string]string{
				"base":            "class Base < ApplicationRecord\n  self.table_name = \"top_things\"\nend\n",
				"admin/base":      "class Admin::Base < ApplicationRecord\n  self.table_name = \"admin_things\"\nend\n",
				"admin/deep/base": "module Admin\n  module Deep\n    class Base < Base\n    end\n  end\nend\n",
			},
			input: "Admin::Deep::Base", tables: []string{"admin_things", "top_things"},
			want: modelcontext.Table{Name: "top_things", Source: modelcontext.SourceParentModel},
		},
		{
			name: "top-level parent with a class in the namespace",
			models: map[string]string{
				"base":        "class Base < ApplicationRecord\n  self.table_name = \"top_things\"\nend\n",
				"admin/base":  "class Admin::Base < ApplicationRecord\n  self.table_name = \"admin_things\"\nend\n",
				"admin/order": "module Admin\n  class Order < ::Base\n  end\nend\n",
			},
			input: "admin/order", tables: []string{"top_things", "admin_things"},
			want: modelcontext.Table{Name: "top_things", Source: modelcontext.SourceParentModel},
		},
		{
			name: "parent only in the namespace of a compact name",
			models: map[string]string{
				"admin/base":  "class Admin::Base < ApplicationRecord\n  self.table_name = \"admin_things\"\nend\n",
				"admin/order": "class Admin::Order < Base\nend\n",
			},
			input: "admin/order", tables: []string{"top_things", "admin_things"},
			reason: "no matching table in the schema (tried admin_orders, orders); parent class Base was not found in the project",
		},
		{
			name: "parent with the same name outside the module",
			models: map[string]string{
				"order":       "class Order < ApplicationRecord\n  self.table_name = \"purchases\"\nend\n",
				"admin/order": "module Admin\n  class Order < Order\n  end\nend\n",
			},
			input: "admin/order", tables: []string{"purchases"},
			want: modelcontext.Table{Name: "purchases", Source: modelcontext.SourceParentModel},
		},
		{
			name: "parent nested in another class",
			models: map[string]string{
				"user":  "class User < ApplicationRecord\n  self.table_name = \"people\"\n  class Base < ApplicationRecord\n    self.table_name = \"user_things\"\n  end\nend\n",
				"order": "class Order < User::Base\nend\n",
			},
			input: "order", tables: []string{"people", "user_things"},
			want: modelcontext.Table{Name: "user_things", Source: modelcontext.SourceParentModel},
		},
		{
			name: "conventional table of a nested parent",
			models: map[string]string{
				"user":  "class User < ApplicationRecord\n  self.table_name = \"people\"\n  class Base < ApplicationRecord\n  end\nend\n",
				"order": "class Order < User::Base\nend\n",
			},
			input: "order", tables: []string{"people", "user_bases"},
			want: modelcontext.Table{Name: "user_bases", Source: modelcontext.SourceParentModel},
		},
		{
			name: "parent in the file of the namespace",
			models: map[string]string{
				"base":        "class Base < ApplicationRecord\n  self.table_name = \"top_things\"\nend\n",
				"admin":       "module Admin\n  class Base < ApplicationRecord\n    self.table_name = \"admin_things\"\n  end\nend\n",
				"admin/order": "module Admin\n  class Order < Base\n  end\nend\n",
			},
			input: "admin/order", tables: []string{"top_things", "admin_things"},
			want: modelcontext.Table{Name: "admin_things", Source: modelcontext.SourceParentModel},
		},
		{
			name: "custom inflection",
			models: map[string]string{
				"base":        "class Base < ApplicationRecord\n  self.table_name = \"top_things\"\nend\n",
				"oauth/base":  "module OAuth\n  class Base < ApplicationRecord\n  end\nend\n",
				"oauth/order": "module OAuth\n  class Order < Base\n  end\nend\n",
			},
			input: "oauth/order", tables: []string{"top_things", "oauth_bases"},
			want: modelcontext.Table{Name: "oauth_bases", Source: modelcontext.SourceParentModel},
		},
		{
			name: "custom inflection without a top-level class",
			models: map[string]string{
				"oauth/base":  "module OAuth\n  class Base < ApplicationRecord\n    self.table_name = \"tokens\"\n  end\nend\n",
				"oauth/order": "module OAuth\n  class Order < Base\n  end\nend\n",
			},
			input: "oauth/order", tables: []string{"tokens"},
			want: modelcontext.Table{Name: "tokens", Source: modelcontext.SourceParentModel},
		},
		{
			name: "custom inflection and a parent in another namespace",
			models: map[string]string{
				"admin/base":       "class Admin::Base < ApplicationRecord\n  self.table_name = \"admin_things\"\nend\n",
				"oauth/admin/base": "module OAuth\n  class Admin::Base < ApplicationRecord\n    self.table_name = \"tokens\"\n  end\nend\n",
				"oauth/order":      "module OAuth\n  class Order < Admin::Base\n  end\nend\n",
			},
			input: "oauth/order", tables: []string{"admin_things", "tokens"},
			want: modelcontext.Table{Name: "tokens", Source: modelcontext.SourceParentModel},
		},
		{
			name: "custom inflection and a parent around the class",
			models: map[string]string{
				"oauth/client":         "module OAuth\n  class Client < ApplicationRecord\n    self.table_name = \"apps\"\n  end\nend\n",
				"oauth/client/special": "module OAuth\n  class Client\n    class Special < Client\n    end\n  end\nend\n",
			},
			input: "oauth/client/special", tables: []string{"apps"},
			want: modelcontext.Table{Name: "apps", Source: modelcontext.SourceParentModel},
		},
		{
			name: "collapsed directory",
			models: map[string]string{
				"base":            "class Base < ApplicationRecord\n  self.table_name = \"top_things\"\nend\n",
				"shop/core/base":  "module Shop\n  class Base < ApplicationRecord\n    self.table_name = \"shop_things\"\n  end\nend\n",
				"shop/core/order": "module Shop\n  class Order < Base\n  end\nend\n",
			},
			input: "shop/core/order", tables: []string{"top_things", "shop_things"},
			want: modelcontext.Table{Name: "shop_things", Source: modelcontext.SourceParentModel},
		},
		{
			name: "file defines another constant",
			models: map[string]string{
				"base":  "class Other < ApplicationRecord\n  self.table_name = \"top_things\"\nend\n",
				"order": "class Order < Base\nend\n",
			},
			input: "order", tables: []string{"top_things", "admin_things"},
			reason: "(tried orders); parent class Base was not found in the project",
		},
		{
			name: "assigned parent",
			models: map[string]string{
				"base":  "Base = Class.new(ApplicationRecord) do\n  self.table_name = \"top_things\"\nend\n",
				"order": "class Order < Base\nend\n",
			},
			input: "order", tables: []string{"top_things", "admin_things"},
			want: modelcontext.Table{Name: "top_things", Source: modelcontext.SourceParentModel},
		},
		{
			name: "assigned parent with class_eval",
			models: map[string]string{
				"base":  "Base = Class.new(ApplicationRecord)\nBase.class_eval do\n  self.table_name = \"top_things\"\nend\n",
				"order": "class Order < Base\nend\n",
			},
			input: "order", tables: []string{"top_things", "admin_things"},
			want: modelcontext.Table{Name: "top_things", Source: modelcontext.SourceParentModel},
		},
		{
			name: "assigned model with class_eval",
			models: map[string]string{
				"order": "Order = Class.new(ApplicationRecord)\nOrder.class_eval do\n  self.table_name = \"top_things\"\nend\n",
			},
			input: "order", tables: []string{"top_things", "admin_things"},
			want: modelcontext.Table{Name: "top_things", Source: modelcontext.SourceDeclared},
		},
		{
			name: "assigned parent next to other classes",
			models: map[string]string{
				"user":  "class User < ApplicationRecord\n  self.table_name = \"people\"\n  Base = Class.new(ApplicationRecord) do\n    self.table_name = \"user_things\"\n  end\nend\n",
				"order": "class Order < User::Base\nend\n",
			},
			input: "order", tables: []string{"people", "user_things"},
			want: modelcontext.Table{Name: "user_things", Source: modelcontext.SourceParentModel},
		},
		{
			name: "assigned parent that is opened again",
			models: map[string]string{
				"base":  "Base = Class.new(ApplicationRecord) do\n  self.table_name = \"top_things\"\nend\nclass Base\n  def x; end\nend\n",
				"order": "class Order < Base\nend\n",
			},
			input: "order", tables: []string{"top_things", "admin_things"},
			want: modelcontext.Table{Name: "top_things", Source: modelcontext.SourceParentModel},
		},
		{
			name: "assigned namespace",
			models: map[string]string{
				"admin":      "Admin = Module.new\n",
				"admin/base": "class Admin::Base < ApplicationRecord\n  self.table_name = \"admin_things\"\nend\n",
				"order":      "class Order < Admin::Base\nend\n",
			},
			input: "order", tables: []string{"top_things", "admin_things"},
			want: modelcontext.Table{Name: "admin_things", Source: modelcontext.SourceParentModel},
		},
		{
			name: "alias of a namespace",
			models: map[string]string{
				"admin": "Admin = Backoffice\n",
				"order": "class Order < Admin::Base\nend\n",
			},
			input: "order", tables: []string{"top_things", "admin_things"},
			reason: "parent class Admin::Base was not found in the project",
		},
		{
			name: "parent opened in the file of the model",
			models: map[string]string{
				"user": "class User < ApplicationRecord\n  self.table_name = \"people\"\nend\n",
				"vip":  "class User < ApplicationRecord\nend\nclass Vip < User\nend\n",
			},
			input: "vip", tables: []string{"people"},
			want: modelcontext.Table{Name: "people", Source: modelcontext.SourceParentModel},
		},
		{
			name: "parent in another app directory",
			models: map[string]string{
				"../records/base": "class Base < ApplicationRecord\n  self.table_name = \"top_things\"\nend\n",
				"order":           "class Order < Base\nend\n",
			},
			input: "order", tables: []string{"top_things", "admin_things"},
			want: modelcontext.Table{Name: "top_things", Source: modelcontext.SourceParentModel},
		},
		{
			name: "abstract parent with a table",
			models: map[string]string{
				"base":  "class Base < ApplicationRecord\n  self.table_name = \"top_things\"\n  self.abstract_class = true\nend\n",
				"order": "class Order < Base\nend\n",
			},
			input: "order", tables: []string{"top_things", "admin_things"},
			want: modelcontext.Table{Name: "top_things", Source: modelcontext.SourceParentModel},
		},
		{
			name: "abstract parent without a table",
			models: map[string]string{
				"record": "class Record < ApplicationRecord\n  self.table_name = \"top_things\"\nend\n",
				"base":   "class Base < Record\n  self.abstract_class = true\nend\n",
				"order":  "class Order < Base\nend\n",
			},
			input: "order", tables: []string{"top_things", "admin_things"},
			want: modelcontext.Table{Name: "top_things", Source: modelcontext.SourceParentModel},
		},
		{
			name: "parent with a table_name method",
			models: map[string]string{
				"base":  "class Base < ApplicationRecord\n  def self.table_name\n    compute\n  end\nend\n",
				"order": "class Order < Base\nend\n",
			},
			input: "order", tables: []string{"bases"},
			reason: "app/models/base.rb sets table_name to something other than a plain string",
		},
		{
			name: "parent with a singleton table_name getter",
			models: map[string]string{
				"base":  `class Base < ApplicationRecord; class << self; def table_name = "people"; end; end`,
				"order": "class Order < Base\nend\n",
			},
			input: "order", tables: []string{"bases", "people"},
			reason: "app/models/base.rb sets table_name to something other than a plain string",
		},
		{
			name: "parent from a gem",
			models: map[string]string{
				"base":  "class Base < Spree::Order\nend\n",
				"order": "class Order < Base\nend\n",
			},
			input: "order", tables: []string{"users"},
			reason: "(tried orders, bases); parent class Spree::Order was not found in the project",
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

func TestCollect_NoNoteAboutRailsParents(t *testing.T) {
	for _, parent := range []string{"ApplicationRecord", "::ApplicationRecord", "ActiveRecord::Base", "::ActiveRecord::Base", "Struct.new(:id)"} {
		root := writeRoot(t, map[string]string{"db/schema.rb": schemaWith("users"), "app/models/order.rb": "class Order < " + parent + "\nend\n", "app/models/application_record.rb": "class ApplicationRecord < ActiveRecord::Base\nend\n"})
		c, err := modelcontext.Collect(root, config.Defaults(), "order", only(modelcontext.SectionSchema))
		if err != nil {
			t.Fatal(err)
		}
		if want := "no matching table in the schema (tried orders)"; len(c.Unavailable) != 1 || c.Unavailable[0].Reason != want {
			t.Errorf("%s: unavailable = %+v, want %q", parent, c.Unavailable, want)
		}
		if len(c.Parents) > 0 {
			t.Errorf("%s: read %+v", parent, c.Parents)
		}
	}
}

func TestCollect_ParentInConfiguredPath(t *testing.T) {
	for name, modelsPath := range map[string]string{"relative": "domain/models", "absolute": filepath.Join(t.TempDir(), "models")} {
		t.Run(name, func(t *testing.T) {
			cfg := config.Defaults()
			cfg.ModelsPath = modelsPath
			root := writeRoot(t, map[string]string{"db/schema.rb": schemaWith("admin_bases")})
			models := config.ResolvePath(root, modelsPath)
			testutil.WriteFile(t, filepath.Join(models, "admin", "base.rb"), "class Admin::Base < ApplicationRecord\nend\n")
			testutil.WriteFile(t, filepath.Join(models, "admin", "order.rb"), "module Admin\n  class Order < Base\n  end\nend\n")
			c, err := modelcontext.Collect(root, cfg, "admin/order", only(modelcontext.SectionSchema))
			if err != nil {
				t.Fatal(err)
			}
			if c.Schema == nil || c.Schema.Name != "admin_bases" || c.Schema.Source != modelcontext.SourceParentModel {
				t.Errorf("schema = %+v, unavailable = %+v", c.Schema, c.Unavailable)
			}
		})
	}
}

func TestCollect_ParentSyntaxErrors(t *testing.T) {
	for name, tt := range map[string]struct {
		base  string
		table string
	}{
		"in the parent":            {"class Base < ApplicationRecord\n  self.table_name = \"things\"\n  X = [1\nend\n", "things"},
		"where it was expected":    {"class Other\n  X = [1\nend\n", ""},
		"nothing could be defined": {"class\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			root := writeRoot(t, map[string]string{"db/schema.rb": schemaWith("things"), "app/models/order.rb": "class Order < Base\nend\n", "app/models/base.rb": tt.base})
			c, err := modelcontext.Collect(root, config.Defaults(), "order", only(modelcontext.SectionSchema))
			if err != nil {
				t.Fatal(err)
			}
			if len(c.Parents) != 1 || filepath.Base(c.Parents[0].Path) != "base.rb" || len(c.Parents[0].ParseErrors) == 0 {
				t.Errorf("parents = %+v, want base.rb with syntax errors", c.Parents)
			}
			if got := c.Schema != nil; got != (tt.table != "") || got && c.Schema.Name != tt.table {
				t.Errorf("schema = %+v, unavailable = %+v, want table %q", c.Schema, c.Unavailable, tt.table)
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

	for _, create := range []string{"CREATE TABLE", "CREATE UNLOGGED TABLE"} {
		c := collect(t, create+" sales.orders (\n    id bigint\n);\n")
		if c.Schema == nil || c.Schema.Name != "orders" {
			t.Errorf("%s: schema = %+v, unavailable = %+v", create, c.Schema, c.Unavailable)
		}
	}
	c := collect(t, "CREATE TABLE sales.orders (\n    id bigint\n);\nCREATE TABLE audit.orders (\n    id bigint\n);\n")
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

func TestControllerContext(t *testing.T) {
	const file = "web/admin/folk_controller.rb"
	root := writeRoot(t, map[string]string{
		file:                                 "class Admin::FolkController\n def local_only; end\nend",
		"records/person.rb":                  "class Person; end",
		"app/views/admin/folk/show.html.erb": "",
		"app/views/folk/show.html.erb":       "",
		"operations/admin/folk/create.rb":    "",
		"config/routes.rb": `Rails.application.routes.draw do
 patch "/one/:id", to: "admin/folk#update", constraints: { id: /[0-9]+/ }
 put "/two", to: "admin/folk#update"
 get "/three", to: "admin/folk#update_all"
 get "/four", to: "folk#update"
end`,
	})
	cfg := config.Defaults()
	cfg.ControllersPath = "web"
	cfg.ModelsPath = "records"
	cfg.ServicesPath = filepath.Join(root, "operations")
	cfg.Plurals = map[string]string{"person": "folk"}
	c, err := modelcontext.Collect(root, cfg, filepath.Join(root, file), only("model", "routes", "related"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "person" || c.Model == nil || c.Routes == nil || c.Routes.Inferred || len(c.Routes.Entries) != 3 || len(c.Related) != 1 || c.Related[0].Label != "Views" || !strings.Contains(c.Related[0].Files[0], "admin/folk") {
		t.Fatalf("controller fallback: %+v", c)
	}
	testutil.WriteFile(t, filepath.Join(root, "records/admin/person.rb"), "class Admin::Person; end")
	for input, count := range map[string]int{"admin/folk#update": 2, "admin/folk#local_only": 0, "operations/admin/folk/create.rb": 3} {
		c, err := modelcontext.Collect(root, cfg, input, only("routes"))
		if err != nil {
			t.Fatal(err)
		}
		if c.Name != "admin/person" || c.Model != nil || c.Routes == nil || c.Routes.Controller != "admin/folk" || len(c.Routes.Entries) != count || c.Routes.Inferred != (c.Input.Kind == "service") {
			t.Errorf("%s: %+v", input, c)
		}
	}
}

func TestAmbiguousContext(t *testing.T) {
	root := writeRoot(t, map[string]string{
		"app/models/staff/user.rb": "", "app/models/admin/user.rb": "",
		"app/services/users/create.rb": "",
		"config/routes.rb":             "Rails.application.routes.draw do\n resources :users\nend",
	})
	for _, target := range []string{"users#update", "app/services/users/create.rb"} {
		c, err := modelcontext.Collect(root, config.Defaults(), target, only(modelcontext.Sections...))
		if err != nil {
			t.Fatal(err)
		}
		want := 4
		if target == "users#update" {
			want = 3
			if c.Routes == nil || len(c.Routes.Entries) != 2 {
				t.Fatalf("lost exact routes: %+v", c)
			}
		}
		if c.Name != target || c.Model != nil || len(c.Unavailable) != want {
			t.Fatalf("%+v", c)
		}
		for _, u := range c.Unavailable {
			if u.Reason != "ambiguous model: admin/user, staff/user" {
				t.Errorf("%+v", u)
			}
		}
	}
	if _, err := modelcontext.Collect(root, config.Defaults(), "user", only("routes")); !errors.Is(err, modelcontext.ErrModelNotFound) {
		t.Fatalf("direct ambiguity: %v", err)
	}
}

func TestCollect_TableNameOverrides(t *testing.T) {
	const schema = `  create_table "users" do |t|
    t.string "login"
  end
  create_table "people" do |t|
    t.string "full_name"
  end
`
	for _, tt := range []struct {
		name, declaration string
		dynamic           bool
	}{
		{"singleton getter", `class << self; def table_name; "people"; end; end`, true},
		{"inline assignment", `self.table_name = "people"`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := writeRoot(t, map[string]string{
				"db/schema.rb":       schema,
				"app/models/user.rb": "class User < ApplicationRecord; " + tt.declaration + "; end",
			})
			c, err := modelcontext.Collect(root, config.Defaults(), "user", only(modelcontext.SectionSchema))
			if err != nil {
				t.Fatal(err)
			}
			if tt.dynamic {
				if c.Schema != nil || len(c.Unavailable) != 1 || c.Unavailable[0].Reason != "app/models/user.rb sets table_name to something other than a plain string" {
					t.Fatalf("schema = %+v, unavailable = %+v", c.Schema, c.Unavailable)
				}
				return
			}
			if c.Schema == nil || c.Schema.Name != "people" || c.Schema.Source != modelcontext.SourceDeclared || !strings.Contains(c.Schema.Definition, "full_name") || strings.Contains(c.Schema.Definition, "login") {
				t.Fatalf("schema = %+v, unavailable = %+v", c.Schema, c.Unavailable)
			}
		})
	}
}
