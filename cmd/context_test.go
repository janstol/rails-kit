package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/pflag"

	"github.com/janstol/rails-kit/internal/testutil"
)

// runContext runs `context` through the top-level entry point. The --only flag keeps its values and Changed state between runs, so both are reset.
func runContext(t *testing.T, root string, args ...string) (stdout, stderr string, exitCode int) {
	t.Helper()
	reset := func() {
		for _, name := range []string{"diff", "staged", "strict"} {
			f := contextCmd.Flags().Lookup(name)
			if err := f.Value.Set(f.DefValue); err != nil {
				t.Fatal(err)
			}
			f.Changed = false
		}
		f := contextCmd.Flags().Lookup("only")
		if err := f.Value.(pflag.SliceValue).Replace(nil); err != nil {
			t.Fatal(err)
		}
		f.Changed = false
	}
	reset()
	t.Cleanup(reset)
	return runTopLevelForTest(t, append([]string{"context", "--root", root}, args...))
}

func writeContextRoot(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "order.rb"), "class Order < ApplicationRecord\n  belongs_to :user\nend\n")
	for name, content := range files {
		testutil.WriteFile(t, filepath.Join(root, filepath.FromSlash(name)), content)
	}
	return root
}

func contextData(t *testing.T, stdout string) contextJSON {
	t.Helper()
	var data contextJSON
	unwrapJSONEnvelope(t, stdout, "context", &data)
	return data
}

func TestContextMissingSections(t *testing.T) {
	const (
		schemaRB = "  create_table \"orders\" do |t|\n  end\n"
		routesRB = "Rails.application.routes.draw do\n  resources :orders, only: :index\nend\n"
	)
	for _, tt := range []struct {
		name    string
		files   map[string]string
		missing map[string]string
	}{
		{"nothing missing", map[string]string{"db/schema.rb": schemaRB, "config/routes.rb": routesRB}, map[string]string{}},
		{"no schema", map[string]string{"config/routes.rb": routesRB}, map[string]string{"schema": "no schema file found (db/schema.rb)"}},
		{"no routes", map[string]string{"db/schema.rb": schemaRB}, map[string]string{"routes": "config/routes.rb not found"}},
		{"only the model", nil, map[string]string{"schema": "no schema file found (db/schema.rb)", "routes": "config/routes.rb not found"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := writeContextRoot(t, tt.files)
			stdout, stderr, exitCode := runContext(t, root, "order", "--json")
			if exitCode != 0 || stderr != "" {
				t.Fatalf("exit = %d, stderr = %q", exitCode, stderr)
			}
			data := contextData(t, stdout)
			missing := map[string]string{}
			for _, u := range data.Unavailable {
				missing[u.Section] = u.Reason
			}
			if !reflect.DeepEqual(missing, tt.missing) {
				t.Errorf("unavailable = %v, want %v", missing, tt.missing)
			}
			if (data.Schema == nil) != (tt.missing["schema"] != "") || (data.Routes == nil) != (tt.missing["routes"] != "") {
				t.Errorf("schema = %+v, routes = %+v", data.Schema, data.Routes)
			}
			if data.Model == nil || data.Related == nil || data.Related.Categories == nil {
				t.Errorf("model or related is missing: %s", stdout)
			}
			if !strings.Contains(stdout, `"unavailable": [`) {
				t.Errorf("unavailable is not an array: %s", stdout)
			}

			stdout, stderr, exitCode = runContext(t, root, "order")
			if exitCode != 0 || stderr != "" {
				t.Fatalf("text: exit = %d, stderr = %q", exitCode, stderr)
			}
			for _, reason := range tt.missing {
				if !strings.Contains(stdout, "not available: "+reason) {
					t.Errorf("text does not name %q:\n%s", reason, stdout)
				}
			}
			if !strings.HasSuffix(stdout, "Related files (inferred from file names)\n  none found\n") {
				t.Errorf("related files should come last and be empty:\n%s", stdout)
			}
		})
	}
}

func TestContextOnly(t *testing.T) {
	root := writeContextRoot(t, map[string]string{
		"db/schema.rb":     "  create_table \"orders\" do |t|\n  end\n",
		"config/routes.rb": "Rails.application.routes.draw do\n  unknown_macro\nend\n",
	})
	for _, tt := range []struct {
		args []string
		want []string
	}{
		{nil, []string{"model", "schema", "routes", "related"}},
		{[]string{"--only=schema"}, []string{"schema"}},
		{[]string{"--only=related, model"}, []string{"model", "related"}},
		{[]string{"--only=schema", "--only=schema,model"}, []string{"model", "schema"}},
	} {
		stdout, _, exitCode := runContext(t, root, append([]string{"order", "--json"}, tt.args...)...)
		if exitCode != 0 {
			t.Fatalf("%v: exit = %d", tt.args, exitCode)
		}
		var data map[string]json.RawMessage
		unwrapJSONEnvelope(t, stdout, "context", &data)
		var got []string
		for _, section := range []string{"model", "schema", "routes", "related"} {
			if _, ok := data[section]; ok {
				got = append(got, section)
			}
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%v: sections = %v, want %v", tt.args, got, tt.want)
		}
	}

	stdout, _, _ := runContext(t, root, "order", "--only=schema")
	if !strings.HasPrefix(stdout, "Order < ApplicationRecord (app/models/order.rb)\n") || strings.Contains(stdout, "belongs_to") {
		t.Errorf("without the model section only its title should be shown:\n%s", stdout)
	}
}

// Sections that are not selected must not be read: here both would be unavailable.
func TestContextOnlySkipsOtherSections(t *testing.T) {
	stdout, _, exitCode := runContext(t, writeContextRoot(t, nil), "order", "--only=model", "--json")
	if data := contextData(t, stdout); exitCode != 0 || len(data.Unavailable) != 0 {
		t.Errorf("exit = %d, unavailable = %+v", exitCode, data.Unavailable)
	}
}

func TestContextErrors(t *testing.T) {
	root := writeContextRoot(t, nil)
	for _, tt := range []struct {
		args    []string
		code    string
		message string
	}{
		{[]string{"order", "--only=tables"}, codeInvalidArgument, `invalid --only value "tables" (use model, schema, routes, related)`},
		{[]string{"order", "--only="}, codeInvalidArgument, `invalid --only value ""`},
		{[]string{"order", "--only=model,"}, codeInvalidArgument, `invalid --only value ""`},
		{[]string{"users#"}, codeInvalidArgument, "controller#action"},
		{[]string{"../users#update"}, codeInvalidArgument, "controller#action"},
		{[]string{"users#update"}, codeNotFound, "users#update"},
		{[]string{"app/controllers/orders_controller.rb"}, codeNotFound, "orders_controller.rb"},
		{[]string{"app/services/orders/create.rb"}, codeNotFound, "orders/create.rb"},
		{[]string{"ordr"}, codeNotFound, "resolving model: model file not found for 'ordr'; did you mean 'order'?"},
	} {
		stdout, stderr, exitCode := runContext(t, root, append(tt.args, "--json")...)
		if exitCode != 1 || stdout != "" {
			t.Errorf("%v: exit = %d, stdout = %q", tt.args, exitCode, stdout)
		}
		if got := jsonErrorOf(t, stderr); got.Code != tt.code || !strings.Contains(got.Message, tt.message) {
			t.Errorf("%v: error = %+v, want %s with %q", tt.args, got, tt.code, tt.message)
		}
	}
}

func TestContextStaysOffline(t *testing.T) {
	root := writeContextRoot(t, map[string]string{"config/routes.rb": "Rails.application.routes.draw do\n  resources :orders\nend\n"})
	binDir, marker := t.TempDir(), filepath.Join(t.TempDir(), "called")
	testutil.WriteFakeBundleEditing(t, binDir, marker, "called", "")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	for _, target := range []string{"order", "orders#update"} {
		if _, stderr, exitCode := runContext(t, root, target); exitCode != 0 {
			t.Fatalf("exit = %d, stderr = %q", exitCode, stderr)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("bundle was called")
	}
	if _, err := os.Stat(filepath.Join(root, "tmp")); err == nil {
		t.Error("the routes cache was written")
	}
}

func TestContextOnlyCompletion(t *testing.T) {
	for toComplete, want := range map[string][]string{
		"":             {"model", "schema", "routes", "related"},
		"model,":       {"model,schema", "model,routes", "model,related"},
		"schema,model": {"schema,model", "schema,routes", "schema,related"},
	} {
		if got, _ := completeContextSections(nil, nil, toComplete); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: candidates = %v, want %v", toComplete, got, want)
		}
	}
}

func TestModelAndContextCRLF(t *testing.T) {
	const source = `class Order < ApplicationRecord
  validates :number,
    presence: true
  delegate :name,
    to: :account
end`
	root := writeContextRoot(t, map[string]string{"app/models/order.rb": strings.ReplaceAll(source, "\n", "\r\n")})
	const validation = "validates :number, presence"
	const delegate = "delegate :name, to: :account"
	out, _, err := runCmdForTest(t, modelCmd, root, []string{"order"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "\r") || strings.Count(out, validation) != 1 || strings.Count(out, delegate) != 1 {
		t.Errorf("unexpected model text %q", out)
	}

	out, _, err = runCmdForTestJSON(t, modelCmd, root, []string{"order"})
	if err != nil {
		t.Fatal(err)
	}
	var data modelJSON
	unwrapJSONEnvelope(t, out, "model", &data)
	if !reflect.DeepEqual(data.Validations, []string{validation}) || !reflect.DeepEqual(data.Delegates, []string{delegate}) {
		t.Errorf("unexpected model summary %+v", data)
	}

	stdout, stderr, code := runContext(t, root, "order", "--only=model", "--json")
	if code != 0 {
		t.Fatalf("context exited %d: %s", code, stderr)
	}
	if got := contextData(t, stdout).Model; !reflect.DeepEqual(got, &data) {
		t.Errorf("context model = %+v, want %+v", got, data)
	}
}

func TestContextTargets(t *testing.T) {
	const controller = "app/controllers/admin/users_controller.rb"
	const service = "app/services/users/create.rb"
	root := writeContextRoot(t, map[string]string{
		controller:           "class Admin::UsersController; end",
		"app/models/user.rb": "class User; end",
		service:              "",
		"db/schema.rb":       "  create_table \"users\" do |t|\n  end\n",
		"config/routes.rb":   "Rails.application.routes.draw do\n resources :users\n namespace :admin do\n resources :users\n end\nend",
	})
	for target, kind := range map[string]string{controller: "controller", service: "service", "users#update": "action"} {
		stdout, stderr, exit := runContext(t, root, target, "--json")
		if exit != 0 || stderr != "" {
			t.Fatalf("%s: %d %s", target, exit, stderr)
		}
		data := contextData(t, stdout)
		if data.Input == nil || data.Input.Kind != kind || data.Input.Target != target || !data.Input.ModelInferred || data.Name != "user" || data.Model == nil || data.Schema == nil || data.Schema.Table != "users" || data.Routes == nil || data.Routes.Inferred != (kind == "service") || data.Related == nil || len(data.Unavailable) != 0 {
			t.Fatal(stdout)
		}
		if kind == "service" && len(data.Routes.Routes) <= 1 {
			t.Fatal(stdout)
		}
		for _, category := range data.Related.Categories {
			for _, file := range category.Files {
				if file == target {
					t.Fatal(stdout)
				}
			}
		}
	}
	stdout, stderr, exit := runContext(t, root, "users#update", "--only=routes")
	if exit != 0 || stderr != "" || !strings.HasPrefix(stdout, "users#update (inferred model: user)\n\nRoutes: users (exact target, static approximation)\n") || strings.Count(stdout, "users#update") != 3 {
		t.Fatalf("%d %q %q", exit, stdout, stderr)
	}
}

func TestContextActionIsolation(t *testing.T) {
	root := writeContextRoot(t, map[string]string{
		"app/controllers/users_controller.rb": "class UsersController\n def show; end\nend",
	})
	stdout, stderr, exit := runContext(t, root, "users#show", "--strict", "--json")
	if exit != 0 || stderr != "" {
		t.Fatalf("%d %s", exit, stderr)
	}
	data := contextData(t, stdout)
	if data.Name != "users#show" || data.Model != nil || len(data.Unavailable) != 4 || data.Unavailable[2].Reason != "config/routes.rb not found" {
		t.Fatal(stdout)
	}
	testutil.WriteFile(t, filepath.Join(root, "app/models/user.rb"), "class User <")
	testutil.WriteFile(t, filepath.Join(root, "config/routes.rb"), "Rails.application.routes.draw do\n resources :users\nend")
	stdout, stderr, exit = runContext(t, root, "users#update", "--only=routes", "--strict", "--json")
	if exit != 0 || stderr != "" {
		t.Fatalf("%d %s", exit, stderr)
	}
	data = contextData(t, stdout)
	if data.Model != nil || data.Routes == nil || len(data.Unavailable) != 0 {
		t.Fatal(stdout)
	}
}

func TestContextRouteOnlyEvidence(t *testing.T) {
	root := writeContextRoot(t, map[string]string{
		"config/routes.rb": "Rails.application.routes.draw do\n resources :orders\n get dynamic_path, to: 'orders#show'\nend",
	})
	stdout, stderr, exit := runContext(t, root, "orders#update", "--only=model", "--strict", "--json")
	if exit != 0 || stderr != "" {
		t.Fatalf("%d %s", exit, stderr)
	}
	data := contextData(t, stdout)
	if data.Model == nil || data.Routes != nil || data.Schema != nil || data.Related != nil || len(data.Unavailable) != 0 || strings.Contains(stdout, `"warnings"`) {
		t.Fatal(stdout)
	}
	stdout, stderr, exit = runContext(t, root, "orders#update", "--only=routes", "--strict", "--json")
	if exit != 1 || !strings.Contains(stdout, "unsupported_route") || jsonErrorOf(t, stderr).Code != codeCheckFailed {
		t.Fatalf("%d %s %s", exit, stdout, stderr)
	}
}

func TestContextVisibilityArray(t *testing.T) {
	root := writeContextRoot(t, map[string]string{
		"config/routes.rb": "",
		"app/controllers/vis_controller.rb": `class VisController
  def index; end
  def one; end
  def two; end
  private %i[one two]
end
`,
	})
	if _, stderr, exit := runContext(t, root, "vis#one", "--json"); exit != 1 || jsonErrorOf(t, stderr).Code != codeNotFound {
		t.Errorf("private one: exit = %d, stderr = %q", exit, stderr)
	}
}

func TestContextNamedVisibility(t *testing.T) {
	root := writeContextRoot(t, map[string]string{
		"config/routes.rb": "",
		"app/controllers/users_controller.rb": `class UsersController
  def secret; end
  private :secret
  private
  def index; end
  public :index
end
`,
	})
	if _, stderr, exit := runContext(t, root, "users#index", "--json"); exit != 0 || stderr != "" {
		t.Errorf("public index: exit = %d, stderr = %q", exit, stderr)
	}
	if _, stderr, exit := runContext(t, root, "users#secret", "--json"); exit != 1 || jsonErrorOf(t, stderr).Code != codeNotFound {
		t.Errorf("private secret: exit = %d, stderr = %q", exit, stderr)
	}

	testutil.WriteFile(t, filepath.Join(root, "config/routes.rb"), "Rails.application.routes.draw do\n  get '/secret', to: 'users#secret'\nend\n")
	for _, only := range []string{"routes", "model"} {
		stdout, stderr, exit := runContext(t, root, "users#secret", "--json", "--only="+only)
		if exit != 0 || stderr != "" {
			t.Fatalf("routed secret (--only=%s): exit = %d, stderr = %q", only, exit, stderr)
		}
		if (contextData(t, stdout).Routes != nil) != (only == "routes") {
			t.Errorf("unexpected routes section for --only=%s: %s", only, stdout)
		}
	}
}

func TestContextStrictTableNameOverrides(t *testing.T) {
	const reason = "app/models/user.rb sets table_name to something other than a plain string"
	for _, tt := range []struct {
		name, declaration, want string
		dynamic                 bool
	}{
		{"singleton getter", `class << self; def table_name; "people"; end; end`, "Schema: not available: " + reason, true},
		{"inline assignment", `self.table_name = "people"`, "Schema: people (set in the model)", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := writeContextRoot(t, map[string]string{
				"app/models/user.rb": "class User < ApplicationRecord; " + tt.declaration + "; end",
				"db/schema.rb":       "  create_table \"users\" do |t|\n    t.string \"login\"\n  end\n  create_table \"people\" do |t|\n    t.string \"full_name\"\n  end\n",
			})
			args := []string{"user", "--only", "schema", "--strict"}
			stdout, stderr, exit := runContext(t, root, args...)
			if exit != 0 || stderr != "" || !strings.Contains(stdout, tt.want) || strings.Contains(stdout, "login") {
				t.Fatalf("text: exit = %d, stderr = %q, stdout = %q", exit, stderr, stdout)
			}
			stdout, stderr, exit = runContext(t, root, append(args, "--json")...)
			if exit != 0 || stderr != "" || strings.Contains(stdout, `"warnings"`) {
				t.Fatalf("JSON: exit = %d, stderr = %q, stdout = %q", exit, stderr, stdout)
			}
			data := contextData(t, stdout)
			if tt.dynamic {
				if data.Schema != nil || len(data.Unavailable) != 1 || data.Unavailable[0].Section != "schema" || data.Unavailable[0].Reason != reason {
					t.Fatal(stdout)
				}
			} else if data.Schema == nil || data.Schema.Table != "people" || data.Schema.Source != "declared" || data.Schema.Inferred || !strings.Contains(data.Schema.Definition, "full_name") {
				t.Fatal(stdout)
			}
		})
	}
}

func TestContextEmptyConditionalRoutes(t *testing.T) {
	root := writeContextRoot(t, map[string]string{"config/routes.rb": "Rails.application.routes.draw do\n  unless Rails.env.production?\n    # get \"x\", to: \"x#y\"\n  end\n  resources :orders, only: :index\nend\n"})
	stdout, stderr, exitCode := runContext(t, root, "order", "--json")
	if exitCode != 0 || stderr != "" {
		t.Fatalf("exit = %d, stderr = %q", exitCode, stderr)
	}
	if !strings.Contains(stdout, "orders#index") {
		t.Errorf("the route after the conditional is missing: %s", stdout)
	}
}
