package model_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/source"
	"github.com/janstol/rails-kit/internal/term"
)

// locationLines returns the line ranges of all sections in output order.
func locationLines(l model.Locations) []string {
	var lines []string
	for _, section := range [][]source.Location{l.Concerns, l.Assocs, l.Valids, l.Scopes, l.Callbacks, l.Enums, l.Delegates, l.Methods} {
		for _, location := range section {
			lines = append(lines, fmt.Sprintf("%d-%d", location.StartLine, location.EndLine))
		}
	}
	return lines
}

// entryLines pairs each entry with its lines and fails if the lists differ in length.
func entryLines(t *testing.T, entries []string, locations []source.Location) []string {
	t.Helper()
	if len(entries) != len(locations) {
		t.Fatalf("%d entries but %d locations: %v, %v", len(entries), len(locations), entries, locations)
	}
	var result []string
	for i, entry := range entries {
		if want := "app/models/order.rb"; locations[i].Path != want {
			t.Errorf("path of %q = %q, want %q", entry, locations[i].Path, want)
		}
		result = append(result, fmt.Sprintf("%s @ %d-%d", strings.TrimSpace(entry), locations[i].StartLine, locations[i].EndLine))
	}
	return result
}

const locationsModel = `class Order < ApplicationRecord
  include Searchable
  include(Auditable)

  belongs_to :account
  has_many :items,
    dependent: :destroy do
    def big
      where("total > 1")
    end
  end
  has_many(
    :notes,
    class_name: "Note"
  )

  validates :number,
    presence: true, # required
    uniqueness: true
  scope :recent, -> {
    order(:id)
  }
  before_save do
    touch
  end
  after_commit :sync
  enum :status,
    { open: 0 }
  delegate :name,` + "\t" + `
    to: :account
  after_save :notify
  self.table_name = "orders"
end`

func TestParse_Locations(t *testing.T) {
	s := parseTempModel(t, "order.rb", locationsModel)
	l := s.Locations
	sections := []struct {
		entries   []string
		locations []source.Location
		want      []string
	}{
		{s.Concerns, l.Concerns, []string{"Searchable @ 2-2", "Auditable @ 3-3"}},
		{s.Assocs, l.Assocs, []string{"belongs_to :account @ 5-5", "has_many :items, dependent: destroy @ 6-11", "has_many :notes, class_name: Note @ 12-15"}},
		{s.Valids, l.Valids, []string{"validates :number, presence, uniqueness @ 17-19"}},
		{s.Scopes, l.Scopes, []string{"recent @ 20-22"}},
		{s.Callbacks, l.Callbacks, []string{"before_save @ 23-25", "after_commit :sync @ 26-26", "after_save :notify @ 31-31"}},
		{s.Enums, l.Enums, []string{"status @ 27-28"}},
		{s.Delegates, l.Delegates, []string{"delegate :name, to: :account @ 29-30"}},
		{s.Methods, l.Methods, nil},
	}
	for _, section := range sections {
		if got := entryLines(t, section.entries, section.locations); !reflect.DeepEqual(got, section.want) {
			t.Errorf("got  %q\nwant %q", got, section.want)
		}
	}

	crlf := parseTempModel(t, "order.rb", strings.ReplaceAll(locationsModel, "\n", "\r\n"))
	if !reflect.DeepEqual(crlf, s) {
		t.Errorf("CRLF summary = %+v\nLF summary = %+v", crlf, s)
	}
}

func TestParse_LocationsWithSyntaxError(t *testing.T) {
	s := parseTempModel(t, "order.rb", "class Order < ApplicationRecord\n  has_many :items\n  def total\n    1\n  end\n  X = [1\nend\n")
	if len(s.ParseErrors) == 0 {
		t.Fatal("expected a syntax error")
	}
	if got, want := entryLines(t, s.Assocs, s.Locations.Assocs), []string{"has_many :items @ 2-2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("associations = %q, want %q", got, want)
	}
	if got, want := entryLines(t, s.Methods, s.Locations.Methods), []string{"total @ 3-5"}; !reflect.DeepEqual(got, want) {
		t.Errorf("methods = %q, want %q", got, want)
	}
}

func TestParse_Methods(t *testing.T) {
	tests := []struct {
		name, content string
		want          []string
	}{
		{"class", `class Order < ApplicationRecord
  def self.build(attrs) = new(attrs)

  def total(currency = "EUR",
            round: true)
    1
  end

  class << self
    def search(term)
    end
  end

  class Error < StandardError
    def nested; end
  end

  private def inline; end

  def still_public; end

  private

  def hidden; end

  def self.after_private; end
end
`, []string{
			"build(attrs) @ 2-2",
			`total(currency = "EUR", round: true) @ 4-7`,
			"search(term) @ 10-11",
			"still_public @ 20-20",
			"after_private @ 26-26",
		}},
		{"module", "module Order\n  def self.table_name_prefix\n    \"order_\"\n  end\n\n  def total; end\nend\n", []string{"table_name_prefix @ 2-4", "total @ 6-6"}},
		{"namespaced class", "module Admin\n  class Order < ApplicationRecord\n    def total; end\n  end\nend\n", []string{"total @ 3-3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := parseTempModel(t, "order.rb", tt.content)
			if got := entryLines(t, s.Methods, s.Locations.Methods); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestFormatWithLocations(t *testing.T) {
	s := parseTempModel(t, "order.rb", "class Order < ApplicationRecord\n  has_many :items,\n    dependent: :destroy\n\n  def total; end\nend\n")

	want := "Order < ApplicationRecord (app/models/order.rb)\n" + strings.Repeat("=", 40) + `

Associations:
  has_many :items, dependent: destroy (lines 2-3)

Methods:
  total (line 5)

`
	if got := model.FormatWithLocations(s, term.Styler{}); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	t.Setenv("NO_COLOR", "")
	colored := term.NewStyler(term.ModeAlways, nil)
	if got := model.FormatWithLocations(s, colored); !strings.Contains(got, colored.Dim("(lines 2-3)")) {
		t.Errorf("lines are not dimmed: %q", got)
	}
	if got := model.Format(s, term.Styler{}); strings.Contains(got, "line") || strings.Contains(got, "total") {
		t.Errorf("Format shows locations or methods:\n%s", got)
	}
}

func TestParse_HeredocLocations(t *testing.T) {
	s := parseTempModel(t, "app/models/order.rb", `class Order < ApplicationRecord
  has_many :items, -> { where(<<~SQL) }
    total > 1
  SQL
  delegate :a, to: :b

  def query = <<~SQL
    SELECT 1
  SQL
end
`)
	if got := locationLines(s.Locations); !reflect.DeepEqual(got, []string{"2-4", "5-5", "7-9"}) {
		t.Errorf("lines = %v", got)
	}
	if got := s.AssocDetails[0].Location; got != s.Locations.Assocs[0] {
		t.Errorf("association detail = %v, want %v", got, s.Locations.Assocs[0])
	}
}
