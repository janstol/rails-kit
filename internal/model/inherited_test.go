package model_test

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/source"
	"github.com/janstol/rails-kit/internal/term"
	"github.com/janstol/rails-kit/internal/testutil"
)

// parseInherited writes files, with paths below app/models, and parses the model at modelPath.
func parseInherited(t *testing.T, modelPath string, files map[string]string) *model.Inherited {
	t.Helper()
	return parseInheritedIn(t, t.TempDir(), config.Defaults(), modelPath, files)
}

func parseInheritedIn(t *testing.T, root string, cfg config.Config, modelPath string, files map[string]string) *model.Inherited {
	t.Helper()
	models := config.ResolvePath(root, cfg.ModelsPath)
	for name, content := range files {
		testutil.WriteFile(t, filepath.Join(models, filepath.FromSlash(name)), content)
	}
	in, err := model.ParseInherited(filepath.Join(models, filepath.FromSlash(modelPath)), root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func allEntries(s *model.Summary) []string {
	var entries []string
	if s.TableName != "" {
		entries = append(entries, "table "+s.TableName)
	}
	for _, list := range [][]string{s.Concerns, s.Assocs, s.Valids, s.Scopes, s.Callbacks, s.Enums, s.Delegates} {
		for _, entry := range list {
			entries = append(entries, strings.TrimSpace(entry))
		}
	}
	return entries
}

// describe renders the sources as "Name < Parent (file): entries" or "Name by Includers (file): entries", and the unresolved ones as "kind Name of Referrer: reason".
func describe(in *model.Inherited) []string {
	var lines []string
	for _, s := range in.Sources {
		line := s.Summary.ClassName
		if s.Kind == model.KindParent && s.Summary.ParentClass != "" {
			line += " < " + s.Summary.ParentClass
		} else if s.Kind == model.KindConcern {
			line += " by " + strings.Join(s.IncludedBy, ", ")
		}
		line += " (" + strings.TrimPrefix(s.Summary.RelPath, "app/models/") + ")"
		if entries := allEntries(s.Summary); len(entries) > 0 {
			line += ": " + strings.Join(entries, "; ")
		}
		lines = append(lines, line)
	}
	for _, u := range in.Unresolved {
		lines = append(lines, string(u.Kind)+" "+u.Name+" of "+u.ReferencedBy+": "+string(u.Reason))
	}
	return lines
}

func concern(name, body string) string {
	return "module " + name + "\n  extend ActiveSupport::Concern\n  included do\n    " + body + "\n  end\nend\n"
}

func TestParseInherited(t *testing.T) {
	const (
		topBase   = "class Base\n  has_many :tops\nend\n"
		adminBase = "class Admin::Base\n  has_many :admins\nend\n"
	)
	tests := []struct {
		name  string
		model string
		files map[string]string
		want  []string
	}{
		// Lookup of the parent class.
		{"nested statements search the namespace", "admin/order.rb", map[string]string{
			"admin/order.rb": "module Admin\n  class Order < Base\n  end\nend\n", "base.rb": topBase, "admin/base.rb": adminBase,
		}, []string{"Admin::Base (admin/base.rb): has_many :admins"}},
		{"compact name does not open the namespace", "admin/order.rb", map[string]string{
			"admin/order.rb": "class Admin::Order < Base\nend\n", "base.rb": topBase, "admin/base.rb": adminBase,
		}, []string{"Base (base.rb): has_many :tops"}},
		{"compact name without a parent at the top level", "admin/order.rb", map[string]string{
			"admin/order.rb": "class Admin::Order < Base\nend\n", "admin/base.rb": adminBase,
		}, []string{"parent Base of Admin::Order: not_found"}},
		{"compact module is one level", "outer/deep/c.rb", map[string]string{
			"outer/deep/c.rb": "module Outer::Deep\n  class C < Base\n  end\nend\n", "outer/base.rb": "class Outer::Base\nend\n", "base.rb": topBase,
		}, []string{"Base (base.rb): has_many :tops"}},
		{"leading colons", "admin/order.rb", map[string]string{
			"admin/order.rb": "module Admin\n  class Order < ::Base\n  end\nend\n", "base.rb": topBase, "admin/base.rb": adminBase,
		}, []string{"Base (base.rb): has_many :tops"}},
		{"namespaced parent", "order.rb", map[string]string{
			"order.rb": "class Order < Admin::Base\nend\n", "admin/base.rb": adminBase,
		}, []string{"Admin::Base (admin/base.rb): has_many :admins"}},
		{"no fallback to an outer namespace", "admin/item.rb", map[string]string{
			"admin/item.rb": "module Admin\n  class Item < Order::Thing\n  end\nend\n", "admin/order.rb": "class Admin::Order\nend\n",
			"order.rb": "class Order\nend\n", "order/thing.rb": "class Order::Thing\nend\n",
		}, []string{"parent Order::Thing of Admin::Item: not_found"}},
		{"parent with the same name", "admin/order.rb", map[string]string{
			"admin/order.rb": "module Admin\n  class Order < Order\n  end\nend\n", "order.rb": "class Order\n  has_many :items\nend\n",
		}, []string{"Order (order.rb): has_many :items"}},
		{"parent inside a class with the same name", "admin/order.rb", map[string]string{
			"admin/order.rb": "module Admin\n  class Order < Order::Base\n  end\nend\n", "order.rb": "class Order\n  class Base\n    has_many :items\n  end\nend\n",
		}, []string{"Order::Base (order.rb): has_many :items"}},
		{"autoloaded class with the short name of its parent", "admin/deep/base.rb", map[string]string{
			"admin/deep/base.rb": "module Admin\n  module Deep\n    class Base < Base\n    end\n  end\nend\n", "base.rb": topBase, "admin/base.rb": adminBase,
		}, []string{"Base (base.rb): has_many :tops"}},
		{"autoloaded class with the short name of its parent, which is only in an outer namespace", "admin/deep/base.rb", map[string]string{
			"admin/deep/base.rb": "module Admin\n  module Deep\n    class Base < Base\n    end\n  end\nend\n", "admin/base.rb": adminBase,
		}, []string{"parent Base of Admin::Deep::Base: not_found"}},
		{"autoloaded class with the short name of its parent's namespace", "admin/deep/base.rb", map[string]string{
			"admin/deep/base.rb": "module Admin\n  module Deep\n    class Base < Base::Core\n    end\n  end\nend\n", "base.rb": topBase, "admin/base.rb": "class Admin::Base\n  class Core\n  end\nend\n",
		}, []string{"parent Base::Core of Admin::Deep::Base: not_found"}},
		{"another short name in the same place", "admin/deep/order.rb", map[string]string{
			"admin/deep/order.rb": "module Admin\n  module Deep\n    class Order < Base\n    end\n  end\nend\n", "base.rb": topBase, "admin/base.rb": adminBase,
		}, []string{"Admin::Base (admin/base.rb): has_many :admins"}},
		{"same short name with a compact name inside a module", "admin/deep/base.rb", map[string]string{
			"admin/deep/base.rb": "module Admin\n  class Deep::Base < Base\n  end\nend\n", "base.rb": topBase, "admin/base.rb": adminBase,
		}, []string{"Admin::Base (admin/base.rb): has_many :admins"}},
		{"same short name in the file of the namespace", "order.rb", map[string]string{
			"order.rb": "class Order < Admin::Deep::Base\nend\n", "admin/deep.rb": "module Admin\n  module Deep\n    class Base < Base\n    end\n  end\nend\n", "base.rb": topBase, "admin/base.rb": adminBase,
		}, []string{"Admin::Deep::Base < Base (admin/deep.rb)", "Admin::Base (admin/base.rb): has_many :admins"}},
		{"same short name with a custom inflection", "oauth/deep/base.rb", map[string]string{
			"oauth/deep/base.rb": "module OAuth\n  module Deep\n    class Base < Base\n    end\n  end\nend\n", "oauth/base.rb": "class OAuth::Base\nend\n", "base.rb": topBase,
		}, []string{"Base (base.rb): has_many :tops"}},
		{"same short name in a collapsed directory", "admin/deep/models/base.rb", map[string]string{
			"admin/deep/models/base.rb": "module Admin\n  module Deep\n    class Base < Base\n    end\n  end\nend\n", "base.rb": topBase, "admin/base.rb": adminBase,
		}, []string{"Base (base.rb): has_many :tops"}},
		{"custom inflection", "oauth/order.rb", map[string]string{
			"oauth/order.rb": "module OAuth\n  class Order < Base\n  end\nend\n", "oauth/base.rb": "class OAuth::Base\n  has_many :tokens\nend\n", "base.rb": topBase,
		}, []string{"OAuth::Base (oauth/base.rb): has_many :tokens"}},
		{"namespace reopened around the class", "user/vip.rb", map[string]string{
			"user/vip.rb": "class User\n  class Vip < User\n  end\nend\n", "user.rb": "class User\n  has_many :posts\nend\n",
		}, []string{"User (user.rb): has_many :posts"}},
		{"parent nested in another file", "order.rb", map[string]string{
			"order.rb": "class Order < User::Base\nend\n",
			"user.rb":  "class User\n  has_many :posts\n  class Base\n    self.table_name = \"bases\"\n  end\nend\n",
		}, []string{"User::Base (user.rb): table bases"}},
		{"acronym in the path of the model", "api/order.rb", map[string]string{
			"api/order.rb": "module API\n  class Order < Base\n    include Tagged\n  end\nend\n", "api/base.rb": "class API::Base\nend\n", "tagged.rb": concern("Tagged", "has_many :tags"),
		}, []string{"Tagged by Api::Order (tagged.rb): has_many :tags", "API::Base (api/base.rb)"}},

		// Lookup of included modules.
		{"concern in the namespace of the class", "user.rb", map[string]string{
			"user.rb": "class User\n  include Searchable\nend\n", "user/searchable.rb": concern("User::Searchable", "scope :inner, -> { all }"), "concerns/searchable.rb": concern("Searchable", "scope :outer, -> { all }"),
		}, []string{"User::Searchable by User (user/searchable.rb): inner"}},
		{"concern in the namespace of the parent", "admin.rb", map[string]string{
			"admin.rb": "class Admin < User\n  include Searchable\nend\n", "user.rb": "class User\nend\n", "user/searchable.rb": concern("User::Searchable", "scope :inner, -> { all }"), "concerns/searchable.rb": concern("Searchable", "scope :outer, -> { all }"),
		}, []string{"User::Searchable by Admin (user/searchable.rb): inner", "User (user.rb)"}},
		{"concern nested in the file of the parent", "admin.rb", map[string]string{
			"admin.rb": "class Admin < User\n  include Searchable\nend\n", "user.rb": "class User\n  has_many :posts\n  " + concern("Searchable", "scope :inner, -> { all }") + "end\n",
		}, []string{"User::Searchable by Admin (user.rb): inner", "User (user.rb): has_many :posts"}},
		{"namespace of a concern", "user.rb", map[string]string{
			"user.rb": "class User\n  include Taggable\nend\n", "concerns/taggable.rb": concern("Taggable", "include Names"), "concerns/taggable/names.rb": concern("Taggable::Names", "has_many :names"),
		}, []string{"Taggable by User (concerns/taggable.rb): Names", "Taggable::Names by Taggable (concerns/taggable/names.rb): has_many :names"}},
		{"concern in another app directory", "user.rb", map[string]string{
			"user.rb": "class User\n  include Exportable, Loud\nend\n", "../services/exportable.rb": concern("Exportable", "has_many :exports"), "../mailers/concerns/loud.rb": concern("Loud", "has_many :mails"),
		}, []string{"Exportable by User (app/services/exportable.rb): has_many :exports", "Loud by User (app/mailers/concerns/loud.rb): has_many :mails"}},

		// Declarations in the model's own file are already listed there.
		{"module and parent in the same file", "user.rb", map[string]string{
			"user.rb":       "class Base < Account\nend\nclass User < Base\n  " + concern("Local", "include Tagged") + "  include Local\nend\n",
			"account.rb":    "class Account\n  has_many :users\nend\n",
			"tagged.rb":     concern("Tagged", "has_many :tags"),
			"user/local.rb": "# never read\n",
		}, []string{"Tagged by User::Local (tagged.rb): has_many :tags", "Account (account.rb): has_many :users"}},

		// No wrong matches.
		{"same file name in another namespace", "order.rb", map[string]string{
			"order.rb": "class Order < Base\nend\n", "admin/base.rb": adminBase,
		}, []string{"parent Base of Order: not_found"}},
		{"file defines another constant", "admin/order.rb", map[string]string{
			"admin/order.rb": "module Admin\n  class Order < Base\n  end\nend\n", "admin/base.rb": "class Admin::Other\nend\n", "base.rb": topBase,
		}, []string{"parent Base of Admin::Order: not_found"}},
		{"class where a module is expected", "order.rb", map[string]string{
			"order.rb": "class Order\n  include Base\nend\n", "base.rb": topBase,
		}, []string{"concern Base of Order: not_found"}},
		{"module where a class is expected", "order.rb", map[string]string{
			"order.rb": "class Order < Tagged\nend\n", "tagged.rb": concern("Tagged", "has_many :tags"),
		}, []string{"parent Tagged of Order: not_found"}},
		{"concerns is not a namespace", "order.rb", map[string]string{
			"order.rb": "class Order\n  include Concerns::Tagged\nend\n", "concerns/tagged.rb": concern("Tagged", "has_many :tags"),
		}, []string{"concern Concerns::Tagged of Order: not_found"}},
		{"directory without source", "order.rb", map[string]string{
			"order.rb": "class Order\n  include Admin\nend\n", "admin/base.rb": adminBase,
		}, []string{"concern Admin of Order: not_found"}},

		// What counts as a declaration.
		{"included hook of a plain module", "order.rb", map[string]string{
			"order.rb": "class Order\n  include Tagged\nend\n",
			"tagged.rb": "module Tagged\n  def self.included(base)\n    base.extend ClassMethods\n    base.class_eval do\n      has_many :tags\n      include Named\n    end\n" +
				"    base.instance_eval do\n      before_save :tag\n    end\n  end\nend\n",
			"named.rb": concern("Named", "validates :name, presence: true"),
		}, []string{"Tagged by Order (tagged.rb): Named; has_many :tags; before_save :tag", "Named by Tagged (named.rb): validates :name, presence"}},
		{"concern that includes another one", "order.rb", map[string]string{
			"order.rb": "class Order\n  include Outer\nend\n", "outer.rb": "module Outer\n  extend ActiveSupport::Concern\n  include Inner\nend\n", "inner.rb": concern("Inner", "has_many :inners"),
		}, []string{"Outer by Order (outer.rb): Inner", "Inner by Outer (inner.rb): has_many :inners"}},
		{"plain module that includes a concern", "order.rb", map[string]string{
			"order.rb": "class Order\n  include Outer\nend\n", "outer.rb": "module Outer\n  include Inner\nend\n", "inner.rb": concern("Inner", "has_many :inners"),
		}, []string{"Outer by Order (outer.rb)"}},
		{"several modules", "order.rb", map[string]string{
			"order.rb": "class Order\n  include A, B\n  include C; include D\nend\n", "a.rb": "module A\nend\n", "b.rb": "module B\nend\n", "c.rb": "module C\nend\n", "d.rb": "module D\nend\n",
		}, []string{"A by Order (a.rb)", "B by Order (b.rb)", "C by Order (c.rb)", "D by Order (d.rb)"}},
		{"nothing outside the included block", "order.rb", map[string]string{
			"order.rb": "class Order\n  include Tagged\nend\n",
			"tagged.rb": "module Tagged\n  extend ActiveSupport::Concern\n  has_many :wrong\n  class_methods do\n    include Missing\n    def x\n      validates :y\n    end\n  end\n" +
				"  prepended do\n    has_many :prepended\n  end\n  module ClassMethods\n    include Missing\n  end\n  class Row\n    include Missing\n    has_many :rows\n  end\nend\n",
		}, []string{"Tagged by Order (tagged.rb)"}},
		{"methods and nested classes of a parent", "vip.rb", map[string]string{
			"vip.rb": "class Vip < User\nend\n",
			"user.rb": "class User\n  with_options dependent: :destroy do\n    has_many :posts\n  end\n  def load\n    validates :x\n  end\n  class Row\n    include Missing\n    has_many :rows\n  end\n" +
				"  class << self\n    include Missing\n    delegate :first, to: :all\n  end\nend\n",
		}, []string{"User (user.rb): has_many :posts; delegate :first, to: :all"}},
		{"includes of nested classes of the model", "order.rb", map[string]string{
			"order.rb": "class Order\n  class Row\n    include Missing\n  end\n  class << self\n    include Missing\n  end\nend\n",
		}, nil},
		{"concern as the model", "concerns/outer.rb", map[string]string{
			"concerns/outer.rb": concern("Outer", "include Inner, Outer"), "concerns/inner.rb": concern("Inner", "has_many :inners"),
		}, []string{"Inner by Concerns::Outer (concerns/inner.rb): has_many :inners"}},

		// Repeated includes.
		{"included by parent and child", "admin.rb", map[string]string{
			"admin.rb": "class Admin < User\n  include Tagged\n  include Tagged\n  include Own\nend\n", "user.rb": "class User < Account\n  include Tagged\nend\n", "account.rb": "class Account\nend\n",
			"tagged.rb": concern("Tagged", "has_many :tags"), "own.rb": "module Own\nend\n",
		}, []string{"Own by Admin (own.rb)", "User < Account (user.rb): Tagged", "Tagged by User, Admin (tagged.rb): has_many :tags", "Account (account.rb)"}},
		{"included by two concerns", "order.rb", map[string]string{
			"order.rb": "class Order\n  include A, B\nend\n", "a.rb": concern("A", "include Tagged"), "b.rb": concern("B", "include Tagged"), "tagged.rb": concern("Tagged", "has_many :tags"),
		}, []string{"A by Order (a.rb): Tagged", "Tagged by A, B (tagged.rb): has_many :tags", "B by Order (b.rb): Tagged"}},
		{"unresolved twice", "order.rb", map[string]string{
			"order.rb": "class Order\n  include Gem::A, A\n  include Gem::A\nend\n", "a.rb": concern("A", "include Gem::A"),
		}, []string{"A by Order (a.rb): Gem::A", "concern Gem::A of Order: not_found", "concern Gem::A of A: not_found"}},

		// Cycles.
		{"parents", "a.rb", map[string]string{
			"a.rb": "class A < B\nend\n", "b.rb": "class B < A\nend\n",
		}, []string{"B < A (b.rb)", "parent A of B: cycle"}},
		{"concerns that include each other", "order.rb", map[string]string{
			"order.rb": "class Order\n  include A\nend\n", "a.rb": concern("A", "include B"), "b.rb": concern("B", "include A"),
		}, []string{"A by Order, B (a.rb): B", "B by A (b.rb): A"}},
		{"concern that includes itself", "order.rb", map[string]string{
			"order.rb": "class Order\n  include A\nend\n", "a.rb": concern("A", "include A"),
		}, []string{"A by Order, A (a.rb): A"}},

		// Ends of the chain.
		{"Rails constants", "order.rb", map[string]string{
			"order.rb": "class Order < ApplicationRecord\n  include ActiveModel::Dirty, Comparable\nend\n", "application_record.rb": "class ApplicationRecord < ActiveRecord::Base\n  self.abstract_class = true\nend\n",
		}, []string{"ApplicationRecord < ActiveRecord::Base (application_record.rb)"}},
		{"gem constants", "order.rb", map[string]string{
			"order.rb": "class Order < Spree::Order\n  include Devise::Models::Authenticatable\nend\n",
		}, []string{"concern Devise::Models::Authenticatable of Order: not_found", "parent Spree::Order of Order: not_found"}},
		{"dynamic parent", "order.rb", map[string]string{
			"order.rb": "class Order < Struct.new(:a,\n    :b)\nend\n",
		}, []string{"parent Struct.new(:a, :b) of Order: dynamic"}},
		{"dynamic modules", "order.rb", map[string]string{
			"order.rb": "class Order\n  include Uploader::Attachment(:image), *MODULES\nend\n",
		}, []string{"concern Uploader::Attachment(:image) of Order: dynamic", "concern *MODULES of Order: dynamic"}},
		{"assigned constants", "order.rb", map[string]string{
			"order.rb": "class Order < Base\n  Local = Module.new\n  include Local\nend\n", "base.rb": "Base = Class.new(ApplicationRecord) do\n  has_many :x\nend\n",
		}, []string{"concern Local of Order: dynamic", "parent Base of Order: dynamic"}},

		{"Class.new in a parent", "admin.rb", map[string]string{
			"admin.rb": "class Admin < User\nend\n", "user.rb": "class User\n  self.table_name = \"people\"\n  Row = Class.new(Base) do\n    self.table_name = \"rows\"\n    has_many :cells\n  end\n  has_many :posts\nend\n",
		}, []string{"User (user.rb): table people; has_many :posts"}},

		{"class_eval on another class in a parent", "admin.rb", map[string]string{
			"admin.rb": "class Admin < User\nend\n", "user.rb": "class User\n  self.table_name = \"people\"\n  Row.class_eval do\n    self.table_name = \"rows\"\n    has_many :cells\n  end\n  User.class_eval do\n    has_many :posts\n  end\nend\n",
		}, []string{"User (user.rb): table people; has_many :posts"}},

		{"class_eval on another class in a concern", "order.rb", map[string]string{
			"order.rb": "class Order\n  include A, B\nend\n",
			"a.rb":     "module A\n  extend ActiveSupport::Concern\n  included do |base|\n    base.class_eval do\n      has_many :a\n    end\n    Other.class_eval do\n      has_many :x\n    end\n  end\nend\n",
			"b.rb":     "module B\n  def self.included(base)\n    base.class_eval do\n      has_many :b\n      Other.class_eval do\n        has_many :x\n      end\n    end\n  end\nend\n",
		}, []string{"A by Order (a.rb): has_many :a", "B by Order (b.rb): has_many :b"}},

		{"redefined association and table name", "admin.rb", map[string]string{
			"admin.rb": "class Admin < User\n  has_many :posts\nend\n", "user.rb": "class User\n  self.table_name = \"people\"\n  has_many :posts, dependent: :destroy\nend\n",
		}, []string{"User (user.rb): table people; has_many :posts, dependent: destroy"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := parseInherited(t, tt.model, tt.files)
			if got := describe(in); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(tt.want, "\n  "))
			}
		})
	}
}

func TestParseInherited_ModelIsUnchanged(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"admin.rb": "class Admin < ::User\n  include A, Comparable\n  has_many :posts\n  class Row\n    has_many :rows\n  end\n  def x; end\nend\n",
		"user.rb":  "class User\n  self.table_name = \"people\"\nend\n",
	}
	in := parseInheritedIn(t, root, config.Defaults(), "admin.rb", files)
	plain, err := model.Parse(filepath.Join(root, "app", "models", "admin.rb"), root, "app/models")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in.Model, plain) {
		t.Errorf("got  %+v\nwant %+v", in.Model, plain)
	}
}

func TestParseInherited_ConfiguredPaths(t *testing.T) {
	files := map[string]string{"order.rb": "class Order < Base\n  include Tagged\nend\n", "base.rb": "class Base\nend\n"}
	want := []string{"Tagged", "Base"}

	check := func(t *testing.T, cfg config.Config) {
		t.Helper()
		root := t.TempDir()
		testutil.WriteFile(t, filepath.Join(config.ResolvePath(root, cfg.ModelConcernsPath), "tagged.rb"), concern("Tagged", "has_many :tags"))
		in := parseInheritedIn(t, root, cfg, "order.rb", files)
		var got []string
		for _, s := range in.Sources {
			got = append(got, s.Summary.ClassName)
		}
		if !reflect.DeepEqual(got, want) || len(in.Unresolved) > 0 {
			t.Errorf("got %q, unresolved %v", got, in.Unresolved)
		}
	}

	cfg := config.Defaults()
	cfg.ModelsPath, cfg.ModelConcernsPath = "domain/models", "domain/shared"
	t.Run("relative", func(t *testing.T) { check(t, cfg) })
	cfg.ModelsPath, cfg.ModelConcernsPath = filepath.Join(t.TempDir(), "models"), filepath.Join(t.TempDir(), "shared")
	t.Run("absolute", func(t *testing.T) { check(t, cfg) })
}

func TestParseInherited_Unreadable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs file permissions")
	}
	root := t.TempDir()
	path := filepath.Join(root, "app", "models", "user.rb")
	testutil.WriteFile(t, path, "class User\nend\n")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	in := parseInheritedIn(t, root, config.Defaults(), "admin.rb", map[string]string{"admin.rb": "class Admin < User\nend\n"})
	if got, want := describe(in), []string{"parent User of Admin: unreadable"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if _, err := model.ParseInherited(path, root, config.Defaults()); err == nil {
		t.Error("expected an error for an unreadable model")
	}
}

func TestParseInherited_SyntaxErrors(t *testing.T) {
	in := parseInherited(t, "admin.rb", map[string]string{
		"admin.rb":  "class Admin < User\n  include Tagged, Lost\nend\n",
		"user.rb":   "class User\n  has_many :posts\n  X = [1\nend\n",
		"tagged.rb": "module Tagged\n  extend ActiveSupport::Concern\n  included do\n    has_many :tags\n    X = [1\n  end\nend\n",
		"lost.rb":   "module Other\n  X = [1\nend\n",
	})
	want := []string{"Tagged by Admin (tagged.rb): has_many :tags", "User (user.rb): has_many :posts", "concern Lost of Admin: not_found"}
	if got := describe(in); !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	broken := map[string]bool{}
	for _, file := range in.Files {
		if name := filepath.Base(file.Path); broken[name] {
			t.Errorf("%s is listed twice", name)
		} else {
			broken[name] = len(file.ParseErrors) > 0
		}
	}
	if want := map[string]bool{"admin.rb": false, "user.rb": true, "tagged.rb": true, "lost.rb": true}; !reflect.DeepEqual(broken, want) {
		t.Errorf("files with syntax errors = %v, want %v", broken, want)
	}
}

func TestParseInherited_LocationsAndMethods(t *testing.T) {
	in := parseInherited(t, "admin.rb", map[string]string{
		"admin.rb": "class Admin < User\n  include User::Tagged\nend\n",
		"user.rb":  "class Helper\n  def wrong; end\nend\nclass User\n  has_many :posts\n  def name; end\n  " + concern("Tagged", "has_many :tags") + "end\n",
	})
	var got []string
	for _, s := range in.Sources {
		for _, l := range [][]source.Location{s.Summary.Locations.Assocs, s.Summary.Locations.Methods} {
			for _, location := range l {
				if location.Path != s.Summary.RelPath {
					t.Errorf("path = %q, want %q", location.Path, s.Summary.RelPath)
				}
				got = append(got, s.Summary.ClassName+" "+location.Lines())
			}
		}
	}
	if want := []string{"User::Tagged line 10", "User line 5", "User line 6"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestFormatInherited(t *testing.T) {
	files := map[string]string{
		"admin.rb":              "class Admin < User\n  include Auditable\nend\n",
		"auditable.rb":          concern("Auditable", "after_create :log"),
		"user.rb":               "class User < ApplicationRecord\n  include Gem::Slugged\n  def name; end\nend\n",
		"application_record.rb": "class ApplicationRecord < Struct.new(:a)\nend\n",
	}
	const line = "========================================\n"
	in := parseInherited(t, "admin.rb", files)
	want := "Admin < User (app/models/admin.rb)\n" + line + "\nConcerns:\n  Auditable\n\n" +
		"Auditable, included by Admin (app/models/auditable.rb)\n" + line + "\nCallbacks:\n  after_create :log\n\n" +
		"User < ApplicationRecord (app/models/user.rb)\n" + line + "\nConcerns:\n  Gem::Slugged\n\n" +
		"ApplicationRecord (app/models/application_record.rb)\n" + line + "\n  (no declarations)\n\n" +
		"Not followed:\n  Gem::Slugged, included by User: not found in the project\n  Struct.new(:a), parent of ApplicationRecord: defined dynamically\n\n"
	if got := model.FormatInherited(in, false, term.Styler{}); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := model.FormatInherited(in, true, term.Styler{}); !strings.Contains(got, "after_create :log (line 4)") || !strings.Contains(got, "Methods:\n  name (line 3)") {
		t.Errorf("locations missing in\n%s", got)
	}
}
