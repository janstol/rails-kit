package model_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/source"
)

func TestParse_IncludedModules(t *testing.T) {
	tests := []struct {
		name, body string
		want       []string
	}{
		{"several", "include A, B", []string{"A @ 2-2", "B @ 2-2"}},
		{"parentheses", "include(A, B)", []string{"A @ 2-2", "B @ 2-2"}},
		{"several lines", "include A,\n    B::C", []string{"A @ 2-3", "B::C @ 2-3"}},
		{"several lines in parentheses", "include(\n    A,\n    B,\n  )", []string{"A @ 2-5", "B @ 2-5"}},
		{"framework module first", "include Comparable, A", []string{"A @ 2-2"}},
		{"framework module in the middle", "include A, ActiveModel::Dirty, B", []string{"A @ 2-2", "B @ 2-2"}},
		{"only framework modules", "include Comparable, Enumerable", nil},
		{"leading colons", "include ::A, ::B::C", []string{"::A @ 2-2", "::B::C @ 2-2"}},
		{"repeated", "include A, A", []string{"A @ 2-2", "A @ 2-2"}},
		{"call", "include Registry.lookup(:a, :b), A", []string{"Registry.lookup(:a, :b) @ 2-2", "A @ 2-2"}},
		{"call over several lines", "include Registry.lookup(:a,\n    :b)", []string{"Registry.lookup(:a, :b) @ 2-3"}},
		{"splat", "include *MODULES", []string{"*MODULES @ 2-2"}},
		{"splat with a block", "include(*MODULES.select { |m| m.name }, A)", []string{"*MODULES.select @ 2-2", "A @ 2-2"}},
		{"block of an argument", "include Module.new {\n    def x; end\n  }, A", []string{"Module.new @ 2-4", "A @ 2-4"}},
		{"block of the call", "include Module.new do\n    def x; end\n  end", []string{"Module.new @ 2-4"}},
		{"included block", "included do\n    include A, B\n  end", []string{"A @ 3-3", "B @ 3-3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := parseTempModel(t, "order.rb", "class Order\n  "+tt.body+"\nend\n")
			if len(s.ParseErrors) > 0 {
				t.Fatalf("syntax errors: %v", s.ParseErrors)
			}
			if got := entryLines(t, s.Concerns, s.Locations.Concerns); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestParse_IncludeWithTrailingComma(t *testing.T) {
	s := parseTempModel(t, "order.rb", "class Order\n  include A,\nend\n")
	if len(s.ParseErrors) == 0 {
		t.Fatal("expected a syntax error")
	}
	if got, want := entryLines(t, s.Concerns, s.Locations.Concerns), []string{"A @ 2-2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParse_ParentClass(t *testing.T) {
	for declaration, want := range map[string]string{
		"class Order < User":                    "User",
		"class Order < ::User":                  "::User",
		"class Order < ::Admin::User":           "::Admin::User",
		"class Order < Struct.new(:a)":          "",
		"class Order < ActiveRecord::Base[7.0]": "",
		"class Order":                           "",
	} {
		if s := parseTempModel(t, "order.rb", declaration+"\nend\n"); s.ParentClass != want {
			t.Errorf("%s: parent = %q, want %q", declaration, s.ParentClass, want)
		}
	}
}

func TestParse_MainDefinition(t *testing.T) {
	tests := []struct {
		name, path, content string
		parent              string
		methods             string
	}{
		{"nested class without parent", "order.rb", "class Order < Base\n  def a; end\n  class Plain\n    def b; end\n  end\nend\n", "Base", "a"},
		{"nested class with parent", "order.rb", "class Order\n  def a; end\n  class Failure < StandardError\n  end\nend\n", "", "a"},
		{"nested class with the same name", "order.rb", "class Order < Base\n  class Order < Other\n    def b; end\n  end\n  def a; end\nend\n", "Base", "a"},
		{"class before the model", "order.rb", "class Failure < StandardError\n  def b; end\nend\nclass Order < Base\n  def a; end\nend\n", "Base", "a"},
		{"class after the model", "order.rb", "class Order < Base\n  def a; end\nend\nclass Failure < StandardError\n  def b; end\nend\n", "Base", "a"},
		{"module with methods", "admin/order.rb", "module Admin\n  def self.table_name_prefix = 'admin_'\n  class Order < Base\n    def a; end\n  end\nend\n", "Base", "a"},
		{"compact name", "admin/order.rb", "class Admin::Order < Base\n  def a; end\nend\n", "Base", "a"},
		{"top-level name in a module", "order.rb", "module Admin\n  def self.b; end\n  class ::Order < Base\n    def a; end\n  end\nend\n", "Base", "a"},
		{"inside if", "order.rb", "if defined?(Base)\n  class Order < Base\n    def a; end\n  end\nend\n", "Base", "a"},
		{"acronym", "api/order.rb", "class Failure < StandardError\nend\nmodule API\n  class Order < Base\n    def a; end\n  end\nend\n", "Base", "a"},
		{"opened twice", "order.rb", "class Order\n  def a; end\nend\nclass Order < Base\n  def c; end\nend\nclass Order < Other\nend\n", "Base", "a c"},
		{"name does not fit the path", "order.rb", "class Invoice < Base\n  def a; end\n  class Failure < StandardError\n  end\nend\n", "Base", "a"},
		{"concern", "concerns/payable.rb", "module Payable\n  extend ActiveSupport::Concern\n  class Failure < StandardError\n    def b; end\n  end\n  def a; end\nend\n", "", "a"},
		{"namespace module", "admin.rb", "module Admin\n  class Order < Base\n    def b; end\n  end\nend\n", "", ""},
		{"no class", "order.rb", "ORDER = 1\n", "", ""},
		{"empty file", "order.rb", "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := parseTempModel(t, tt.path, tt.content)
			if s.ParentClass != tt.parent {
				t.Errorf("parent = %q, want %q", s.ParentClass, tt.parent)
			}
			if got := strings.Join(strings.Fields(strings.Join(s.Methods, " ")), " "); got != tt.methods {
				t.Errorf("methods = %q, want %q", got, tt.methods)
			}
			if len(s.Methods) != len(s.Locations.Methods) {
				t.Errorf("%d methods but %d locations", len(s.Methods), len(s.Locations.Methods))
			}
		})
	}
}

func TestParse_TableNameOfMainDefinition(t *testing.T) {
	const row = "  class Row < Base\n    self.table_name = \"rows\"\n  end\n"
	tests := []struct {
		name, path, content string
		table               string
		dynamic             bool
	}{
		{"singleton getter", "user.rb", `class User < ApplicationRecord; class << self; def table_name; "people"; end; end; end`, "", true},
		{"reopened singleton getter", "user.rb", `class User; end; class User; class << self; def table_name = compute; end; end`, "", true},
		{"getter and setter", "user.rb", `class User; class << self; def table_name = compute; end; self.table_name = "people"; end`, "", true},
		{"setter and explicit getter", "user.rb", `class User; self.table_name = "people"; def self.table_name = compute; end`, "", true},
		{"inline assignment", "user.rb", `class User < ApplicationRecord; self.table_name = "people"; end`, "people", false},
		{"after another declaration", "user.rb", "class User\n  has_many :orders; self.table_name = 'people'\nend", "people", false},
		{"last assignment literal", "user.rb", `class User; self.table_name = compute; self.table_name = "people"; end`, "people", false},
		{"last assignment computed", "user.rb", `class User; self.table_name = "people"; self.table_name = PREFIX + "people"; end`, "", true},
		{"assigned to a constant", "user.rb", `class User; TABLE = self.table_name = "people"; end`, "people", false},
		{"assigned to a constant path", "user.rb", `class User; User::TABLE = self.table_name = "people"; end`, "people", false},
		{"assigned to variables", "user.rb", `class User; $a = @@b = @c = d = self.table_name = "people"; end`, "people", false},
		{"assigned in parentheses", "user.rb", `class User; TABLE = (name = (self.table_name = "people")); end`, "people", false},
		{"assigned in a condition", "user.rb", `class User; TABLE = self.table_name = "people" if LEGACY; end`, "people", false},
		{"assigned with ||= to TABLE", "user.rb", `class User; TABLE ||= self.table_name = "people"; end`, "people", false},
		{"assigned with ||= to User::TABLE", "user.rb", `class User; User::TABLE ||= self.table_name = "people"; end`, "people", false},
		{"assigned with ||= to table", "user.rb", `class User; table ||= self.table_name = "people"; end`, "people", false},
		{"assigned with ||= to @table", "user.rb", `class User; @table ||= self.table_name = "people"; end`, "people", false},
		{"assigned with ||= to @@table", "user.rb", `class User; @@table ||= self.table_name = "people"; end`, "people", false},
		{"assigned with ||= to $table", "user.rb", `class User; $table ||= self.table_name = "people"; end`, "people", false},
		{"assigned with ||= in a method", "user.rb", `class User; def self.setup; @table ||= self.table_name = "rows"; end; end`, "", false},
		{"assigned computed name", "user.rb", `class User; self.table_name = "people"; TABLE = self.table_name = PREFIX + "people"; end`, "", true},
		{"assigned then direct", "user.rb", `class User; TABLE = self.table_name = "old"; self.table_name = "people"; end`, "people", false},
		{"direct then assigned", "user.rb", `class User; self.table_name = "old"; TABLE = self.table_name = "people"; end`, "people", false},
		{"assigned with a getter", "user.rb", `class User; TABLE = self.table_name = "people"; def self.table_name = compute; end`, "", true},
		{"assigned on another receiver", "user.rb", `class User; TABLE = Row.table_name = "rows"; end`, "", false},
		{"assigned in a nested class", "user.rb", `class User; class Row; TABLE = self.table_name = "rows"; end; end`, "", false},
		{"assigned in a singleton class", "user.rb", `class User; class << self; TABLE = self.table_name = "rows"; end; end`, "", false},
		{"assigned in a method", "user.rb", `class User; def self.setup; @table = self.table_name = "rows"; end; end`, "", false},
		{"assigned in a lambda", "user.rb", `class User; SETUP = -> { table = self.table_name = "rows" }; end`, "", false},
		{"assigned in a proc", "user.rb", `class User; SETUP = proc { table = self.table_name = "rows" }; end`, "", false},
		{"assigned in a callback", "user.rb", `class User; before_save { table = self.table_name = "rows" }; end`, "", false},
		{"assigned argument", "user.rb", `class User; TABLE = register(self.table_name = "rows"); end`, "", false},
		{"assigned receiver", "user.rb", `class User; TABLE = (self.table_name = "rows").freeze; end`, "", false},
		{"setter in method body", "user.rb", `class User; def change; self.table_name = "other"; end; end`, "", false},
		{"singleton outside model", "user.rb", `class << self; def table_name = compute; end; class User; end`, "", false},
		{"instance getter", "user.rb", `class User; def table_name = compute; end`, "", false},
		{"foreign singleton", "user.rb", `class User; class << other; def table_name = compute; end; end`, "", false},
		{"deeper singleton", "user.rb", `class User; class << self; class << self; def table_name = compute; end; def self.table_name = compute; end; end`, "", false},
		{"singleton setter", "user.rb", `class User; class << self; self.table_name = "other"; end; end`, "", false},
		{"nested singleton", "user.rb", `class User; class Row; class << self; def table_name = compute; end; end; end`, "", false},
		{"module singleton", "user.rb", `class User; module Rows; class << self; def table_name = compute; end; end; end`, "", false},
		{"Class.new singleton", "user.rb", `class User; Row = Class.new do; class << self; def table_name = compute; end; end; end`, "", false},
		{"nested inline assignment", "user.rb", `class User; self.table_name = "people"; class Row; self.table_name = "rows"; end; end`, "people", false},
		{"nested class after own table", "order.rb", "class Order < Base\n  self.table_name = \"own\"\n" + row + "end\n", "own", false},
		{"nested class before own table", "order.rb", "class Order < Base\n" + row + "  self.table_name = \"own\"\nend\n", "own", false},
		{"nested class only", "order.rb", "class Order < Base\n" + row + "end\n", "", false},
		{"nested class with a computed name", "order.rb", "class Order < Base\n  self.table_name = \"own\"\n  class Row < Base\n    self.table_name = PREFIX + \"rows\"\n  end\nend\n", "own", false},
		{"nested class with a method", "order.rb", "class Order < Base\n  class Row < Base\n    def self.table_name = compute\n  end\nend\n", "", false},
		{"own method", "order.rb", "class Order < Base\n" + row + "  def self.table_name = compute\nend\n", "", true},
		{"nested module", "order.rb", "class Order < Base\n  self.table_name = \"own\"\n  module Rows\n    included do\n      self.table_name = \"rows\"\n    end\n  end\nend\n", "own", false},
		{"class after the model", "order.rb", "class Order < Base\n  self.table_name = \"own\"\nend\n" + row, "own", false},
		{"opened twice", "order.rb", "class Order < Base\nend\nclass Order\n  self.table_name = \"own\"\nend\n" + row, "own", false},
		{"Class.new in the model", "order.rb", "class Order < Base\n  self.table_name = \"own\"\n  Row = Class.new(Base) do\n    self.table_name = \"rows\"\n  end\nend\n", "own", false},
		{"::Class.new with a method", "order.rb", "class Order < Base\n  Row = ::Class.new(Base) do\n    def self.table_name = compute\n  end\nend\n", "", false},
		{"Class.new at the top level", "order.rb", "Order = Class.new(Base) do\n  self.table_name = \"own\"\nend\n", "own", false},
		{"class_eval on another class", "order.rb", "class Order < Base\n  self.table_name = \"own\"\n  Row.class_eval do\n    self.table_name = \"rows\"\n  end\nend\n", "own", false},
		{"class_eval on an assigned model", "order.rb", "Order = Class.new(Base)\n\nOrder.class_eval do\n  self.table_name = \"own\"\nend\nRow.class_eval do\n  self.table_name = \"rows\"\nend\n", "own", false},
		{"class_eval on a model built by a method", "order.rb", "Order = build_model(Base)\nOrder.class_eval do\n  self.table_name = \"own\"\nend\n", "own", false},
		{"class_eval on an acronym", "api_key.rb", "APIKey = Class.new(Base)\nAPIKey.class_eval do\n  self.table_name = \"own\"\nend\n", "own", false},
		{"class_eval on an assigned model in a module", "admin/order.rb", "module Admin\n  Order = Class.new(Base)\n  Order.class_eval do\n    self.table_name = \"own\"\n  end\nend\nOrder.class_eval do\n  self.table_name = \"other\"\nend\n", "own", false},
		{"class_eval on an assigned path", "admin/order.rb", "Admin::Order = Class.new(Base)\n::Admin::Order.class_eval do\n  self.table_name = \"own\"\nend\n", "own", false},
		{"class_eval on a model built by a method in a module", "admin/order.rb", "module Admin\n  Order = build_model(Base)\n  Order.class_eval do\n    self.table_name = \"own\"\n  end\n  Row.class_eval do\n    self.table_name = \"rows\"\n  end\nend\n", "own", false},
		{"class_eval with send", "order.rb", "Order = Class.new(Base)\nOrder.send(:class_eval) do\n  self.table_name = \"own\"\nend\nRow.send(:class_eval) do\n  self.table_name = \"rows\"\nend\n", "own", false},
		{"assigned model with tap", "order.rb", "Order = Class.new(Base).tap do |klass|\n  klass.class_eval do\n    self.table_name = \"own\"\n  end\nend\n", "own", false},
		{"call after the block of an assigned model", "order.rb", "Order = Class.new(Base) do\n  self.table_name = \"own\"\nend.freeze\n", "own", false},
		{"class_eval below the class", "order.rb", "class Order < Base\nend\nOrder.class_eval do\n  self.table_name = \"own\"\nend\n", "own", false},
		{"class_eval in the model", "order.rb", "class Order < Base\n  class_eval do\n    self.table_name = \"own\"\n  end\nend\n", "own", false},
		{"another Class.new after the model", "order.rb", "Order = Class.new(Base) do\n  self.table_name = \"own\"\nend\nRow = Class.new(Base) do\n  self.table_name = \"rows\"\nend\n", "own", false},
		{"class after an assigned model", "order.rb", "Order = Class.new(Base) do\n  self.table_name = \"own\"\nend\nclass Row < Base\n  self.table_name = \"rows\"\nend\n", "own", false},
		{"assigned model reopened", "order.rb", "Order = Class.new(Base) do\n  self.table_name = \"own\"\nend\nclass Order\n  def x; end\nend\n", "own", false},
		{"assigned path in a module", "admin/order.rb", "module Admin\n  Row = Class.new(Base) do\n    self.table_name = \"rows\"\n  end\nend\nAdmin::Order = Class.new(Base) do\n  self.table_name = \"own\"\nend\n", "own", false},
		{"Class.new in an assigned model", "order.rb", "Order = Class.new(Base) do\n  self.table_name = \"own\"\n  Row = Class.new(Base) do\n    self.table_name = \"rows\"\n  end\nend\n", "own", false},
		{"only the nested Class.new", "order.rb", "Order = Class.new(Base) do\n  Row = Class.new(Base) do\n    self.table_name = \"rows\"\n  end\nend\n", "", false},
		{"getter in a nested Class.new", "order.rb", "Order = Class.new(Base) do\n  self.table_name = \"own\"\n  Row = Class.new(Base) do\n    def self.table_name = compute\n  end\nend\n", "own", false},
		{"nested Class.new in a module", "admin/order.rb", "module Admin\n  Order = Class.new(Base) do\n    self.table_name = \"own\"\n    Row = Class.new(Base) do\n      self.table_name = \"rows\"\n    end\n  end\nend\n", "own", false},
		{"Class.new in a concern", "order.rb", "module Order\n  extend ActiveSupport::Concern\n  included do\n    self.table_name = \"own\"\n    Row = Class.new(Base) do\n      self.table_name = \"rows\"\n    end\n  end\nend\n", "own", false},
		{"Class.new in a module", "admin/order.rb", "module Admin\n  Order = Class.new(Base) do\n    self.table_name = \"own\"\n  end\nend\n", "own", false},
		{"class in a module", "admin/order.rb", "module Admin\n  class Order < Base\n    self.table_name = \"own\"\n  end\nend\n", "own", false},
		{"concern", "concerns/payable.rb", "module Payable\n  extend ActiveSupport::Concern\n  included do\n    self.table_name = \"own\"\n  end\nend\n", "own", false},
		{"nested class without a main definition", "order.rb", "if LEGACY\n  class Invoice < Base\n    self.table_name = \"own\"\n    class Row < Base\n      self.table_name = \"rows\"\n    end\n  end\nend\n", "own", false},
		{"no main definition", "order.rb", "if LEGACY\n  class Invoice < Base\n    self.table_name = \"own\"\n  end\nend\n", "own", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := parseTempModel(t, tt.path, tt.content)
			if s.TableName != tt.table || s.TableNameDynamic != tt.dynamic {
				t.Errorf("table = %q, dynamic = %v, want %q, %v", s.TableName, s.TableNameDynamic, tt.table, tt.dynamic)
			}
		})
	}
}

func TestParse_KeepsNestedDeclarations(t *testing.T) {
	s := parseTempModel(t, "order.rb", "class Order < Base\n  has_many :items\n  class Draft < Other\n    include A, B\n    has_many :notes\n  end\nend\nclass Late < Base; has_many :hidden; end\n")
	for _, section := range []struct {
		entries   []string
		locations []source.Location
		want      []string
	}{
		{s.Concerns, s.Locations.Concerns, []string{"A @ 4-4", "B @ 4-4"}},
		{s.Assocs, s.Locations.Assocs, []string{"has_many :items @ 2-2", "has_many :notes @ 5-5", "has_many :hidden @ 8-8"}},
	} {
		if got := entryLines(t, section.entries, section.locations); !reflect.DeepEqual(got, section.want) {
			t.Errorf("got  %q\nwant %q", got, section.want)
		}
	}
}
