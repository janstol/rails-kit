package cmd

import (
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/doctor"
	"github.com/janstol/rails-kit/internal/testutil"
)

func doctorRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "config/application.rb"), "raise 'must not run'")
	return root
}

func doctorReport(t *testing.T, out string) doctor.Report {
	t.Helper()
	var report doctor.Report
	if err := json.Unmarshal(decodeWarnings(t, out).Data, &report); err != nil {
		t.Fatal(err)
	}
	return report
}

func TestDoctorMinimal(t *testing.T) {
	root := doctorRoot(t)
	t.Chdir(filepath.Join(root, "config"))
	out, stderr, code := runTopLevelForTest(t, []string{"doctor", "--color", "never"})
	if code != 0 || stderr != "" || !strings.Contains(out, "Rails root:") || !strings.Contains(out, "Optional paths absent") || strings.Contains(out, "[error]") {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	out, stderr, code = runTopLevelForTest(t, []string{"doctor", "--root", root, "--json"})
	r := doctorReport(t, out)
	if code != 0 || stderr != "" || !r.OK || r.Root != root || len(r.Checks) == 0 {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	for _, c := range r.Checks {
		if c.Status != "optional" {
			t.Errorf("unexpected check: %+v", c)
		}
	}
}

func TestDoctorCannotStart(t *testing.T) {
	root := doctorRoot(t)
	testutil.WriteFile(t, filepath.Join(root, ".rails-kit.yml"), "model_path: invalid")
	bad := t.TempDir()
	if err := os.MkdirAll(filepath.Join(bad, "config/application.rb"), 0755); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]string{root: codeParseError, bad: codeNotARailsRoot, t.TempDir(): codeNotARailsRoot} {
		out, stderr, code := runTopLevelForTest(t, []string{"doctor", "--root", dir, "--json"})
		assertJSONErrorEnvelope(t, out, stderr, code, "doctor", want)
		out, stderr, code = runTopLevelForTest(t, []string{"doctor", "--root", dir})
		if code != 1 || out != "" || !strings.Contains(stderr, "Error:") {
			t.Fatalf("%d %s %s", code, out, stderr)
		}
	}
}

func TestDoctorBlockers(t *testing.T) {
	root := doctorRoot(t)
	testutil.WriteFile(t, filepath.Join(root, ".rails-kit.yml"), "models_path: app/models\nviews_path: elsewhere\n")
	testutil.WriteFile(t, filepath.Join(root, "db/schema.rb"), "create_table (")
	testutil.WriteFile(t, filepath.Join(root, "config/routes.rb"), "Rails.application.routes.draw do\n"+unsupportedMount+"end\n")
	out, stderr, code := runTopLevelForTest(t, []string{"doctor", "--root", root, "--color", "never"})
	if code != 1 || strings.Count(out, "[error]") != 3 || !strings.Contains(out, "Ruby syntax error") || !strings.Contains(stderr, "Warning:") || !strings.Contains(stderr, "Error:") {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	out, stderr, code = runTopLevelForTest(t, []string{"doctor", "--root", root, "--json"})
	assertJSONErrorEnvelope(t, "", stderr, code, "doctor", codeCheckFailed)
	r := doctorReport(t, out)
	if r.OK || strings.Count(out, `"status": "error"`) != 3 {
		t.Fatal(out)
	}
	assertWarningLines(t, decodeWarnings(t, out).Warnings, "unsupported_route config/routes.rb:2")
}

func doctorSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := fs.WalkDir(os.DirFS(root), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			files[path+"/"] = ""
			return nil
		}
		data, err := os.ReadFile(filepath.Join(root, path))
		files[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestDoctorReadOnly(t *testing.T) {
	root := doctorRoot(t)
	bin := t.TempDir()
	marker := filepath.Join(bin, "invoked")
	t.Setenv("MARKER", marker)
	for _, exe := range []string{"ruby", "bundle", "rails"} {
		if err := os.WriteFile(filepath.Join(bin, exe), []byte("#!/bin/sh\necho called > \"$MARKER\"\nexit 1\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	testutil.WriteFile(t, filepath.Join(root, "config/routes.rb"), "Rails.application.routes.draw do\n  draw :admin\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "config/routes/admin.rb"), unsupportedMount)
	testutil.WriteFile(t, filepath.Join(root, ".rails-kit.yml"), "schema_path: db/structure.sql")
	testutil.WriteFile(t, filepath.Join(root, "db/schema.rb"), "create_table dynamic_name do |t|\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "tmp/routes_cache.txt"), "unchanged")
	before := doctorSnapshot(t, root)
	out, stderr, code := runTopLevelForTest(t, []string{"doctor", "--root", root})
	if code != 0 || !strings.Contains(out, "db/structure.sql -> db/schema.rb (fallback)") || !strings.Contains(stderr, "Warning:") {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	out, stderr, code = runTopLevelForTest(t, []string{"doctor", "--root", root, "--json"})
	r := doctorReport(t, out)
	if code != 0 || !r.OK || r.Checks[0].Status != "warning" || r.Checks[len(r.Checks)-1].Status != "warning" {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	assertWarningLines(t, decodeWarnings(t, out).Warnings, "unsupported_schema db/schema.rb:1", "unsupported_route config/routes/admin.rb:1")
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("unexpected executable invocation: %v", err)
	}
	if !maps.Equal(before, doctorSnapshot(t, root)) {
		t.Error("doctor changed the project tree")
	}
}

func TestDoctorModels(t *testing.T) {
	const schema = "create_table \"orders\" do |t|\n  t.bigint \"account_id\"\n  t.bigint \"shop_id\", null: false\nend\n"
	tests := []struct {
		name, body, severity, text string
		code                       int
	}{
		{"method cannot mask missing key", "belongs_to(:owner)\ndef run\n  belongs_to(:owner)\nend", "error", "[error] missing_foreign_key  app/models/order.rb:2  Order belongs_to :owner", 1},
		{"bare call cannot mask missing key", "belongs_to :owner\ndef run\n  belongs_to :owner if active?\nend", "error", "[error] missing_foreign_key  app/models/order.rb:2  Order belongs_to :owner", 1},
		{"method only", "def run\n  belongs_to(:owner)\n  enum :state, [:draft]\nend", "", "Models: 1 checked, 1 skipped, 0 unresolved, 0 declarations compared", 0},
		{"clean", "belongs_to :account", "", "Models: 1 checked, 1 skipped, 0 unresolved, 1 declarations compared", 0},
		{"advisory", "belongs_to :shop, optional: true", "warning", "[warning] optional_not_null  app/models/order.rb:2  Order belongs_to :shop", 0},
		{"unresolved", "belongs_to :user, foreign_key: KEY", "unresolved", "[unresolved] unresolved_declaration  app/models/order.rb:2", 0},
		{"failing", "belongs_to :user,\n    inverse_of: :orders", "error", "[error] missing_foreign_key  app/models/order.rb:2-3  Order belongs_to :user\n  orders has no column user_id (db/schema.rb)", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := doctorRoot(t)
			testutil.WriteFile(t, filepath.Join(root, "db/schema.rb"), schema)
			testutil.WriteFile(t, filepath.Join(root, "app/models/order.rb"), "class Order < ApplicationRecord\n  "+tt.body+"\nend\n")
			testutil.WriteFile(t, filepath.Join(root, "app/models/concerns/thing.rb"), "module Thing\nend\n")

			out, stderr, code := runTopLevelForTest(t, []string{"doctor", "--root", root, "--color", "never"})
			if code != 0 || strings.Contains(out, "Models:") {
				t.Errorf("the default checks changed: %d %s %s", code, out, stderr)
			}
			out, stderr, code = runTopLevelForTest(t, []string{"doctor", "--root", root, "--color", "never", "--models"})
			if code != tt.code || !strings.Contains(out, tt.text) || strings.HasSuffix(out, "No blocking errors.\n") != (code == 0) || (stderr == "") != (code == 0) {
				t.Errorf("%d %s %s", code, out, stderr)
			}
			out, stderr, code = runTopLevelForTest(t, []string{"doctor", "--root", root, "--json", "--models", "orders", "Order"})
			if code != tt.code {
				t.Errorf("exit %d: %s", code, stderr)
			}
			if code != 0 {
				assertJSONErrorEnvelope(t, "", stderr, code, "doctor", codeCheckFailed)
			}
			r := doctorReport(t, out)
			if r.Models == nil || r.OK != (tt.code == 0) || r.Models.Selected != 1 || (len(r.Models.Findings) == 0) != (tt.severity == "") {
				t.Fatal(out)
			}
			if tt.severity == "" {
				if !strings.Contains(out, `"findings": []`) {
					t.Error("findings is not an empty list")
				}
			} else if f := r.Models.Findings[0]; f.Severity != tt.severity || f.Location.Path != "app/models/order.rb" || f.Location.StartLine != 2 || f.SchemaPath != "db/schema.rb" {
				t.Errorf("finding = %+v", f)
			}
		})
	}
}

func TestDoctorModelsArguments(t *testing.T) {
	root := doctorRoot(t)
	testutil.WriteFile(t, filepath.Join(root, "app/models/a/order.rb"), "class A::Order < ApplicationRecord\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "app/models/b/order.rb"), "class B::Order < ApplicationRecord\n  belongs_to :\nend\n")
	for _, tt := range []struct {
		args []string
		code string
	}{
		{[]string{"order"}, codeInvalidArgument},
		{[]string{"--models=false", "order"}, codeInvalidArgument},
		{[]string{"--models", "missing"}, codeNotFound},
		{[]string{"--models", "order"}, codeNotFound}, // ambiguous
	} {
		out, stderr, code := runTopLevelForTest(t, append([]string{"doctor", "--root", root, "--json"}, tt.args...))
		assertJSONErrorEnvelope(t, out, stderr, code, "doctor", tt.code)
	}

	testutil.WriteFile(t, filepath.Join(root, "db/schema.rb"), "create_table \"orders\" do |t|\n  t.string \"name\"\nend\n")
	out, stderr, code := runTopLevelForTest(t, []string{"doctor", "--root", root, "--json", "--models", "B::Order"})
	warnings := decodeWarnings(t, out).Warnings
	if code != 0 || !strings.Contains(stderr, filepath.FromSlash("app/models/b/order.rb")) || len(warnings) == 0 || warnings[0]["code"] != warningSyntaxError {
		t.Errorf("%d %s %s", code, out, stderr)
	}
}

func TestDoctorEmptyConditionalRoutes(t *testing.T) {
	root := doctorRoot(t)
	testutil.WriteFile(t, filepath.Join(root, "config/routes.rb"), "Rails.application.routes.draw do\n  if Rails.env.development?\n    # get \"x\", to: \"x#y\"\n  end\n  get \"a\", to: \"x#a\"\nend\n")
	out, stderr, code := runTopLevelForTest(t, []string{"doctor", "--root", root, "--json"})
	if code != 0 || stderr != "" || !doctorReport(t, out).OK {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
}
