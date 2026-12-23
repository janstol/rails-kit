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

	if _, stderr, exitCode := runContext(t, root, "order"); exitCode != 0 {
		t.Fatalf("exit = %d, stderr = %q", exitCode, stderr)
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
