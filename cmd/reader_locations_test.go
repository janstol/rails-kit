package cmd

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/janstol/rails-kit/internal/source"
	"github.com/janstol/rails-kit/internal/testutil"
)

// readerLocationCases has a file for each reader. The lines are those expected for each field, in the order of its entries.
var readerLocationCases = []struct {
	cmd   *cobra.Command
	path  string
	src   string
	lines map[string]string
}{
	{controllersCmd, "app/controllers/example_controller.rb", `class ExampleController < ApplicationController
  include Trackable, Searchable
  layout "old"
  before_action :load,
    only: [:show]
  rescue_from NotFound do |e|
    head 404
  end
  helper_method :a, :b
  layout "new"
  respond_to :html,
    :json

  def show
  end

  public def edit
  end

  private

  def example_params
    params
      .require(:example)
      .permit(:name)
  end
end
`, map[string]string{"concerns": "2 2", "layout": "10", "filters": "4-5", "rescue_from": "6-8", "helper_methods": "9 9", "respond_to": "11-12 11-12", "actions": "14-15 17-18", "strong_params": "23-25"}},
	{mailersCmd, "app/mailers/example_mailer.rb", `class ExampleMailer < ApplicationMailer
  include Trackable
  default from: "a@example.com",
    to: "b@example.com"
  layout "mailer"

  def welcome
    attachments["a.pdf"] =
      File.read("a.pdf")
    attachments.inline["b.png"] = "b"
    mail
  end
end
`, map[string]string{"concerns": "2", "default": "3-4 3-4", "layout": "5", "attachments": "8-9 10", "methods": "7-12"}},
	{jobsCmd, "app/jobs/example_job.rb", `class ExampleJob < ApplicationJob
  include Trackable
  queue_as :low
  queue_as do
    :high
  end
  retry_on Timeout,
    wait: 5
  discard_on(Gone) { |job| job }

  def perform
  end
end
`, map[string]string{"concerns": "2", "queue": "4-6", "retry_on": "7-8", "discard_on": "9", "methods": "11-12"}},
	{servicesCmd, "app/services/example.rb", `class Example
  include Trackable
  LIMITS = [
    1
  ].freeze

  class << self
    def call
    end
  end

  def run = 1
  QUERY = <<~SQL.freeze
    SELECT 1
  SQL
  def query = <<~SQL
    SELECT 2
  SQL
end
`, map[string]string{"concerns": "2", "constants": "3-5 13-15", "methods": "8-9 12 16-18"}},
	{helpersCmd, "app/helpers/example_helper.rb", `module ExampleHelper
  include Trackable
  SIZE = 1

  def badge(
    user
  )
  end

  def self.reset
  end
end
`, map[string]string{"concerns": "2", "constants": "3", "methods": "5-8 10-11"}},
	{datagridsCmd, "app/datagrids/example_datagrid.rb", `class ExampleDatagrid < BaseDatagrid
  include Trackable
  decorate { ExampleDecorator }
  scope do
    Example.all
  end
  filter :name
  column(:name) do |row|
    row.name
  end
  column_actions

  def assets
  end
end
`, map[string]string{"concerns": "2", "decorate": "3", "scope": "4-6", "filters": "7", "columns": "8-10", "macros": "11", "methods": "13-14"}},
	{decoratorsCmd, "app/decorators/example_decorator.rb", `class ExampleDecorator < Draper::Decorator
  include Trackable
  SIZE = 1
  delegate :name,
    to: :object

  def title
  end
end
`, map[string]string{"concerns": "2", "constants": "3", "macros": "4-5", "methods": "7-8"}},
	{validatorsCmd, "app/validators/example_validator.rb", `class ExampleValidator < ActiveModel::Validator
  include Trackable
  FORMAT = /a/
  attr_reader :name

  def validate(record)
  end
end
`, map[string]string{"concerns": "2", "constants": "3", "macros": "4", "methods": "6-7"}},
	{presentersCmd, "app/presenters/example_presenter.rb", `class ExamplePresenter
  include Trackable
  SIZE = 1
  attr_reader :name,
    :email
  delegate :id, to: :name

  def title
  end
end
`, map[string]string{"concerns": "2", "constants": "3", "attributes": "4-5", "macros": "6", "methods": "8-9"}},
	{formersCmd, "app/formers/example_former.rb", `class ExampleFormer
  include ActiveModel::Model
  SIZE = 1
  attr_accessor :name
  validates :name,
    presence: true
  delegate :id, to: :name

  def save
  end
end
`, map[string]string{"concerns": "2", "constants": "3", "attributes": "4", "validations": "5-6", "macros": "7", "methods": "9-10"}},
	{concernsCmd, "app/models/concerns/example.rb", `module Example
  included do
    def one
    end
  end

  class_methods do
    def two(
      a
    )
    end
  end

  def three
  end
end
`, map[string]string{"methods": "3-4 14-15", "class_methods": "8-11"}},
}

// readerData runs a reader and returns its JSON fields.
func readerData(t *testing.T, cmd *cobra.Command, root, name string) map[string]json.RawMessage {
	t.Helper()
	out, _, err := runCmdForTestJSON(t, cmd, root, []string{name})
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]json.RawMessage
	unwrapJSONEnvelope(t, out, cmd.Name(), &data)
	return data
}

// locationLists decodes the locations. A single one becomes a list of one.
func locationLists(t *testing.T, raw json.RawMessage) map[string][]source.Location {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("locations = %s: %v", raw, err)
	}
	lists := map[string][]source.Location{}
	for key, value := range fields {
		var list []source.Location
		if value[0] == '{' {
			value = slices.Concat([]byte("["), value, []byte("]"))
		}
		if err := json.Unmarshal(value, &list); err != nil {
			t.Fatal(err)
		}
		lists[key] = list
	}
	return lists
}

func TestReadersLocations(t *testing.T) {
	for _, tc := range readerLocationCases {
		for _, newline := range []string{"\n", "\r\n"} {
			t.Run(tc.cmd.Name()+map[string]string{"\n": "", "\r\n": "_crlf"}[newline], func(t *testing.T) {
				applyGoldenFlags(t, tc.cmd, map[string]string{"locations": "true"})
				root := writeWarningsRoot(t, map[string]string{tc.path: strings.ReplaceAll(tc.src, "\n", newline)})
				// The JSON run keeps JSON output on until the end of the test, so the text comes first.
				text, _, err := runCmdForTest(t, tc.cmd, root, []string{"example"})
				if err != nil {
					t.Fatal(err)
				}
				data := readerData(t, tc.cmd, root, "example")
				lists := locationLists(t, data["locations"])
				got := map[string]string{}
				for key, list := range lists {
					var lines []string
					for _, l := range list {
						if l.Path != tc.path {
							t.Errorf("%s: path = %q, want %q", key, l.Path, tc.path)
						}
						lines = append(lines, strings.TrimPrefix(strings.TrimPrefix(l.Lines(), "lines "), "line "))
					}
					got[key] = strings.Join(lines, " ")

					var value any
					if err := json.Unmarshal(data[key], &value); err != nil {
						t.Fatalf("%s has locations but no value: %v", key, err)
					}
					if entries, ok := value.([]any); ok && len(entries) != len(list) {
						t.Errorf("%s: %d entries, %d locations", key, len(entries), len(list))
					}
				}
				if !maps.Equal(got, tc.lines) {
					t.Errorf("lines = %v, want %v", got, tc.lines)
				}
				for key, list := range lists {
					for _, l := range list {
						if !strings.Contains(text, " ("+l.Lines()+")\n") {
							t.Errorf("%s: no %q in %s", key, l.Lines(), text)
						}
					}
				}
			})
		}
	}
}

func TestReadersDefaultOutputHasNoLocations(t *testing.T) {
	for _, tc := range readerLocationCases {
		t.Run(tc.cmd.Name(), func(t *testing.T) {
			root := writeWarningsRoot(t, map[string]string{tc.path: tc.src})
			out, _, err := runCmdForTest(t, tc.cmd, root, []string{"example"})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out, "(line") {
				t.Errorf("out = %s", out)
			}
			if data := readerData(t, tc.cmd, root, "example"); data["locations"] != nil {
				t.Errorf("locations = %s", data["locations"])
			}
		})
	}
}

func TestReadersLocationsWithoutEntries(t *testing.T) {
	for _, tc := range readerLocationCases {
		t.Run(tc.cmd.Name(), func(t *testing.T) {
			applyGoldenFlags(t, tc.cmd, map[string]string{"locations": "true"})
			root := writeWarningsRoot(t, map[string]string{tc.path: "# empty\n"})
			if got := string(readerData(t, tc.cmd, root, "example")["locations"]); got != "{}" {
				t.Errorf("locations = %s, want {}", got)
			}
		})
	}
}

func TestReadersLocationsNeedName(t *testing.T) {
	const message = "--locations needs a name"
	for _, tc := range readerLocationCases {
		t.Run(tc.cmd.Name(), func(t *testing.T) {
			applyGoldenFlags(t, tc.cmd, map[string]string{"locations": "true"})
			// There is no Rails root here, so the check has to come first.
			root := t.TempDir()
			stdout, stderr, exitCode := runTopLevelForTest(t, []string{"--root", root, tc.cmd.Name(), "--locations"})
			if exitCode != 1 || stdout != "" || stderr != "Error: "+message+"\n" {
				t.Errorf("exit = %d, stdout = %q, stderr = %q", exitCode, stdout, stderr)
			}
			stdout, stderr, exitCode = runTopLevelForTest(t, []string{"--root", root, "--json", tc.cmd.Name(), "--locations"})
			assertJSONErrorEnvelope(t, stdout, stderr, exitCode, tc.cmd.Name(), codeInvalidArgument)
			if !strings.Contains(stderr, message) {
				t.Errorf("stderr = %s", stderr)
			}
		})
	}
}

func TestReadersLocationsConfiguredRoot(t *testing.T) {
	external := filepath.ToSlash(t.TempDir())
	cases := []struct {
		name, setting, dir, file, src, pathField, key string
		cmd                                           *cobra.Command
	}{
		{"controllers", "controllers_path", "engine/controllers", "example_controller.rb", "class ExampleController\n  def show\n  end\nend\n", "rel_path", "actions", controllersCmd},
		{"concerns", "model_concerns_path", "engine/concerns", "example.rb", "module Example\n  def show\n  end\nend\n", "path", "methods", concernsCmd},
	}
	for _, tc := range cases {
		for _, inside := range []bool{true, false} {
			name, dir := tc.name+"_inside", tc.dir
			if !inside {
				name, dir = tc.name+"_outside", external+"/"+tc.name
			}
			t.Run(name, func(t *testing.T) {
				applyGoldenFlags(t, tc.cmd, map[string]string{"locations": "true"})
				root := writeWarningsRoot(t, map[string]string{".rails-kit.yml": tc.setting + ": " + dir + "\n"})
				path := filepath.Join(root, filepath.FromSlash(tc.dir), tc.file)
				if !inside {
					path = filepath.Join(filepath.FromSlash(dir), tc.file)
				}
				testutil.WriteFile(t, path, tc.src)

				data := readerData(t, tc.cmd, root, "example")
				var want string
				if err := json.Unmarshal(data[tc.pathField], &want); err != nil {
					t.Fatal(err)
				}
				if inside && want != tc.dir+"/"+tc.file || !inside && tc.name == "controllers" && want != dir+"/"+tc.file {
					t.Errorf("%s = %q", tc.pathField, want)
				}
				locations := locationLists(t, data["locations"])[tc.key]
				if !slices.Equal(locations, []source.Location{{Path: want, StartLine: 2, EndLine: 3}}) {
					t.Errorf("locations = %v, want path %q", locations, want)
				}
			})
		}
	}
}

func TestFormersNestedValidationLocations(t *testing.T) {
	applyGoldenFlags(t, formersCmd, map[string]string{"locations": "true"})
	root := writeWarningsRoot(t, map[string]string{"app/formers/example_former.rb": `class ExampleFormer
  with_options if: :admin? do
    validates :name,
      presence: true
    other :call
    validate :check
  end
  with_options to: :user do
    delegate :id
  end
end
`})
	out, _, err := runCmdForTest(t, formersCmd, root, []string{"example"})
	if err != nil {
		t.Fatal(err)
	}
	want := `
Validations:
  with_options if: :admin? (lines 2-7)
    validates :name, presence: true (lines 3-4)
    validate :check (line 6)

Macros:
  with_options to: :user (block) (lines 8-10)
`
	if !strings.Contains(out, want) {
		t.Errorf("out = %s, want %s", out, want)
	}
}

func TestRepeatedLayoutUsesLastLocation(t *testing.T) {
	applyGoldenFlags(t, controllersCmd, map[string]string{"locations": "true"})
	root := writeWarningsRoot(t, map[string]string{"app/controllers/example_controller.rb": "class ExampleController\n  layout \"a\"\n  layout \"b\"\n  layout\nend\n"})
	out, _, err := runCmdForTest(t, controllersCmd, root, []string{"example"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "\nLayout:\n  \"b\" (line 3)\n") {
		t.Errorf("out = %s", out)
	}
}
