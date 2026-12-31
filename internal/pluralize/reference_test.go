package pluralize_test

import (
	"testing"

	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/testutil"
)

func TestRailsReferenceInflections(t *testing.T) {
	var cases []struct{ Word, Plural, Singular string }
	testutil.ReadRailsReference(t, "inflections.json", &cases)
	if len(cases) == 0 {
		t.Fatal("got no nouns")
	}
	p := pluralize.Default()
	for _, c := range cases {
		if got := p.Pluralize(c.Word); got != c.Plural {
			t.Errorf("Pluralize(%q) = %q, want %q", c.Word, got, c.Plural)
		}
		if got := p.Pluralize(c.Plural); got != c.Plural {
			t.Errorf("Pluralize(%q) = %q, want no change", c.Plural, got)
		}
		if got := p.Singularize(c.Plural); got != c.Singular {
			t.Errorf("Singularize(%q) = %q, want %q", c.Plural, got, c.Singular)
		}
	}
}
