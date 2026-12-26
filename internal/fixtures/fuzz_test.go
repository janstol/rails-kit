package fixtures_test

import (
	"testing"

	"github.com/janstol/rails-kit/internal/fixtures"
	"github.com/janstol/rails-kit/internal/testutil"
)

func FuzzFixtureERB(f *testing.F) {
	for _, name := range []string{"users.yml", "posts.yml", "tags.yaml", "admin/dashboards.yml"} {
		f.Add(testutil.FuzzSeed(f, "../../testdata/test/fixtures/"+name))
	}
	for _, src := range []string{
		"", `name: <%= "Alice" %>`, `name: "<%= ENV["USER"] %>"`, `name: '<%= ENV["USER"] %>'`,
		"<%= method(\n  arg\n) %>",
		"alice:\n  bio: |\n    Hello\n    <%= ENV[\"USER\"] %>\n",
		"alice:\n  tags:\n    - <%= ENV[\"USER\"] %>\n",
		"<% if Rails.env.test? %>\nalice:\n  name: Alice\n<% end %>\n",
		"user_<%= ENV[\"USER\"] %>:\n  name: Alice\n",
		"alice:\n\tbio: >-\n    <%= broken", "name: %><%<%= %>",
	} {
		f.Add(src)
	}
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 8<<10 {
			t.Skip()
		}
		testutil.Repeat(t, func() (string, error) {
			return fixtures.StripERB(src), fixtures.ValidateERBUsage(src)
		})
	})
}
