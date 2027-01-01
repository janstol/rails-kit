package model_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

var macroCases = []struct {
	name, code string
	want       []string
}{
	{"SeveralMacrosPerLine", `class Order < Base; self.table_name = "orders"; has_many :a; has_many(:b)
 validates :x, presence: true; validates(:y, length: { minimum: 1 })
 before_save :one, :two; after_save(:sync?)
 enum :st, { ok: 1 }; include Foo
end
`, []string{"table orders", "Foo", "has_many :a", "has_many :b", "validates :x, presence", "validates :y, length", "before_save :one, :two", "after_save :sync?", "st"}},
	{"CommentsAreNotOptions", `class Order
 validates :x, uniqueness: false # presence: true, on: :create, length: 3
 before_save :one # :two
 delegate :a,  :b,to: :c # comment
 delegate(:foo, # ignored
   to: :bar) if FOO
end
`, []string{"validates :x", "before_save :one", "delegate :a,  :b,to: :c", "delegate :foo, to: :bar"}},
	{"StringsAreNotOptions", `class Order
 validates :a, format: { message: "presence: true, on: :create" }
 validates :b, confirmation: :zzz
 validates :c, presence: false, confirmation: nil
 validates :q, :r, :presence => { message: "ignore" }
 validates :d, uniqueness: { allow_nil: true, allow_blank: true, on: :create }
 delegate "foo#bar", to: :baz
 TEXT = <<~TEXT
   has_many :fake
 TEXT
end
`, []string{"validates :a, format", "validates :b, confirmation", "validates :c", "validates :q, :r, presence", "validates :d, uniqueness, allow_nil, allow_blank, on: create", `delegate "foo#bar", to: :baz`}},
	{"MultilineArguments", `class Order
 self.table_name =
 "records"
 delegate :x,

 # another target
 :y, \
 to: :z
 validates :c, length: {
 minimum: 2
 }, presence: true
 scope :s, ->(q = foo(1), # arg
 r) { all }
 scope :other, -> q { all }
 scope :third, lambda { |q| all }
 has_many :"active-items", through: "foo-bar", source: Registry.fetch(
 :item)
end
`, []string{"table records", "has_many :active-items, through: foo-bar, source: Registry.fetch( :item)", "validates :c, presence, length", "s(q = foo(1), r)", "other(...)", "third(...)", "delegate :x, :y, to: :z"}},
	{"StatementWrappers", `class Order
  include Foo rescue nil
  has_many :a or raise
  has_many(:b).tap { |reflection| reflection }
  has_many(:c) && has_many(:d)
  result = has_many(:assigned).tap { }
  use(has_many(:arg) || nil)
  result = (include(Assigned) rescue nil)
end
`, []string{"Foo", "has_many :a", "has_many :b", "has_many :c", "has_many :d"}},
	{"DeferredBlocks", `class Order
  define_method(:go) { validate(:x) }
  define_singleton_method(:setup) { has_many :items }
  before_save Proc.new { validate(:y) }
  ::Proc.new do
    include Hidden
  end
end
`, []string{"before_save"}},
	{"MacroPosition", `class Order
 if FLAG; self.has_many :a; end
 FOO && has_many(:b)
 BAR || has_many(:c)
 with_options(optional: true) { belongs_to :d }
 o.has_many :other
 result =
 has_many :assigned
 result = (validate(:inline))
 use(validate(:argument))
 if validate(:predicate); end
 before_save()
 def self.setup
   validate :ordinary
   self.module_exec { validate(:hook?) }
 end
end
`, []string{"has_many :a", "has_many :b", "has_many :c", "belongs_to :d", "validate :hook? (custom)"}},
	{"BlocksOutsideClassContext", `class Order
 before_save { validate(:ctx) }
 validate do
   has_many :hidden
 end
 scope :s, -> {
   include Hidden
 }
 has_many :items do
   include Extension
 end
 lambda { has_many :hidden }
end
`, []string{"has_many :items", "s", "before_save"}},
}

func TestParse_MacroDeclarations(t *testing.T) {
	for _, tc := range macroCases {
		t.Run(tc.name, func(t *testing.T) {
			s := parseTempModel(t, "order.rb", tc.code)
			if len(s.ParseErrors) > 0 {
				t.Fatal(s.ParseErrors)
			}
			if got := allEntries(s); !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
			checkAssociationDetails(t, s)
		})
	}
}

func TestParse_CRLFMatchesLF(t *testing.T) {
	for _, tc := range macroCases {
		t.Run(tc.name, func(t *testing.T) {
			lf := parseTempModel(t, "order.rb", tc.code)
			crlf := parseTempModel(t, "order.rb", strings.ReplaceAll(tc.code, "\n", "\r\n"))
			if !reflect.DeepEqual(lf, crlf) {
				t.Errorf("LF %+v, CRLF %+v", lf, crlf)
			}
		})
	}
}

func TestInherited_IncludePositionsMatchConcerns(t *testing.T) {
	in := parseInherited(t, "order.rb", map[string]string{
		"order.rb": `class Order; enum :state, { open: 1 }; self.include Visible
 before_save { include Hidden }
 result = include(Assigned)
 has_many :items do
   include Extension
 end
end`,
		"visible.rb": `module Visible
 extend ActiveSupport::Concern
 included do
   delegate :a, # ignored
     to: :b
 end
end`,
	})
	if !slices.Equal(in.Model.Concerns, []string{"  Visible"}) || !slices.Equal(describe(in), []string{"Visible by Order (visible.rb): delegate :a, to: :b"}) {
		t.Fatalf("concerns %v, inherited %v", in.Model.Concerns, describe(in))
	}
}

func TestInherited_EvalInsideMethod(t *testing.T) {
	const base = `class Base
  def run(other)
    other.instance_eval { validate(:wrong); include Unrelated }
    other.send(:instance_exec) { has_many :wrong }
    Base.class_eval { validate(:named?) }
  end
  def self.setup
    include Hidden
    validate :ignored
    self.send(:module_exec) { include Visible; validate(:ready?) }
  end
end`
	direct := parseTempModel(t, "base.rb", base)
	if got := allEntries(direct); !slices.Equal(got, []string{"Visible", "validate :named? (custom)", "validate :ready? (custom)"}) {
		t.Errorf("direct %q", got)
	}
	in := parseInherited(t, "order.rb", map[string]string{
		"order.rb":   "class Order < Base; end",
		"base.rb":    base,
		"visible.rb": "module Visible; end",
	})
	want := []string{"Base (base.rb): Visible; validate :named? (custom); validate :ready? (custom)", "Visible by Base (visible.rb)"}
	if got := describe(in); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestParse_IncompleteDelegate(t *testing.T) {
	s := parseTempModel(t, "order.rb", "class Order\n  delegate :name,\nend\n")
	if len(s.ParseErrors) == 0 || !slices.Equal(s.Delegates, []string{"  delegate :name"}) {
		t.Fatalf("errors %v, delegates %q", s.ParseErrors, s.Delegates)
	}
}

func TestInherited_RescuedInclude(t *testing.T) {
	in := parseInherited(t, "order.rb", map[string]string{"order.rb": "class Order; include Foo rescue nil; end"})
	if !slices.Equal(in.Model.Concerns, []string{"  Foo"}) || len(in.Unresolved) != 1 || in.Unresolved[0].Name != "Foo" {
		t.Fatalf("concerns %q, unresolved %v", in.Model.Concerns, in.Unresolved)
	}
}

func TestParse_AssignedMacrosStayHidden(t *testing.T) {
	s := parseTempModel(t, "order.rb", `class Order
  A = include(Hidden)
  B = has_many :hidden
  C = (validates :hidden, presence: true)
  D = self.table_name = "records"
end
`)
	if got := allEntries(s); !slices.Equal(got, []string{"table records"}) {
		t.Errorf("got %q", got)
	}
}

func TestInherited_AssignedTableName(t *testing.T) {
	in := parseInherited(t, "order.rb", map[string]string{
		"order.rb": "class Order < Base; end",
		"base.rb":  `class Base < ApplicationRecord; TABLE = self.table_name = "records"; A = include(Hidden); end`,
	})
	if got := describe(in); len(got) == 0 || got[0] != "Base < ApplicationRecord (base.rb): table records" || strings.Contains(strings.Join(got, " "), "Hidden") {
		t.Errorf("got %q", got)
	}
}

func TestParse_DisabledValidators(t *testing.T) {
	for _, key := range []string{"presence", "uniqueness", "length", "format", "numericality", "inclusion", "exclusion", "confirmation", "email_format"} {
		for value, active := range map[string]bool{
			"false": false, "nil": false, "(false)": false, "((nil))": false,
			"true": true, "{ message: 'x' }": true, "{}": true, "OPTIONS": true, "flag?": true, "/x/": true, "(a; false)": true,
		} {
			want := "validates :x"
			if active {
				want += ", " + key
			}
			s := parseTempModel(t, "order.rb", "class Order\n  validates :x, "+key+": "+value+"\nend\n")
			if got := allEntries(s); !slices.Equal(got, []string{want}) {
				t.Errorf("%s: %s: got %q, want %q", key, value, got, want)
			}
		}
	}
	for code, want := range map[string]string{
		"validates :a, :b, uniqueness: false, presence: true, format: nil, length: { maximum: 3 }": "validates :a, :b, presence, length",
		"validates :a, format: false, allow_nil: true, allow_blank: false, on: :create":            "validates :a, allow_nil, on: create",
		"validates :a, format: nil, length: { maximum: 3, allow_blank: true, on: :update }":        "validates :a, length, allow_blank, on: update",
		"validates :a, length: { maximum: 3, allow_nil: true }, allow_nil: false":                  "validates :a, length",
		"validates_uniqueness_of :a":                "validates :a, uniqueness, uniqueness_of",
		"validates_format_of :a, with: /x/":         "validates :a, format_of",
		"validates_numericality_of :a, on: :create": "validates :a, numericality, on: create, numericality_of",
	} {
		if got := allEntries(parseTempModel(t, "order.rb", "class Order\n  "+code+"\nend\n")); !slices.Equal(got, []string{want}) {
			t.Errorf("%s: got %q, want %q", code, got, want)
		}
	}
}

func TestParse_CustomValidationCallbacks(t *testing.T) {
	const body = `
  validate :one, "two"
  validate :three, method_name, *NAMES,
    :four?, on: :create, if: :active?
  validate { errors.add(:base, "x") }
  validate on: :create do
  end
  validates :name, presence: true
`
	want := []string{"validate :one (custom) @ 2-2", "validate :two (custom) @ 2-2", "validate :three (custom) @ 3-4", "validate :four? (custom) @ 3-4", "validates :name, presence @ 8-8"}
	s := parseTempModel(t, "order.rb", "class Order"+body+"end\n")
	if got := entryLines(t, s.Valids, s.Locations.Valids); !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	in := parseInherited(t, "child.rb", map[string]string{"child.rb": "class Child < Order; end", "order.rb": "class Order" + body + "end\n"})
	parent := in.Sources[0].Summary
	if got := entryLines(t, parent.Valids, parent.Locations.Valids); !slices.Equal(got, want) {
		t.Errorf("inherited: got  %q\nwant %q", got, want)
	}
}
