package model_test

import (
	"reflect"
	"testing"

	"github.com/janstol/rails-kit/internal/model"
)

// checkAssociationDetails fails if the details don't match the display list one to one.
func checkAssociationDetails(t *testing.T, s *model.Summary) {
	t.Helper()
	if len(s.AssocDetails) != len(s.Assocs) || len(s.AssocDetails) != len(s.Locations.Assocs) {
		t.Fatalf("%d details, %d entries, %d locations", len(s.AssocDetails), len(s.Assocs), len(s.Locations.Assocs))
	}
	for i, a := range s.AssocDetails {
		if a.Location != s.Locations.Assocs[i] {
			t.Errorf("%s %s: location = %+v, want %+v", a.Kind, a.Name, a.Location, s.Locations.Assocs[i])
		}
	}
}

func TestParse_AssociationDetails(t *testing.T) {
	type options = map[string]any
	tests := []struct {
		name    string
		source  string
		options options
		dynamic []string
		unknown bool
	}{
		{name: "no options", source: "belongs_to :a", options: options{}},
		{
			name:    "every option",
			source:  `has_many :a, through: :b, class_name: "::C", polymorphic: true, dependent: :destroy, optional: true, inverse_of: :d, source: :e, foreign_key: "f_id", primary_key: :uuid, source_type: "G", counter_cache: :g_count, touch: :seen_at, autosave: true, strict_loading: true`,
			options: options{"through": "b", "class_name": "::C", "polymorphic": true, "dependent": "destroy", "optional": true, "inverse_of": "d", "source": "e", "foreign_key": "f_id", "primary_key": "uuid", "source_type": "G", "counter_cache": "g_count", "touch": "seen_at", "autosave": true, "strict_loading": true},
		},
		{name: "false and nil", source: "belongs_to :a, optional: false, touch: false, inverse_of: nil", options: options{"optional": false, "touch": false, "inverse_of": nil}},
		{name: "composite keys", source: "belongs_to :a, foreign_key: [:shop_id, :a_id], primary_key: %w[shop_id id]", options: options{"foreign_key": []any{"shop_id", "a_id"}, "primary_key": []any{"shop_id", "id"}}},
		{name: "nested hash", source: "belongs_to :a, counter_cache: { active: false, column: :as_count }", options: options{"counter_cache": options{"active": false, "column": "as_count"}}},
		{name: "computed parts", source: "belongs_to :a, foreign_key: [:shop_id, KEY], counter_cache: { active: flag }, primary_key: { **keys }", options: options{}, dynamic: []string{"counter_cache", "foreign_key", "primary_key"}},
		{name: "dynamic values", source: `belongs_to :a, touch: flag, class_name: B.name, foreign_key: "#{x}_id", optional: true`, options: options{"optional": true}, dynamic: []string{"class_name", "foreign_key", "touch"}},
		{name: "shorthand value", source: "has_many :a, through:, source: :b", options: options{"source": "b"}, dynamic: []string{"through"}},
		{name: "integers", source: "has_many :a, primary_key: [1_000, 99999999999999999999]", options: options{}, dynamic: []string{"primary_key"}},
		{name: "literals in parentheses", source: "belongs_to :a, optional: (false), foreign_key: ((:b_id)), primary_key: [(:id)]", options: options{"optional": false, "foreign_key": "b_id", "primary_key": []any{"id"}}},
		{name: "expressions in parentheses", source: "belongs_to :a, optional: (flag), touch: (log; true), autosave: ()", options: options{}, dynamic: []string{"autosave", "optional", "touch"}},
		{name: "symbol and string key", source: `belongs_to :a, counter_cache: { active: false, "active" => true }`, options: options{}, dynamic: []string{"counter_cache"}},
		{name: "double splat", source: "has_many :a, dependent: :destroy, **opts", options: options{"dependent": "destroy"}, unknown: true},
		{name: "only a double splat", source: "has_many :a, **opts", options: options{}, unknown: true},
		{name: "computed key", source: "has_many :a, key => 1, touch: true", options: options{"touch": true}, unknown: true},
		{name: "splat", source: "has_many :a, *args", options: options{}, unknown: true},
		{name: "variable", source: "has_many :a, opts", options: options{}, unknown: true},
		{name: "method with a block", source: "has_many :a, defaults.merge({}) { |key, old, new| new }", options: options{}, unknown: true},
		{name: "lambda on another object", source: "has_many :a, scopes.lambda { }", options: options{}, unknown: true},
		{name: "proc scope", source: "has_many :a, proc { order(:id) }", options: options{}},
		{name: "Proc.new scope", source: "has_many :a, ::Proc.new { order(:id) }", options: options{}},
		{name: "scope in parentheses", source: "has_many :a, (-> { order(:id) })", options: options{}},
		{name: "nil scope", source: "has_many :a, nil", options: options{}},
		{name: "options in parentheses", source: "belongs_to :a, (({ optional: false, touch: flag }))", options: options{"optional": false}, dynamic: []string{"touch"}},
		{name: "keys in parentheses", source: "has_many :a, (:dependent) => :destroy, ((:touch)) => flag", options: options{"dependent": "destroy"}, dynamic: []string{"touch"}},
		{name: "computed key in parentheses", source: "has_many :a, (key) => :destroy", options: options{}, unknown: true},
		{name: "variable scope", source: "has_many :a, RECENT, touch: true", options: options{"touch": true}},
		{name: "lambda scopes", source: "has_many :a, lambda { where(source: :web, **opts) }", options: options{}},
		{name: "other options", source: "has_many :a, extend: { source: :b }, as: :c", options: options{}},
		{name: "hash rockets", source: `has_many :a, :foreign_key => "b_id"`, options: options{"foreign_key": "b_id"}},
		{name: "braced hash", source: "has_many :a, { touch: true }", options: options{"touch": true}},
		{name: "extension block", source: "has_many :a do\n    def web = where(source: :web, **opts)\n  end", options: options{}},
		{name: "multi-line scope", source: "has_many :a, -> {\n    where(source: :web, **opts)\n  },\n    foreign_key: :b_id", options: options{"foreign_key": "b_id"}},
		{name: "parentheses", source: "has_one(\n    :a,\n    -> { order(:id) },\n    strict_loading: false\n  )", options: options{"strict_loading": false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := parseTempModel(t, "report.rb", "class Report < ApplicationRecord\n  "+tt.source+"\nend\n")
			checkAssociationDetails(t, s)
			if len(s.AssocDetails) != 1 {
				t.Fatalf("details = %+v", s.AssocDetails)
			}
			a := s.AssocDetails[0]
			if a.Name != "a" || !a.Main {
				t.Errorf("name = %q, main = %t", a.Name, a.Main)
			}
			if !reflect.DeepEqual(a.Options, tt.options) {
				t.Errorf("options = %#v, want %#v", a.Options, tt.options)
			}
			if !reflect.DeepEqual(a.DynamicOptions, tt.dynamic) || a.UnknownOptions != tt.unknown {
				t.Errorf("dynamic = %q, unknown = %t, want %q, %t", a.DynamicOptions, a.UnknownOptions, tt.dynamic, tt.unknown)
			}
		})
	}
}

func TestParse_AssociationDetailsOrderAndOwner(t *testing.T) {
	s := parseTempModel(t, "order.rb", `class Order < ApplicationRecord
  belongs_to :account
  class Line < ApplicationRecord
    has_one :"line-item"
  end
  Draft = Class.new(ApplicationRecord) do
    has_many :notes
  end
  has_and_belongs_to_many :tags,
    -> { order(:name) }
end

class Order
  has_many :items
end
`)
	checkAssociationDetails(t, s)
	type entry struct {
		kind, name string
		start, end int
		main       bool
	}
	var got []entry
	for _, a := range s.AssocDetails {
		got = append(got, entry{a.Kind, a.Name, a.Location.StartLine, a.Location.EndLine, a.Main})
	}
	want := []entry{
		{"belongs_to", "account", 2, 2, true},
		{"has_one", "line-item", 4, 4, false},
		{"has_many", "notes", 7, 7, false},
		{"has_and_belongs_to_many", "tags", 9, 10, true},
		{"has_many", "items", 14, 14, true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

func TestParse_AssociationOwnerWithClassNew(t *testing.T) {
	const line = "Line = Class.new(ApplicationRecord) do\n belongs_to :other\n end\n"
	tests := []struct{ name, source string }{
		{"assigned model", "Order = Class.new(ApplicationRecord) do\n belongs_to :own\n " + line + "end\n"},
		{"assigned model in a module", "module Admin\n Order = Class.new(ApplicationRecord) do\n belongs_to :own\n " + line + "end\nend\n"},
		{"class statement in an assigned model", "Order = Class.new(ApplicationRecord) do\n belongs_to :own\n class Line < ApplicationRecord\n belongs_to :other\n end\nend\n"},
		{"assigned model before another", "Order = Class.new(ApplicationRecord) do\n belongs_to :own\n end\n" + line},
		{"assigned model after another", line + "Order = Class.new(ApplicationRecord) do\n belongs_to :own\n end\n"},
		{"assigned model with options and a condition", "if LEGACY\n " + line + "Order ||= Class.new(ApplicationRecord) do\n belongs_to :own\n end\nend\n"},
		{"assigned model before a class", "Order = Class.new(ApplicationRecord) do\n belongs_to :own\n end\nclass Line < ApplicationRecord\n belongs_to :other\nend\n"},
		{"class_eval on an assigned model", "Order = Class.new(ApplicationRecord)\nOrder.class_eval do\n belongs_to :own\nend\nOther.class_eval do\n belongs_to :other\nend\n"},
		{"class_eval below the class", "class Order < ApplicationRecord\nend\nOrder.class_eval do\n belongs_to :own\nend\nOther.class_eval do\n belongs_to :other\nend\n"},
		{"class_eval on another class", "class Order < ApplicationRecord\n belongs_to :own\n Other.class_eval do\n belongs_to :other\n end\nend\n"},
		{"class_exec on a computed class", "class Order < ApplicationRecord\n belongs_to :own\n other_class.class_exec(1) do\n belongs_to :other\n end\nend\n"},
		{"class_eval on a block variable", "class Order < ApplicationRecord\n belongs_to :own\n [A, B].each do |klass|\n klass.class_eval do\n belongs_to :other\n end\n end\nend\n"},
		{"class_eval on another class in a hook", "module Order\n def self.included(base)\n base.class_eval do\n belongs_to :own\n end\n Other.class_eval do\n belongs_to :other\n end\n end\nend\n"},
		{"class_eval in an included block", "module Order\n extend ActiveSupport::Concern\n included do |base|\n base.class_eval do\n belongs_to :own\n end\n Other.class_eval do\n belongs_to :other\n end\n end\nend\n"},
		{"class_eval in an inherited hook", "class Order < ApplicationRecord\n belongs_to :own\n def self.inherited(child)\n child.class_eval do\n belongs_to :other\n end\n end\nend\n"},
		{"class_eval on itself", "class Order < ApplicationRecord\n Order.class_eval do\n belongs_to :own\n end\n Other.class_eval do\n belongs_to :other\n end\nend\n"},
		{"class_eval on self", "class Order < ApplicationRecord\n self.class_eval do\n belongs_to :own\n end\n Other.class_eval do\n belongs_to :other\n end\nend\n"},
		{"class_eval without a receiver", "class Order < ApplicationRecord\n class_eval do\n belongs_to :own\n end\n ::Other::Order.class_eval do\n belongs_to :other\n end\nend\n"},
		{"class in a condition", "if LEGACY\n class Order < ApplicationRecord\n belongs_to :own\n " + line + "end\nend\n"},
		{"class", "class Order < ApplicationRecord\n belongs_to :own\n " + line + "end\n"},
		{"included block", "module Order\n extend ActiveSupport::Concern\n included do\n belongs_to :own\n " + line + "end\nend\n"},
		{"concern body", "module Order\n extend ActiveSupport::Concern\n " + line + "included do\n belongs_to :own\n end\nend\n"},
		{"method", "module Admin\n Order = Class.new(ApplicationRecord) do\n belongs_to :own\n end\n def self.build\n Class.new(ApplicationRecord) do\n belongs_to :other\n end\n end\nend\n"},
		{"included hook", "module Order\n def self.included(base)\n base.class_eval do\n belongs_to :own\n const_set(:Line, Class.new(ApplicationRecord) do\n belongs_to :other\n end)\n end\n end\nend\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := parseTempModel(t, "order.rb", tt.source)
			checkAssociationDetails(t, s)
			if len(s.ParseErrors) != 0 || len(s.AssocDetails) != 2 {
				t.Fatalf("errors = %v, details = %+v", s.ParseErrors, s.AssocDetails)
			}
			for _, a := range s.AssocDetails {
				if a.Main != (a.Name == "own") {
					t.Errorf("%s: main = %t", a.Name, a.Main)
				}
			}
		})
	}
}

func TestParse_AssociationDetailsWithSyntaxError(t *testing.T) {
	s := parseTempModel(t, "order.rb", "class Order < ApplicationRecord\n  has_many :items, touch: true\n  belongs_to :account, foreign_key: \n  X = [1\nend\n")
	if len(s.ParseErrors) == 0 {
		t.Fatal("expected a syntax error")
	}
	checkAssociationDetails(t, s)
	if len(s.AssocDetails) == 0 || s.AssocDetails[0].Options["touch"] != true {
		t.Errorf("details = %+v", s.AssocDetails)
	}
	for _, a := range s.AssocDetails[1:] {
		if value, literal := a.Options["foreign_key"]; literal {
			t.Errorf("foreign_key = %v, want no literal", value)
		}
	}
}
