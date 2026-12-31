package cmd

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/doctor"
	"github.com/janstol/rails-kit/internal/modelcontext"
	"github.com/janstol/rails-kit/internal/testutil"
)

var certaintyFiles = map[string]string{
	"app/models/order.rb":                 "class Order < ApplicationRecord\n  self.table_name = \"legacy_orders\"\n  belongs_to :user, optional: true, touch: touch_user?, **defaults\nend\n",
	"app/models/user.rb":                  "class User < ApplicationRecord\nend\n",
	"app/models/ledger.rb":                "class Ledger < ApplicationRecord\n  self.table_name = PREFIX + \"u\"\nend\n",
	"app/models/ledger_entry.rb":          "class LedgerEntry < Ledger\nend\n",
	"app/models/admin/report.rb":          "class Admin::Report < ApplicationRecord\n  belongs_to :user\nend\n",
	"app/models/admin/account.rb":         "class Admin::Account < ApplicationRecord\nend\n",
	"app/models/shop/account.rb":          "class Shop::Account < ApplicationRecord\nend\n",
	"app/models/plugin.rb":                "class Plugin < Vendor::Base\n  include Rails.application.helpers\nend\n",
	"app/models/chicken.rb":               "class Chicken < Egg\nend\n",
	"app/models/egg.rb":                   "class Egg < Chicken\nend\n",
	"app/controllers/users_controller.rb": "class UsersController\n  def index; end\nend\n",
	"app/services/user_export_service.rb": "class UserExportService\nend\n",
	"app/services/account_service.rb":     "class AccountService\nend\n",
	"config/routes.rb":                    "Rails.application.routes.draw do\n  resources :users, only: :index\nend\n",
	"db/schema.rb": `create_table "legacy_orders" do |t|
  t.bigint "user_id"
end
create_table "users" do |t|
end
create_table "admin_reports" do |t|
  t.bigint "user_id"
end
create_table "reports" do |t|
end
add_foreign_key "legacy_orders", "users"
`,
}

// runCertainty runs a command with --json, checks that it succeeds and decodes data into v.
func runCertainty(t *testing.T, root string, v any, command string, args ...string) string {
	t.Helper()
	args = append(args, "--json")
	var stdout, stderr string
	var exit int
	switch command {
	case "context":
		stdout, stderr, exit = runContext(t, root, args...)
	case "schema":
		stdout, stderr, exit = runSchema(t, root, args...)
	default:
		stdout, stderr, exit = runTopLevelForTest(t, append([]string{command, "--root", root}, args...))
	}
	if exit != 0 {
		t.Fatalf("%s %q: exit = %d, stderr = %q", command, args, exit, stderr)
	}
	unwrapJSONEnvelope(t, stdout, command, v)
	return stdout
}

// TestCertaintyContract pins the fields that docs/json.md maps to declared, inferred, ambiguous, unresolved and unsupported.
func TestCertaintyContract(t *testing.T) {
	root := writeContextRoot(t, certaintyFiles)

	for _, tt := range []struct {
		name, model string
		want        contextSchemaJSON
	}{
		{"context_declared_table", "order", contextSchemaJSON{Table: "legacy_orders", Source: "declared", OtherCandidates: []string{}}},
		{"context_inferred_table", "user", contextSchemaJSON{Table: "users", Source: "class_name", Inferred: true, OtherCandidates: []string{}}},
		{"context_table_candidates", "admin/report", contextSchemaJSON{Table: "admin_reports", Source: "class_name", Inferred: true, OtherCandidates: []string{"reports"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var data contextJSON
			stdout := runCertainty(t, root, &data, "context", tt.model, "--only", "schema")
			if data.Schema == nil {
				t.Fatal(stdout)
			}
			data.Schema.Definition = ""
			if !reflect.DeepEqual(*data.Schema, tt.want) {
				t.Errorf("schema = %+v, want %+v", *data.Schema, tt.want)
			}
		})
	}

	t.Run("context_ambiguous_model_candidates", func(t *testing.T) {
		var data contextJSON
		stdout := runCertainty(t, root, &data, "context", "app/services/account_service.rb", "--only", "model,schema,related")
		var want []contextUnavailableJSON
		for _, section := range []string{"model", "schema", "related"} {
			want = append(want, contextUnavailableJSON{Section: section, Reason: "ambiguous model: admin/account, shop/account", Candidates: []string{"admin/account", "shop/account"}})
		}
		if data.Input == nil || data.Input.ModelInferred || !reflect.DeepEqual(data.Unavailable, want) {
			t.Error(stdout)
		}

		// Other reasons have no candidates.
		stdout = runCertainty(t, root, &data, "context", "ledger", "--only", "schema")
		if len(data.Unavailable) != 1 || strings.Contains(stdout, `"candidates"`) {
			t.Error(stdout)
		}
	})

	t.Run("context_diff_match_values", func(t *testing.T) {
		root := writeContextRoot(t, certaintyFiles)
		testutil.InitGitRepo(t, root)
		testutil.GitCommit(t, root, "app", "config", "db")
		for _, file := range []string{"app/models/order.rb", "app/services/user_export_service.rb", "app/services/account_service.rb"} {
			testutil.WriteFile(t, filepath.Join(root, file), certaintyFiles[file]+"# changed\n")
		}
		var data modelcontext.Batch
		runCertainty(t, root, &data, "context", "--diff", "HEAD", "--only", "model")
		got := map[string][]string{}
		for _, m := range data.Models {
			for _, e := range m.Evidence {
				if !slices.Contains(got[m.Path], e.Match) {
					got[m.Path] = append(got[m.Path], e.Match)
				}
			}
		}
		want := map[string][]string{
			"app/models/order.rb":         {"exact"},
			"app/models/user.rb":          {"inferred"},
			"app/models/admin/account.rb": {"ambiguous"},
			"app/models/shop/account.rb":  {"ambiguous"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("match = %v, want %v", got, want)
		}

		// The same terms describe how a model was matched to a changed table.
		testutil.GitCommit(t, root, "app")
		testutil.WriteFile(t, filepath.Join(root, "db/schema.rb"), strings.ReplaceAll(certaintyFiles["db/schema.rb"], "do |t|\n", "do |t|\n  t.string \"note\"\n"))
		data = modelcontext.Batch{}
		runCertainty(t, root, &data, "context", "--diff", "HEAD", "--only", "schema")
		tables := map[string]string{}
		for _, m := range data.Models {
			for _, e := range m.Evidence {
				tables[e.Reason] = e.Match
			}
		}
		wantTables := map[string]string{
			"legacy_orders (declared)":   "exact",
			"users (class_name)":         "inferred",
			"admin_reports (class_name)": "ambiguous",
			"reports (class_name)":       "ambiguous",
		}
		if !reflect.DeepEqual(tables, wantTables) {
			t.Errorf("table match = %v, want %v", tables, wantTables)
		}
	})

	t.Run("references_declared_and_inferred", func(t *testing.T) {
		var data struct {
			Tables []struct {
				References []struct {
					FromTable string `json:"from_table"`
					Inferred  *bool  `json:"inferred"`
				} `json:"references"`
			} `json:"tables"`
		}
		stdout := runCertainty(t, root, &data, "schema", "users", "--references")
		if len(data.Tables) != 1 {
			t.Fatal(stdout)
		}
		got := map[string]bool{}
		for _, r := range data.Tables[0].References {
			if r.Inferred == nil {
				t.Fatal("inferred is missing")
			}
			got[r.FromTable] = *r.Inferred
		}
		if want := map[string]bool{"legacy_orders": false, "admin_reports": true}; !reflect.DeepEqual(got, want) {
			t.Errorf("inferred = %v, want %v", got, want)
		}
	})

	t.Run("inherited_unresolved_reasons", func(t *testing.T) {
		t.Cleanup(func() { modelInherited = false })
		got := map[string]string{}
		for _, name := range []string{"plugin", "chicken"} {
			var data inheritedModelJSON
			runCertainty(t, root, &data, "model", name, "--inherited")
			for _, u := range data.Unresolved {
				got[u.Name] = string(u.Reason)
			}
		}
		if want := map[string]string{"Vendor::Base": "not_found", "Rails.application.helpers": "dynamic", "Chicken": "cycle"}; !reflect.DeepEqual(got, want) {
			t.Errorf("reasons = %v, want %v", got, want)
		}
	})

	t.Run("association_dynamic_and_unknown_options", func(t *testing.T) {
		var data struct {
			Details []json.RawMessage `json:"association_details"`
		}
		runCertainty(t, root, &data, "model", "order")
		if len(data.Details) != 1 {
			t.Fatalf("details = %s", data.Details)
		}
		got := compactJSON(t, data.Details[0])
		for _, want := range []string{`"options":{"optional":true}`, `"dynamic_options":["touch"]`, `"unknown_options":true`} {
			if !strings.Contains(got, want) {
				t.Errorf("%s is missing in %s", want, got)
			}
		}
	})

	t.Run("model_dynamic_table_name", func(t *testing.T) {
		t.Cleanup(func() { modelInherited = false })
		for name, dynamic := range map[string]bool{"ledger": true, "order": false, "user": false} {
			var data map[string]any
			runCertainty(t, root, &data, "model", name)
			value, present := data["table_name_dynamic"]
			if present != dynamic || dynamic && value != true {
				t.Errorf("%s: table_name_dynamic = %v", name, value)
			}
			if _, declared := data["table_name"]; declared != (name == "order") {
				t.Errorf("%s: table_name = %v", name, data["table_name"])
			}
		}
		var context contextJSON
		runCertainty(t, root, &context, "context", "ledger", "--only", "model")
		if context.Model == nil || !context.Model.TableNameDynamic {
			t.Errorf("context model = %+v", context.Model)
		}
		var inherited inheritedModelJSON
		runCertainty(t, root, &inherited, "model", "ledger_entry", "--inherited")
		if inherited.TableNameDynamic || len(inherited.Inherited) != 1 || !inherited.Inherited[0].TableNameDynamic {
			t.Errorf("inherited = %+v", inherited)
		}
	})

	t.Run("related_match_agrees_with_context", func(t *testing.T) {
		var data relatedJSON
		stdout := runCertainty(t, root, &data, "related", "user")
		if len(data.Categories) == 0 || !reflect.DeepEqual(data.Categories[0], relatedCatJSON{Label: "Model", Match: "exact_name", Files: []string{"app/models/user.rb"}}) {
			t.Fatal(stdout)
		}
		var context contextJSON
		runCertainty(t, root, &context, "context", "user", "--only", "related")
		var got []contextCategoryJSON
		matches := map[string]bool{}
		for _, category := range data.Categories[1:] {
			got = append(got, contextCategoryJSON(category))
			matches[category.Match] = true
		}
		if context.Related == nil || !reflect.DeepEqual(got, context.Related.Categories) {
			t.Errorf("related = %+v, context = %+v", got, context.Related)
		}
		if !matches["exact_name"] || !matches["name_segment"] {
			t.Errorf("the fixture does not cover both rules: %v", matches)
		}
	})

	t.Run("doctor_ambiguous_table_is_unresolved", func(t *testing.T) {
		var report doctor.Report
		stdout := runCertainty(t, root, &report, "doctor", "--models", "admin/report")
		if report.Models == nil || len(report.Models.Findings) != 1 {
			t.Fatal(stdout)
		}
		if f := report.Models.Findings[0]; f.Severity != doctor.SeverityUnresolved || f.Code != "unresolved_table" {
			t.Errorf("finding = %+v", f)
		}
	})

	t.Run("unsupported_route_has_location", func(t *testing.T) {
		root := writeWarningsRoot(t, map[string]string{"config/routes.rb": "Rails.application.routes.draw do\n" + unsupportedMount + "end\n"})
		stdout, _, exit := runRoutesTopLevel(t, root, "--static", "--json")
		if exit != 0 {
			t.Fatalf("exit = %d: %s", exit, stdout)
		}
		assertWarningLines(t, decodeWarnings(t, stdout).Warnings, "unsupported_route config/routes.rb:2")
	})
}

func TestStrictIgnoresInferenceAndAmbiguity(t *testing.T) {
	root := writeContextRoot(t, certaintyFiles)
	for _, target := range []string{"app/services/account_service.rb", "admin/report", "ledger"} {
		if stdout, stderr, exit := runContext(t, root, target, "--strict", "--json"); exit != 0 || stderr != "" {
			t.Errorf("%s: exit = %d, stderr = %q, stdout = %s", target, exit, stderr, stdout)
		}
	}
	testutil.WriteFile(t, filepath.Join(root, "config/routes.rb"), "Rails.application.routes.draw do\n  resources :users, only: [\nend\n")
	stdout, stderr, exit := runContext(t, root, "admin/report", "--strict", "--json")
	if exit != 1 || !strings.Contains(stdout, `"syntax_error"`) {
		t.Fatalf("exit = %d, stdout = %s", exit, stdout)
	}
	assertCheckFailure(t, stderr, "context", strictFailure)
}
