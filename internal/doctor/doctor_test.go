package doctor_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/doctor"
	"github.com/janstol/rails-kit/internal/testutil"
)

func inspect(t *testing.T, root string) doctor.Report {
	t.Helper()
	cfg, paths, err := config.LoadWithPaths(root)
	if err != nil {
		t.Fatal(err)
	}
	report, _ := doctor.Inspect(root, cfg, paths)
	if len(report.Checks) != len(paths)+1 || report.Checks[len(paths)].Key != "routes" {
		t.Fatalf("unexpected checks: %+v", report)
	}
	for i, p := range paths {
		if report.Checks[i].Key != p.Key {
			t.Fatalf("check %d = %s, want %s", i, report.Checks[i].Key, p.Key)
		}
	}
	return report
}

func TestPathChecks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, ".rails-kit.yml"), "models_path: app/models\nviews_path: ''\ncontrollers_path: '"+outside+"'\nschema_path: custom.rb\n")
	testutil.WriteFile(t, filepath.Join(root, "test/fixtures"), "")
	if err := os.Mkdir(filepath.Join(root, "Gemfile.lock"), 0755); err != nil {
		t.Fatal(err)
	}
	report := inspect(t, root)
	if report.OK {
		t.Fatal("broken paths passed")
	}
	for _, c := range report.Checks {
		want := "optional"
		switch c.Key {
		case "models_path", "schema_path", "fixtures_path", "gemfile_lock_path":
			want = "error"
			if c.Detail == "" {
				t.Errorf("missing detail for %s", c.Key)
			}
		case "controllers_path":
			want = "ok"
			if c.Path != outside {
				t.Errorf("path = %s", c.Path)
			}
		}
		if c.Status != want {
			t.Errorf("%+v, want %s", c, want)
		}
	}
}

func TestSchemaSelection(t *testing.T) {
	for _, primary := range []string{"custom/schema.rb", "custom/structure.sql"} {
		t.Run(primary, func(t *testing.T) {
			root := t.TempDir()
			testutil.WriteFile(t, filepath.Join(root, ".rails-kit.yml"), "schema_path: "+primary)
			alt := filepath.Join(root, config.AlternateSchemaPath(primary))
			testutil.WriteFile(t, alt, "")
			report := inspect(t, root)
			c := report.Checks[0]
			if !report.OK || c.Status != "ok" || c.Path != filepath.Join(root, primary) || c.SelectedPath != alt {
				t.Fatalf("fallback: %+v", c)
			}
			testutil.WriteFile(t, c.Path, "")
			report = inspect(t, root)
			if !report.OK || report.Checks[0].SelectedPath != "" {
				t.Fatalf("primary: %+v", report.Checks[0])
			}
		})
	}
}
