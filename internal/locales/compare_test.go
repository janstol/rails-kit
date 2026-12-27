package locales_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/locales"
	"github.com/janstol/rails-kit/internal/testutil"
)

// loadLocales writes each file into a temporary locales directory and loads it.
func loadLocales(t *testing.T, files map[string]string) map[string]interface{} {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		testutil.WriteFile(t, filepath.Join(dir, name), content)
	}
	merged, err := locales.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return merged
}

func diff(path, missing, unexpected string) locales.PlaceholderDiff {
	return locales.PlaceholderDiff{Path: path, Missing: append([]string{}, strings.Fields(missing)...), Unexpected: append([]string{}, strings.Fields(unexpected)...)}
}

func TestCompare(t *testing.T) {
	tests := []struct {
		name         string
		en, cs       string // content below the locale key
		missing      []string
		mismatches   []string
		placeholders []locales.PlaceholderDiff
	}{
		{name: "same keys", en: "a: x\nb: {c: y}", cs: "b: {c: Y}\na: X"},
		{name: "missing leaf and branch, sorted", en: "z: x\nb: {d: x, c: {e: x}}\na: x", cs: "a: X", missing: []string{"b.c.e", "b.d", "z"}},
		{name: "extra key is ignored", en: "a: x", cs: "a: X\nb: {c: X}"},
		{name: "null in checked locale", en: "a: x\nb: {c: x}", cs: "a:\nb:", missing: []string{"a", "b.c"}},
		{name: "null in reference", en: "a:\nb: {c: }", cs: ""},
		{name: "empty strings", en: "a: x\nb: ''", cs: "a: ''", missing: []string{"b"}},
		{name: "false is a value", en: "a: false\nb: false", cs: "a: false", missing: []string{"b"}},
		{name: "numeric keys", en: "404: x\n500: x", cs: "'404': X", missing: []string{"500"}},
		{name: "lists", en: "a: [x, y]\nb: [x]", cs: "a: [X]", missing: []string{"b"}},
		{name: "list against scalar", en: "date: {day_names: [Sunday, Monday]}", cs: "date: {day_names: Sunday}", mismatches: []string{"date.day_names"}},
		{name: "scalar against list", en: "date: {day_names: Sunday}", cs: "date: {day_names: [Sunday, Monday]}", mismatches: []string{"date.day_names"}},
		{name: "structure takes precedence over placeholders and links", en: "z: ['%{name}']\na: :other.key", cs: "z: '%{user}'\na: []", mismatches: []string{"a", "z"}},
		{name: "compatible lists and scalars", en: "a: []\nb: false\nc: ['%{x}', '%{y}']", cs: "a: [X]\nb: 1\nc: ['%{y} %{x}']"},
		{name: "null and extra lists", en: "a: []\nb: null", cs: "a: null\nb: []\nc: []", missing: []string{"a"}},
		{name: "value against nested keys", en: "a: x\nb: {c: x}", cs: "a: {c: X}\nb: X", mismatches: []string{"a", "b"}},
		{name: "empty reference branch", en: "a: {b: {}}", cs: "a: X"},
		{name: "empty checked locale", en: "a: x\nb: {c: x}", cs: "", missing: []string{"a", "b.c"}},

		{name: "renamed placeholder", en: "a: 'Hi %{name}'", cs: "a: 'Ahoj %{username}'", placeholders: []locales.PlaceholderDiff{diff("a", "name", "username")}},
		{name: "missing placeholders", en: "a: '%{z} %{b}'", cs: "a: X", placeholders: []locales.PlaceholderDiff{diff("a", "b z", "")}},
		{name: "unexpected placeholder", en: "a: x", cs: "a: '%{n}'", placeholders: []locales.PlaceholderDiff{diff("a", "", "n")}},
		{name: "reordered and repeated", en: "a: '%{x} %{y}'", cs: "a: '%{y} %{x} %{y}'"},
		{name: "formatted placeholder", en: "a: '%<n>.2f'", cs: "a: '%{n}'"},
		{name: "escaped percent sign", en: "a: '%{n}'", cs: "a: '%%{n}'", placeholders: []locales.PlaceholderDiff{diff("a", "n", "")}},
		{name: "escaped on both sides", en: "a: '%%{n}'", cs: "a: '%%{m}'"},
		{name: "escaped percent sign before placeholder", en: "a: '%{n}%'", cs: "a: '%%%{n}'"},
		{name: "bare percent sign", en: "a: '100 % of %{n}'", cs: "a: '%{n} na 100 %'"},
		{name: "placeholders in lists", en: "a: ['%{x}', y]", cs: "a: [X, '%{z}']", placeholders: []locales.PlaceholderDiff{diff("a", "x", "z")}},
		{name: "links to other keys", en: "a: '%{n}'\nb: :c.d", cs: "a: :c.d\nb: '%{n}'"},
		{name: "count matters outside plurals", en: "a: '%{count}'", cs: "a: X", placeholders: []locales.PlaceholderDiff{diff("a", "count", "")}},

		{
			name: "different plural forms",
			en:   "a: {one: One item, other: '%{count} items'}",
			cs:   "a: {one: Jedna, few: '%{count} polozky', many: '%{count} polozky', other: '%{count} polozek'}",
		},
		{name: "only other", en: "a: {one: '%{count} item', other: '%{count} items'}", cs: "a: {other: '%{count}'}"},
		{name: "other is missing", en: "a: {one: x, other: x}", cs: "a: {one: X, few: X}", missing: []string{"a.other"}},
		{name: "plural is missing", en: "a: {one: x, other: x}", cs: "", missing: []string{"a.other"}},
		{name: "plural against value", en: "a: {one: x, other: x}", cs: "a: X", mismatches: []string{"a"}},
		{name: "list in required plural form", en: "apples: {one: apple, other: apples}", cs: "apples: {other: [jablka]}", mismatches: []string{"apples.other"}},
		{name: "plural lists take precedence over placeholders", en: "apples: {other: '%{name} apples'}", cs: "apples: {other: [], few: ['%{unexpected}'], one: null, extra: []}", mismatches: []string{"apples.few", "apples.other"}},
		{name: "plural list with linked reference", en: "apples: {other: ':fruit'}", cs: "apples: {other: []}", mismatches: []string{"apples.other"}},
		{name: "one may omit count", en: "apples: {one: '%{count} apple', other: '%{count} apples'}", cs: "apples: {one: jablko, other: '%{count} jablek'}"},
		{name: "nested keys in a plural form", en: "a: {other: x}", cs: "a: {other: {b: X}}", mismatches: []string{"a.other"}},
		{
			name:         "name differs in one form",
			en:           "a: {one: '%{name} has one', other: '%{name} has %{count}'}",
			cs:           "a: {one: '%{name} 1', few: '%{username} %{count}', many: '%{count}', other: '%{name} %{count}'}",
			placeholders: []locales.PlaceholderDiff{diff("a.few", "name", "username"), diff("a.many", "name", "")},
		},
		{name: "name used by some reference forms", en: "a: {one: '%{name}', other: '%{count}'}", cs: "a: {few: '%{name}', other: X}"},
		{name: "link in reference plural", en: "a: {one: ':b', other: '%{x}'}", cs: "a: {other: '%{y}'}"},
		{name: "ordinary map with key other", en: "a: {other: x, title: '%{count}'}", cs: "a: {other: X, title: X}", placeholders: []locales.PlaceholderDiff{diff("a.title", "count", "")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			indent := func(s string) string { return "  " + strings.ReplaceAll(s, "\n", "\n  ") + "\n" }
			merged := loadLocales(t, map[string]string{"en.yml": "en:\n" + indent(tt.en), "cs.yml": "cs:\n" + indent(tt.cs)})
			got, err := locales.Compare(merged, "cs", "en")
			if err != nil {
				t.Fatal(err)
			}
			want := locales.Comparison{
				Missing:        append([]string{}, tt.missing...),
				TypeMismatches: append([]string{}, tt.mismatches...),
				Placeholders:   append([]locales.PlaceholderDiff{}, tt.placeholders...),
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got  %#v\nwant %#v", got, want)
			}
			if wantEmpty := len(tt.missing)+len(tt.mismatches)+len(tt.placeholders) == 0; got.Empty() != wantEmpty {
				t.Errorf("Empty() = %v, want %v", got.Empty(), wantEmpty)
			}
		})
	}
}

func TestCompare_SeveralFilesAndDottedLocale(t *testing.T) {
	merged := loadLocales(t, map[string]string{
		"en.yml":        "en:\n  a: x\n",
		"models/en.yml": "en:\n  b: x\n  c: x\n",
		"us.yml":        "en.us:\n  a: x\n",
		"models/us.yml": "en.us:\n  b: x\n",
	})
	got, err := locales.Compare(merged, "en.us", "en")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"c"}; !reflect.DeepEqual(got.Missing, want) {
		t.Errorf("Missing = %v, want %v", got.Missing, want)
	}
}

func TestCompare_UnknownLocale(t *testing.T) {
	merged := map[string]interface{}{"en": map[string]interface{}{}, "cs": nil, "version": "1"}
	tests := []struct{ locale, reference, want string }{
		{"de", "en", "locale 'de' not found (available: cs, en, version)"},
		{"en", "de", "locale 'de' not found (available: cs, en, version)"},
		{"version", "en", "locale 'version' not found (the top-level key 'version' has a value instead of translations)"},
	}
	for _, tt := range tests {
		if _, err := locales.Compare(merged, tt.locale, tt.reference); err == nil || err.Error() != tt.want {
			t.Errorf("Compare(%s, %s) error = %v, want %s", tt.locale, tt.reference, err, tt.want)
		}
	}
	if _, err := locales.Compare(nil, "cs", "en"); err == nil || !strings.Contains(err.Error(), "available: none") {
		t.Errorf("error without locales = %v", err)
	}
}
