package pluralize_test

import (
	"slices"
	"testing"

	"github.com/janstol/rails-kit/internal/pluralize"
)

func TestPluralize(t *testing.T) {
	p := pluralize.Default()

	cases := []struct {
		in   string
		want string
	}{
		// Built-in irregulars
		{"person", "people"},
		{"child", "children"},
		{"datum", "data"},
		{"analysis", "analyses"},
		{"criterion", "criteria"},
		{"index", "indices"},
		{"matrix", "matrices"},
		{"man", "men"},
		{"woman", "women"},
		{"series", "series"},
		{"sheep", "sheep"},
		{"fish", "fish"},
		{"quiz", "quizzes"},
		{"quizzes", "quizzes"},
		{"equipment", "equipment"},
		{"information", "information"},
		{"jeans", "jeans"},
		{"media", "media"},
		{"metadata", "metadata"},
		{"money", "money"},
		{"police", "police"},
		{"rice", "rice"},
		{"species", "species"},
		// Suffix rules: es
		{"match", "matches"},
		{"box", "boxes"},
		{"bus", "buses"},
		{"buzz", "buzzes"},
		{"wish", "wishes"},
		// Suffix rules: ies
		{"category", "categories"},
		{"city", "cities"},
		{"country", "countries"},
		// Vowel + y -> s
		{"day", "days"},
		{"key", "keys"},
		// Default: s
		{"location", "locations"},
		{"rental", "rentals"},
		{"device", "devices"},
		{"card", "cards"},
		// Idempotency: already-plural inputs should be returned unchanged
		{"users", "users"},
		{"orders", "orders"},
		{"locations", "locations"},
		{"categories", "categories"},
		{"matches", "matches"},
		{"boxes", "boxes"},
		{"wishes", "wishes"},
		{"people", "people"},
		{"children", "children"},
		{"data", "data"},
	}

	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got := p.Pluralize(tc.in)
			if got != tc.want {
				t.Errorf("Pluralize(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestPluralizeWithExtras(t *testing.T) {
	p := pluralize.New(map[string]string{
		"curriculum": "curricula",
	})
	got := p.Pluralize("curriculum")
	if got != "curricula" {
		t.Errorf("got %q, want curricula", got)
	}
	// Built-ins still work
	got = p.Pluralize("person")
	if got != "people" {
		t.Errorf("got %q, want people", got)
	}
}

func TestPluralizeCompoundPrecedence(t *testing.T) {
	configured := pluralize.New(map[string]string{
		"visited_child": "visited_kids", "person": "persons", "cactus": "cacti", "canvas": "canvas", "staff": "staff", "criterion": "criteria", "": "blank",
	})
	for _, tt := range []struct {
		p                *pluralize.Pluralizer
		singular, plural string
	}{
		{pluralize.Default(), "user_media", "user_media"},
		{pluralize.Default(), "user_metadata", "user_metadata"},
		{pluralize.Default(), "admin/visited_person", "admin/visited_people"},
		{pluralize.Default(), "admin/person", "admin/people"},
		{pluralize.Default(), "search_criterion", "search_criterions"},
		{pluralize.Default(), "company_staff", "company_staffs"},
		{configured, "visited_child", "visited_kids"},
		{configured, "user_child", "user_children"},
		{configured, "visited_person", "visited_persons"},
		{configured, "green_cactus", "green_cacti"},
		{configured, "art_canvas", "art_canvas"},
		{configured, "company_staff", "company_staffs"},
		{configured, "search_criterion", "search_criteria"},
		{configured, "user_blank", "user_blanks"},
		{configured, "user_", "user_s"},
	} {
		for _, in := range []string{tt.singular, tt.plural} {
			if got := tt.p.Pluralize(in); got != tt.plural {
				t.Errorf("Pluralize(%q) = %q, want %q", in, got, tt.plural)
			}
			if got := tt.p.Singularize(in); got != tt.singular {
				t.Errorf("Singularize(%q) = %q, want %q", in, got, tt.singular)
			}
		}
	}
}

func TestSingularize(t *testing.T) {
	p := pluralize.New(map[string]string{
		"curriculum": "curricula",
	})

	cases := []struct {
		in   string
		want string
	}{
		{"users", "user"},
		{"categories", "category"},
		{"matches", "match"},
		{"people", "person"},
		{"curricula", "curriculum"},
		{"user", "user"},
	}

	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			if got := p.Singularize(tc.in); got != tc.want {
				t.Fatalf("Singularize(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSingularizeBuiltinWords(t *testing.T) {
	p := pluralize.Default()
	for in, want := range map[string]string{
		"quizzes": "quiz", "equipment": "equipment", "information": "information", "jeans": "jeans", "media": "media",
		"metadata": "metadata", "money": "money", "police": "police", "rice": "rice", "species": "species",
	} {
		if got := p.Singularize(in); got != want {
			t.Errorf("Singularize(%q) = %q, want %q", in, got, want)
		}
	}
}

// The expected values are from Active Support 8.1.
func TestSingularizeLikeRails(t *testing.T) {
	p := pluralize.New(map[string]string{"canvas": "canvases", "campus": "campus", "cactus": "cacti"})
	for in, want := range map[string]string{
		"news": "news", "breaking_news": "breaking_news", "series": "series", "tv_series": "tv_series", "sheep": "sheep", "sea-fish": "sea-fish",
		"users": "user", "user": "user", "categories": "category", "statuses": "status", "status": "status", "houses": "house", "courses": "course",
		"databases": "database", "movies": "movie", "moves": "move", "bases": "basis", "analyses": "analysis", "people": "person", "sales_people": "sales_person",
		"women": "woman", "children": "child", "media": "medium", "metadata": "metadatum", "leaves": "leafe", "halves": "half", "archives": "archive",
		"addresses": "address", "address": "address", "boxes": "box", "oxen": "ox", "mice": "mouse", "dormice": "dormice", "matrices": "matrix", "indices": "index", "quizzes": "quiz",
		"buses": "bus", "shoes": "shoe", "heroes": "hero", "axes": "axis", "taxes": "tax", "viri": "virus", "": "",
		"UserNews": "UserNews", "SalesPeople": "SalesPerson", "Categories": "Category",
		// configured
		"canvases": "canvas", "canvas": "canvas", "Canvas": "Canvas", "campus": "campus",
		"green_cacti": "green_cactus", "green_cactus": "green_cactus", "Green_Cacti": "Green_cactus", "art_canvases": "art_canvas", "main_campus": "main_campu",
	} {
		if got := p.SingularizeLikeRails(in); got != want {
			t.Errorf("SingularizeLikeRails(%q) = %q, want %q", in, got, want)
		}
	}
	if got := pluralize.Default().SingularizeLikeRails("canvases"); got != "canvase" {
		t.Errorf("without a configured plural, canvases = %q, want canvase", got)
	}
}

func TestSingularCandidates(t *testing.T) {
	p := pluralize.New(map[string]string{"curriculum": "curricula", "campus": "campus", "atlas": "atlases", "": "blank"})
	for in, want := range map[string][]string{
		"users": {"user"}, "user": {"user"}, "people": {"person"}, "Users": {"user"},
		"courses": {"courses", "course"}, "responses": {"responses", "response"}, "houses": {"hous", "house"}, "cases": {"cas", "case"}, "movies": {"movy", "movie"},
		"media": {"media", "medium"}, "canvases": {"canvas", "canvase"}, "news": {"new", "news"},
		"curricula": {"curriculum"}, "campus": {"campus"}, "atlases": {"atlas"},
		"visited_people": {"visited_person", "visited_people"}, "visited_person": {"visited_person"}, "user_data": {"user_datum", "user_data"},
		"blank": nil, "": nil,
	} {
		if got := p.SingularCandidates(in); !slices.Equal(got, want) {
			t.Errorf("SingularCandidates(%q) = %q, want %q", in, got, want)
		}
	}
}
