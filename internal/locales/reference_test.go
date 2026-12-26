package locales_test

import (
	"path/filepath"
	"reflect"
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
	if len(cases) != 4 {
		t.Fatalf("got %d lookups, want 4", len(cases))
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
