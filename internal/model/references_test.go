package model_test

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/term"
	"github.com/janstol/rails-kit/internal/testutil"
)

func writeModels(t testing.TB, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		testutil.WriteFile(t, filepath.Join(root, "app", "models", filepath.FromSlash(name)), content)
	}
	return root
}

func parseReferences(t testing.TB, root, modelPath string) *model.References {
	t.Helper()
	r, err := model.ParseReferences(filepath.Join(root, "app", "models", filepath.FromSlash(modelPath)), root, config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// describeReferences renders each reference as "Model[Includers]#name certainty reason".
func describeReferences(r *model.References) []string {
	var lines []string
	for _, a := range slices.Concat(r.ReferencedBy, r.Unresolved) {
		line := a.Model
		if len(a.IncludedBy) > 0 {
			line += "[" + strings.Join(a.IncludedBy, " ") + "]"
		}
		lines = append(lines, strings.TrimSpace(fmt.Sprintf("%s#%s %s %s", line, a.Name, a.Certainty, a.Reason)))
	}
	return lines
}

type referenceCase struct {
	name  string
	files map[string]string
	model string // user.rb if empty
	want  []string
}

func runReferenceCases(t *testing.T, cases []referenceCase) {
	t.Helper()
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			path := tt.model
			if path == "" {
				path = "user.rb"
			}
			if _, ok := tt.files["user.rb"]; !ok {
				tt.files["user.rb"] = "class User\nend\n"
			}
			if got := describeReferences(parseReferences(t, writeModels(t, tt.files), path)); !slices.Equal(got, tt.want) {
				t.Errorf("got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(tt.want, "\n  "))
			}
		})
	}
}

func class(name, body string) string { return "class " + name + "\n  " + body + "\nend\n" }

func TestReferences_ClassName(t *testing.T) {
	runReferenceCases(t, []referenceCase{
		{"string", map[string]string{"post.rb": class("Post", `belongs_to :author, class_name: "User"`)}, "", []string{"Post#author declared"}},
		{"symbol", map[string]string{"post.rb": class("Post", `has_many :fans, class_name: :User`)}, "", []string{"Post#fans declared"}},
		{"top level", map[string]string{"admin/user.rb": class("Admin::User", ""), "admin/post.rb": class("Admin::Post", `belongs_to :author, class_name: "::User"`)}, "", []string{"Admin::Post#author declared"}},
		{"another or missing class", map[string]string{"post.rb": class("Post", "belongs_to :user, class_name: \"Post\"\n  belongs_to :user, class_name: \"Gone\"")}, "", nil},
		{"nil means no option", map[string]string{"post.rb": class("Post", `belongs_to :user, class_name: nil`)}, "", []string{"Post#user inferred"}},
		{"case matters", map[string]string{"post.rb": class("Post", `belongs_to :author, class_name: "USER"`)}, "", nil},
		{"computed", map[string]string{"post.rb": class("Post", `belongs_to :user, class_name: KLASS`)}, "", []string{"Post#user unresolved computed_option"}},
	})
}

func TestReferences_DefaultNames(t *testing.T) {
	runReferenceCases(t, []referenceCase{
		{"each kind", map[string]string{"post.rb": class("Post", "belongs_to :user\n  has_one :user\n  has_many :users\n  has_and_belongs_to_many :users")}, "",
			[]string{"Post#user inferred", "Post#user inferred", "Post#users inferred", "Post#users inferred"}},
		{"belongs_to is not singularized", map[string]string{"post.rb": class("Post", "belongs_to :users")}, "", []string{"Post#users unresolved class_not_found"}},
		{"acronym", map[string]string{"api_key.rb": class("APIKey", ""), "post.rb": class("Post", "has_many :api_keys")}, "api_key.rb", []string{"Post#api_keys inferred"}},
		{"methods, scopes and strings", map[string]string{"post.rb": class("Post", "def x\n    belongs_to :user\n  end\n  scope :y, -> { belongs_to :user }\n  Z = \"belongs_to :user\"")}, "", nil},
		{"assigned class", map[string]string{"post.rb": "Post = Class.new(ApplicationRecord) do\n  belongs_to :user\nend\n"}, "", []string{"Post#user inferred"}},
		{"class in another app directory", map[string]string{"../services/ledger.rb": class("Ledger", ""), "post.rb": class("Post", "belongs_to :ledger")}, "", nil},
	})
}

// The expected targets were checked with Active Record 8.1.4.1.
func TestReferences_NamespaceCollision(t *testing.T) {
	files := map[string]string{
		"admin/user.rb":  class("Admin::User", "belongs_to :user\n  has_many :users\n  belongs_to :same, class_name: \"User\""),
		"order/user.rb":  "class Order\n  class User\n  end\nend\n",
		"order.rb":       class("Order", "belongs_to :user"),
		"order/item.rb":  class("Order::Item", "belongs_to :user"),
		"admin/item.rb":  "module Admin\n  class Item\n    belongs_to :user\n  end\nend\n",
		"admin/deep.rb":  class("Admin::A::Deep", "belongs_to :user"),
		"shop/thing.rb":  class("Shop::Thing", "belongs_to :user\n  belongs_to :boss, class_name: \"Admin::User\""),
		"admin/other.rb": class("Admin::Other", `belongs_to :user, class_name: "::User"`),
	}
	runReferenceCases(t, []referenceCase{
		{"top level", files, "", []string{"Admin::Other#user declared", "Admin::User#user inferred", "Admin::User#users inferred", "Admin::User#same declared", "Shop::Thing#user inferred"}},
		{"admin", files, "admin/user.rb", []string{"Admin::A::Deep#user inferred", "Admin::Item#user inferred", "Shop::Thing#boss declared"}},
		{"class as namespace", files, "order/user.rb", []string{"Order#user inferred", "Order::Item#user inferred"}},
		{"own name without a top-level class", map[string]string{"admin/person.rb": class("Admin::Person", "belongs_to :person")}, "admin/person.rb", []string{"Admin::Person#person inferred"}},
	})
}

func TestReferences_Aliases(t *testing.T) {
	alias := "Client = User\n"
	runReferenceCases(t, []referenceCase{
		{"with leading colons", map[string]string{"client.rb": alias, "post.rb": class("Post", `belongs_to :x, class_name: "::Client"`)}, "", []string{"Post#x declared"}},
		{"rejected by Rails", map[string]string{"client.rb": alias, "post.rb": class("Post", "belongs_to :x, class_name: \"Client\"\n  belongs_to :client")}, "",
			[]string{"Post#x unresolved rejected_alias", "Post#client unresolved rejected_alias"}},
		{"of another class", map[string]string{"client.rb": "Client = Post\n", "post.rb": class("Post", "belongs_to :client")}, "", nil},
		{"new class", map[string]string{"client.rb": "Client = Class.new(User)\n", "post.rb": class("Post", "belongs_to :client")}, "", nil},
		{"computed", map[string]string{"client.rb": "Client = pick\n", "post.rb": class("Post", `belongs_to :x, class_name: "::Client"`)}, "", []string{"Post#x unresolved dynamic_constant"}},
		{"cycle", map[string]string{"client.rb": "Client = Buyer\nBuyer = Client\n", "post.rb": class("Post", `belongs_to :x, class_name: "::Client"`)}, "", []string{"Post#x unresolved dynamic_constant"}},
	})
}

func TestReferences_Through(t *testing.T) {
	item := class("Item", "belongs_to :user\n  belongs_to :buyer, class_name: \"User\"")
	runReferenceCases(t, []referenceCase{
		{"source name", map[string]string{"item.rb": item, "order.rb": class("Order", "has_many :items\n  has_many :users, through: :items")}, "",
			[]string{"Item#user inferred", "Item#buyer declared", "Order#users inferred"}},
		{"source", map[string]string{"item.rb": item, "order.rb": class("Order", "has_many :items\n  has_many :people, through: :items, source: :buyer")}, "",
			[]string{"Item#user inferred", "Item#buyer declared", "Order#people inferred"}},
		{"several sources", map[string]string{"item.rb": class("Item", "belongs_to :user\n  has_many :users"), "order.rb": class("Order", "has_many :items\n  has_many :users, through: :items")}, "",
			[]string{"Item#user inferred", "Item#users inferred", "Order#users ambiguous several_sources"}},
		{"nested, through a parent", map[string]string{"item.rb": item, "order.rb": class("Order", "has_many :items\n  has_many :users, through: :items"), "shop.rb": class("Shop < Base", "has_many :users, through: :orders"), "base.rb": class("Base", "has_many :orders")}, "",
			[]string{"Item#user inferred", "Item#buyer declared", "Order#users inferred", "Shop#users inferred"}},
		{"cycle", map[string]string{"order.rb": class("Order", "has_many :a, through: :b\n  has_many :b, through: :a")}, "",
			[]string{"Order#a unresolved through_not_followed", "Order#b unresolved through_not_followed"}},
		{"missing", map[string]string{"order.rb": class("Order", "has_many :users, through: :items")}, "", []string{"Order#users unresolved through_not_followed"}},
		{"source_type and class_name", map[string]string{"order.rb": class("Order", "has_many :a, through: :items, source: :x, source_type: \"User\"\n  has_many :b, through: :items, class_name: \"User\"")}, "",
			[]string{"Order#a declared", "Order#b declared"}},
		// Rails takes only the name User from the source and looks it up from Order.
		{"source in a namespace", map[string]string{"admin/user.rb": class("Admin::User", ""), "admin/item.rb": class("Admin::Item", "belongs_to :user"), "order.rb": class("Order", "has_many :items, class_name: \"Admin::Item\"\n  has_many :users, through: :items")}, "",
			[]string{"Order#users inferred"}},
	})
}

// The expected results were checked with Active Record 8.1.4.1.
func TestReferences_EffectiveDeclaration(t *testing.T) {
	const own = "belongs_to :buyer, class_name: \"Post\"\n  "
	buyer := func(name, class string) string { return concern(name, "belongs_to :buyer, class_name: \""+class+"\"") }
	for _, tt := range []struct {
		name  string
		files map[string]string
		found bool // whether Order#buyers points to User
	}{
		{"include last", map[string]string{"item.rb": class("Item", own+"include ToUser")}, true},
		{"include first", map[string]string{"item.rb": class("Item", "include ToUser\n  "+own)}, false},
		{"first of two in one include", map[string]string{"item.rb": class("Item", "include ToUser, ToPost")}, true},
		{"last of two includes", map[string]string{"item.rb": class("Item", "include ToUser\n  include ToPost")}, false},
		{"concern after its dependency", map[string]string{"item.rb": class("Item", "include Wrapper"), "concerns/wrapper.rb": "module Wrapper\n  extend ActiveSupport::Concern\n  included do\n    belongs_to :buyer, class_name: \"Post\"\n  end\n  include ToUser\nend\n"}, false},
		{"concern of the parent again", map[string]string{"item.rb": class("Item < Base", "include ToUser"), "base.rb": class("Base", "include ToUser\n  "+own)}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{
				"user.rb": class("User", ""), "post.rb": class("Post", ""), "order.rb": class("Order", "has_many :items\n  has_many :buyers, through: :items"),
				"concerns/to_user.rb": buyer("ToUser", "User"), "concerns/to_post.rb": buyer("ToPost", "Post"),
			}
			maps.Copy(files, tt.files)
			root := writeModels(t, files)
			for path, want := range map[string]bool{"user.rb": tt.found, "post.rb": !tt.found} {
				got := describeReferences(parseReferences(t, root, path))
				if slices.Contains(got, "Order#buyers inferred") != want {
					t.Errorf("%s: Order#buyers found = %v, want %v, got %q", path, !want, want, got)
				}
			}
		})
	}
}

func TestReferences_QueriedAlias(t *testing.T) {
	root := writeModels(t, map[string]string{
		"user.rb": class("User", ""), "client.rb": "Client = User\n", "shop/buyer.rb": "module Shop\n  Buyer = ::Client\nend\n", "size.rb": "Size = Struct.new(:a)\n",
		"order.rb": class("Order", "belongs_to :client\n  belongs_to :user"),
	})
	want := parseReferences(t, root, "user.rb")
	for _, path := range []string{"client.rb", "shop/buyer.rb"} {
		got := parseReferences(t, root, path)
		if got.ClassName != "User" || got.RelPath != want.RelPath || !slices.Equal(describeReferences(got), describeReferences(want)) {
			t.Errorf("%s: %s (%s) %q", path, got.ClassName, got.RelPath, describeReferences(got))
		}
	}
	if _, err := model.ParseReferences(filepath.Join(root, "app/models/size.rb"), root, config.Defaults()); !errors.Is(err, model.ErrNotClass) {
		t.Errorf("err = %v", err)
	}
}

func TestReferences_Polymorphic(t *testing.T) {
	note := class("Note", "belongs_to :notable, polymorphic: true")
	runReferenceCases(t, []referenceCase{
		{"with as", map[string]string{"note.rb": note, "user.rb": class("User", "has_many :notes, as: :notable")}, "", []string{"Note#notable inferred"}},
		{"as in a concern of the parent", map[string]string{"note.rb": note, "user.rb": class("User < Base", ""), "base.rb": class("Base", "include Notable"), "concerns/notable.rb": concern("Notable", "has_many :notes, as: :notable")}, "", []string{"Note#notable inferred"}},
		{"as for a subclass", map[string]string{"note.rb": note, "memo.rb": class("Memo < Note", ""), "user.rb": class("User", "has_many :memos, as: :notable")}, "", []string{"Note#notable inferred"}},
		{"as with hidden options", map[string]string{"note.rb": note, "user.rb": class("User", "has_many :notes, as: :notable, **opts")}, "", []string{"Note#notable unresolved polymorphic", "User#notes unresolved hidden_options"}},
		{"as that can be overridden", map[string]string{"note.rb": note, "user.rb": class("User", "has_many :notes, as: :notable, **opts, class_name: \"Note\"")}, "", []string{"Note#notable unresolved polymorphic"}},
		{"as that is declared again", map[string]string{"note.rb": note, "user.rb": class("User", "has_many :notes, as: :notable\n  has_many :notes")}, "", []string{"Note#notable unresolved polymorphic"}},
		{"hidden options with as", map[string]string{"note.rb": class("Note", "belongs_to :notable, polymorphic: true, **opts"), "user.rb": class("User", "has_many :notes, as: :notable")}, "", []string{"Note#notable ambiguous hidden_options"}},
		{"without as", map[string]string{"note.rb": note}, "", []string{"Note#notable unresolved polymorphic"}},
		{"as for another name", map[string]string{"note.rb": note, "user.rb": class("User", "has_many :notes, as: :other")}, "", []string{"Note#notable unresolved polymorphic"}},
	})
}

func TestReferences_Concern(t *testing.T) {
	owned := concern("Owned", "belongs_to :user")
	files := map[string]string{
		"concerns/owned.rb": owned, "admin/user.rb": class("Admin::User", ""),
		"admin/item.rb": class("Admin::Item", "include Owned"), "item.rb": class("Item", "include Owned"), "part.rb": class("Part < Item", "include Owned"),
	}
	runReferenceCases(t, []referenceCase{
		{"two namespaces", files, "", []string{"Owned[Item]#user inferred"}},
		{"the other namespace", files, "admin/user.rb", []string{"Owned[Admin::Item]#user inferred"}},
		{"through another concern", map[string]string{"concerns/owned.rb": owned, "concerns/sold.rb": "module Sold\n  extend ActiveSupport::Concern\n  include Owned\nend\n", "item.rb": class("Item", "include Sold")}, "", []string{"Owned[Item]#user inferred"}},
		{"not included", map[string]string{"concerns/owned.rb": owned}, "", []string{"Owned#user unresolved not_included"}},
		{"block variable", map[string]string{"concerns/owned.rb": "module Owned\n  extend ActiveSupport::Concern\n  included do |base|\n    base.belongs_to :user\n  end\nend\n", "item.rb": class("Item", "include Owned")}, "", []string{"Owned[Item]#user inferred"}},
	})
}

func TestReferences_InheritedOnce(t *testing.T) {
	runReferenceCases(t, []referenceCase{
		{"declared on the parent", map[string]string{"base.rb": class("Base", "belongs_to :user"), "post.rb": class("Post < Base", ""), "page.rb": class("Page < Base", "")}, "", []string{"Base#user inferred"}},
	})
}

func TestReferences_STI(t *testing.T) {
	files := map[string]string{"admin.rb": class("Admin < User", ""), "post.rb": class("Post", "belongs_to :user\n  belongs_to :admin")}
	runReferenceCases(t, []referenceCase{
		{"parent", files, "", []string{"Post#user inferred"}},
		{"subclass", files, "admin.rb", []string{"Post#admin inferred"}},
	})
}

func TestReferences_NestedClassOwner(t *testing.T) {
	runReferenceCases(t, []referenceCase{
		{"nested", map[string]string{"post.rb": "class Post\n  class Draft\n    belongs_to :user\n  end\n  has_one :user\nend\n"}, "", []string{"Post::Draft#user inferred", "Post#user inferred"}},
	})
}

func TestReferences_HiddenOptions(t *testing.T) {
	runReferenceCases(t, []referenceCase{
		{"splat", map[string]string{"post.rb": class("Post", "belongs_to :user, **opts\n  belongs_to :author, **opts\n  belongs_to :post, **opts\n  belongs_to :x, class_name: \"User\", **opts")}, "",
			[]string{"Post#user ambiguous hidden_options", "Post#x ambiguous hidden_options", "Post#author unresolved hidden_options", "Post#post unresolved hidden_options"}},
		{"order of the options", map[string]string{"post.rb": class("Post", "belongs_to :a, **opts, class_name: \"User\"\n  belongs_to :b, class_name: \"User\", KEY => 1\n  belongs_to :c, class_name: \"Post\", **opts\n  belongs_to :d, *args, class_name: \"User\"")}, "",
			[]string{"Post#a declared", "Post#b ambiguous hidden_options", "Post#d declared", "Post#c unresolved hidden_options"}},
		{"source_type", map[string]string{"post.rb": class("Post", "has_many :a, through: :items, **opts, source_type: \"User\"")}, "", []string{"Post#a ambiguous hidden_options"}},
		{"with_options sets the target", map[string]string{"post.rb": class("Post", "with_options class_name: \"User\" do\n    belongs_to :author\n  end\n  with_options(class_name: \"X\") do |o|\n    o.belongs_to :user\n    belongs_to :user\n  end")}, "",
			[]string{"Post#user ambiguous hidden_options", "Post#user inferred", "Post#author unresolved hidden_options"}},
		{"with_options sets other options", map[string]string{"post.rb": class("Post", "with_options optional: true do |o|\n    o.belongs_to :user\n    other.belongs_to :user\n  end")}, "", []string{"Post#user inferred"}},
		{"nested with_options", map[string]string{"post.rb": class("Post", "with_options opts do |a|\n    a.with_options(optional: true) do |b|\n      b.belongs_to :user\n    end\n  end")}, "", []string{"Post#user ambiguous hidden_options"}},
	})
}

func TestReferences_ComputedName(t *testing.T) {
	root := writeModels(t, map[string]string{"user.rb": class("User", ""), "post.rb": class("Post", "%i[a b].each { |n| belongs_to n, class_name: \"User\" }\n  belongs_to pick(:x)")})
	r := parseReferences(t, root, "user.rb")
	if got, want := describeReferences(r), []string{"Post# declared", "Post# unresolved computed_name"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	text := model.FormatReferences(r, term.Styler{})
	for _, want := range []string{"Post: belongs_to n, class_name: User (app/models/post.rb:2)\n", "Post: belongs_to pick(:x) (app/models/post.rb:3): the name is computed\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing in:\n%s", want, text)
		}
	}
}

func TestReferences_SeveralPerLine(t *testing.T) {
	runReferenceCases(t, []referenceCase{
		{"one line", map[string]string{"post.rb": "class Post; belongs_to :user; self.has_many :users; end\n"}, "", []string{"Post#user inferred", "Post#users inferred"}},
	})
}

func TestReferences_IrregularPlural(t *testing.T) {
	runReferenceCases(t, []referenceCase{
		{"compound", map[string]string{"visited_person.rb": class("VisitedPerson", ""), "post.rb": class("Post", "has_many :visited_people")}, "visited_person.rb", []string{"Post#visited_people inferred"}},
	})
}

func TestReferences_WordItself(t *testing.T) {
	post := class("Post", "has_many :user_data")
	runReferenceCases(t, []referenceCase{
		{"one class", map[string]string{"user_data.rb": class("UserData", ""), "post.rb": post}, "user_data.rb", []string{"Post#user_data inferred"}},
		{"both classes", map[string]string{"user_data.rb": class("UserData", ""), "user_datum.rb": class("UserDatum", ""), "post.rb": post}, "user_data.rb", []string{"Post#user_data ambiguous several_classes"}},
	})
}

func TestReferences_Module(t *testing.T) {
	root := writeModels(t, map[string]string{"concerns/owned.rb": concern("Owned", "belongs_to :user")})
	_, err := model.ParseReferences(filepath.Join(root, "app/models/concerns/owned.rb"), root, config.Defaults())
	if !errors.Is(err, model.ErrNotClass) {
		t.Errorf("err = %v", err)
	}
}

func TestReferences_SyntaxErrors(t *testing.T) {
	root := writeModels(t, map[string]string{"user.rb": class("User", ""), "post.rb": class("Post", "belongs_to :user\n  X = [1")})
	r := parseReferences(t, root, "user.rb")
	if len(r.ReferencedBy) != 1 || len(r.Files) != 2 || filepath.Base(r.Files[0].Path) != "user.rb" || len(r.Files[1].ParseErrors) == 0 {
		t.Errorf("references = %+v", r)
	}
}

func BenchmarkParseReferences(b *testing.B) {
	files := map[string]string{}
	for i := range 500 {
		var sb strings.Builder
		fmt.Fprintf(&sb, "class Model%d < ApplicationRecord\n  include Owned\n", i)
		for j := range 10 {
			fmt.Fprintf(&sb, "  belongs_to :model%d\n  has_many :parts%d, through: :model%d\n  validates :field%d, presence: true\n", (i+j)%500, j, (i+j)%500, j)
		}
		files[fmt.Sprintf("model%d.rb", i)] = sb.String() + "end\n"
	}
	files["concerns/owned.rb"] = concern("Owned", "belongs_to :model0")
	files["application_record.rb"] = class("ApplicationRecord < ActiveRecord::Base", "")
	root := writeModels(b, files)
	b.ReportAllocs()
	for b.Loop() {
		parseReferences(b, root, "model0.rb")
	}
}
