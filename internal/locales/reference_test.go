package locales_test

import (
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/janstol/rails-kit/internal/locales"
	"github.com/janstol/rails-kit/internal/testutil"
)

func TestRailsReferenceTranslations(t *testing.T) {
	var cases map[string]struct {
		Found bool
		Value any
	}
	testutil.ReadRailsReference(t, "translations.json", &cases)
	for _, leaf := range []string{"actions", "greeting", "missing", "title"} {
		if _, ok := cases["en.library.books."+leaf]; !ok {
			t.Errorf("missing lookup %s", leaf)
		}
	}
	merged, err := locales.Load(filepath.Join(testutil.RailsReferenceDir, "locales"))
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range cases {
		value, err := locales.Navigate(merged, key)
		if (err == nil) != want.Found || !reflect.DeepEqual(value, want.Value) {
			t.Errorf("%s: got %#v (error %v), want %#v (found %t)", key, value, err, want.Value, want.Found)
		}
	}
}

func TestRailsReferencePlurals(t *testing.T) {
	var cases []struct {
		Locale, Key, Error string
		Count              int
		Value              any
	}
	testutil.ReadRailsReference(t, "plurals.json", &cases)
	merged, err := locales.Load(filepath.Join(testutil.RailsReferenceDir, "locales"))
	if err != nil {
		t.Fatal(err)
	}
	type lookup struct {
		locale, key string
		count       int
	}
	seen := map[lookup]bool{}
	for _, c := range cases {
		id := lookup{c.Locale, c.Key, c.Count}
		seen[id] = true
		form := "other"
		if c.Count == 1 {
			form = "one"
		}
		value, err := locales.Navigate(merged, c.Locale+"."+c.Key+"."+form)
		if id == (lookup{"cs", "titles", 1}) {
			if err == nil || c.Error != "I18n::InvalidPluralizationData" {
				t.Errorf("%v: lookup error %v, Rails error %q", id, err, c.Error)
			}
			continue
		}
		if err != nil || c.Error != "" || !reflect.DeepEqual(value, c.Value) {
			t.Errorf("%v: got %#v (%v), Rails %#v (%s)", id, value, err, c.Value, c.Error)
		}
	}
	for _, locale := range []string{"en", "cs"} {
		for _, key := range []string{"copies", "formats", "titles"} {
			for _, count := range []int{0, 1, 5} {
				if !seen[lookup{locale, key, count}] {
					t.Errorf("missing %s.%s count %d", locale, key, count)
				}
			}
		}
	}
	diff, err := locales.Compare(merged, "cs", "en")
	// Compare requires only other, even though the simple backend needs one at count 1.
	if err != nil || !slices.Equal(diff.TypeMismatches, []string{"formats.other"}) || slices.Contains(diff.Missing, "titles.one") {
		t.Errorf("comparison %+v, error %v", diff, err)
	}
}
