package related_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/related"
	"github.com/janstol/rails-kit/internal/testutil"
)

func TestResolveLookup_AmbiguousBareName(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "admin", "dashboard.rb"), "class Admin::Dashboard\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "analytics", "dashboard.rb"), "class Analytics::Dashboard\nend\n")

	_, _, err := related.ResolveLookup(root, defaultLookupTestConfig(), "dashboard", pluralize.Default())
	if err == nil {
		t.Fatal("expected ambiguity error")
	}
	if !strings.Contains(err.Error(), "ambiguous model name") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestResolveLookup_UniqueNamespacedModel(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "admin", "dashboard.rb"), "class Admin::Dashboard\nend\n")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "dashboard", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "admin/dashboard" {
		t.Fatalf("name = %q, want admin/dashboard", name)
	}
	if plural != "dashboards" {
		t.Fatalf("plural = %q, want dashboards", plural)
	}
}

func TestResolveLookup_MissingModelsPath(t *testing.T) {
	root := t.TempDir()

	cfg := defaultLookupTestConfig()
	cfg.ModelsPath = "lib/missing_models"
	_, _, err := related.ResolveLookup(root, cfg, "user", pluralize.Default())
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "models path") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestResolveLookup_NamespacedModelMustExist(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "app", "models"), 0o755); err != nil {
		t.Fatal(err)
	}
	testutil.WriteFile(t, filepath.Join(root, "app", "controllers", "admin", "dashboards_controller.rb"), "class Admin::DashboardsController\nend\n")

	_, _, err := related.ResolveLookup(root, defaultLookupTestConfig(), "admin/dashboard", pluralize.Default())
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "model file not found") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestResolveLookup_ControllerPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "app", "controllers", "users_controller.rb"), "class UsersController\nend\n")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "app/controllers/users_controller.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_ViewPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "app", "views", "users", "show.html.erb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "app/views/users/show.html.erb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_NamespacedDeepViewPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "admin", "billing", "invoice.rb"), "class Admin::Billing::Invoice\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "app", "views", "admin", "billing", "invoices", "shared", "_form.html.erb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "app/views/admin/billing/invoices/shared/_form.html.erb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "admin/billing/invoice" {
		t.Fatalf("name = %q, want admin/billing/invoice", name)
	}
	if plural != "invoices" {
		t.Fatalf("plural = %q, want invoices", plural)
	}
}

func TestResolveLookup_ServicePath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "app", "services", "user_export_service.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "app/services/user_export_service.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_FormerPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "app", "formers", "user_former.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "app/formers/user_former.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_DecoratorPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "app", "decorators", "user_decorator.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "app/decorators/user_decorator.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_DatagridPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "admin", "dashboard.rb"), "class Admin::Dashboard\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "app", "datagrids", "admin", "dashboards_datagrid.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "app/datagrids/admin/dashboards_datagrid.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "admin/dashboard" {
		t.Fatalf("name = %q, want admin/dashboard", name)
	}
	if plural != "dashboards" {
		t.Fatalf("plural = %q, want dashboards", plural)
	}
}

func TestResolveLookup_ControllerSpecPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "spec", "controllers", "users_controller_spec.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "spec/controllers/users_controller_spec.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_UnsupportedPath(t *testing.T) {
	root := t.TempDir()

	_, _, err := related.ResolveLookup(root, defaultLookupTestConfig(), "app/unknown/user_thing.rb", pluralize.Default())
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "unsupported related path") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestResolveLookup_JobPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "app", "jobs", "user_job.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "app/jobs/user_job.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_MailerPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "app", "mailers", "user_mailer.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "app/mailers/user_mailer.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_FixturePath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "test", "fixtures", "users.yml"), "alice:\n  name: Alice\n")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "test/fixtures/users.yml", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_BareYML(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "users.yml", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_DeepNestedNamespace(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "admin", "billing", "invoice.rb"), "class Admin::Billing::Invoice\nend\n")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "app/models/admin/billing/invoice.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "admin/billing/invoice" {
		t.Fatalf("name = %q, want admin/billing/invoice", name)
	}
	if plural != "invoices" {
		t.Fatalf("plural = %q, want invoices", plural)
	}
}

func TestResolveLookup_BackslashNamespaceInput(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "admin", "dashboard.rb"), "class Admin::Dashboard\nend\n")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), `admin\dashboard`, pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if filepath.ToSlash(name) != "admin/dashboard" {
		t.Fatalf("name = %q, want admin/dashboard", name)
	}
	if plural != "dashboards" {
		t.Fatalf("plural = %q, want dashboards", plural)
	}
}

func TestResolveLookup_AbsoluteFixturePath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "test", "fixtures", "users.yml"), "alice:\n  name: Alice\n")

	absPath := filepath.Join(root, "test", "fixtures", "users.yml")
	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), absPath, pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_ConfiguredSpecFixtures(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "spec", "fixtures", "users.yml"), "alice:\n  name: Alice\n")

	cfg := defaultLookupTestConfig()
	cfg.FixturesPath = "spec/fixtures"
	name, plural, err := related.ResolveLookup(root, cfg, "spec/fixtures/users.yml", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_SpecModelPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "spec", "models", "user_spec.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "spec/models/user_spec.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_AbsoluteControllerPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "app", "controllers", "users_controller.rb"), "class UsersController\nend\n")

	absPath := filepath.Join(root, "app", "controllers", "users_controller.rb")
	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), absPath, pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_AbsoluteViewPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "app", "views", "users", "show.html.erb"), "")

	absPath := filepath.Join(root, "app", "views", "users", "show.html.erb")
	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), absPath, pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_AbsoluteServicePath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "app", "services", "user_export_service.rb"), "")

	absPath := filepath.Join(root, "app", "services", "user_export_service.rb")
	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), absPath, pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_RequestSpecPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "spec", "requests", "users_spec.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "spec/requests/users_spec.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_SystemSpecPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "spec", "system", "users_spec.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "spec/system/users_spec.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_SystemTestPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "test", "system", "users_test.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "test/system/users_test.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_HelperSpecPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "spec", "helpers", "users_helper_spec.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "spec/helpers/users_helper_spec.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_HelperTestPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "test", "helpers", "users_helper_test.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "test/helpers/users_helper_test.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_HelperPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "app", "helpers", "users_helper.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "app/helpers/users_helper.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_HelperPathNamespaced(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "admin", "report.rb"), "class Admin::Report\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "app", "helpers", "admin", "reports_helper.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "app/helpers/admin/reports_helper.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "admin/report" {
		t.Fatalf("name = %q, want admin/report", name)
	}
	if plural != "reports" {
		t.Fatalf("plural = %q, want reports", plural)
	}
}

func TestResolveLookup_JobSpecPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "spec", "jobs", "user_job_spec.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "spec/jobs/user_job_spec.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_JobTestPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "test", "jobs", "user_job_test.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "test/jobs/user_job_test.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_MailerSpecPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "spec", "mailers", "user_mailer_spec.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "spec/mailers/user_mailer_spec.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_MailerTestPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "test", "mailers", "user_mailer_test.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "test/mailers/user_mailer_test.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_ServiceSpecPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "spec", "services", "user_export_service_spec.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "spec/services/user_export_service_spec.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func TestResolveLookup_ServiceTestPath(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "user.rb"), "class User\nend\n")
	testutil.WriteFile(t, filepath.Join(root, "test", "services", "user_export_service_test.rb"), "")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "test/services/user_export_service_test.rb", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "user" {
		t.Fatalf("name = %q, want user", name)
	}
	if plural != "users" {
		t.Fatalf("plural = %q, want users", plural)
	}
}

func defaultLookupTestConfig() config.Config {
	return config.Defaults()
}

func TestResolveLookup_PluralName(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "app", "models", "order_item.rb"), "class OrderItem\nend\n")

	name, plural, err := related.ResolveLookup(root, defaultLookupTestConfig(), "order_items", pluralize.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if name != "order_item" {
		t.Fatalf("name = %q, want order_item", name)
	}
	if plural != "order_items" {
		t.Fatalf("plural = %q, want order_items", plural)
	}
}

func TestResolveLookup_RailsSingulars(t *testing.T) {
	tests := []struct {
		name       string
		cfg        config.Config
		models     []string
		input      string
		wantName   string
		wantPlural string
	}{
		{"name", defaultLookupTestConfig(), []string{"course"}, "courses", "course", "courses"},
		{"controller", defaultLookupTestConfig(), []string{"house"}, "app/controllers/houses_controller.rb", "house", "houses"},
		{"namespaced controller", defaultLookupTestConfig(), []string{"admin/movie", "movie"}, "app/controllers/admin/movies_controller.rb", "admin/movie", "movies"},
		{"nested view", defaultLookupTestConfig(), []string{"admin/house", "admin"}, "app/views/admin/houses/shared/_form.html.erb", "admin/house", "houses"},
		{"service before shorter model", defaultLookupTestConfig(), []string{"movie", "movie_case"}, "app/services/movie_cases_export_service.rb", "movie_case", "movie_cases"},
		{"yml fixture", defaultLookupTestConfig(), []string{"course"}, "test/fixtures/courses.yml", "course", "courses"},
		{"yaml fixture", defaultLookupTestConfig(), []string{"admin/case"}, "test/fixtures/admin/cases.yaml", "admin/case", "cases"},
		{"spec fixture", defaultLookupTestConfig(), []string{"response"}, "spec/fixtures/responses.yml", "response", "responses"},
		{"bare fixture", defaultLookupTestConfig(), []string{"admin/house"}, "houses.yml", "admin/house", "houses"},
		{"existing singular wins", defaultLookupTestConfig(), []string{"ax", "axis"}, "app/controllers/axes_controller.rb", "ax", "axes"},
		{"existing singular of a fixture wins", defaultLookupTestConfig(), []string{"ax", "axis"}, "test/fixtures/axes.yml", "ax", "axes"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for _, name := range tc.models {
				testutil.WriteFile(t, filepath.Join(root, "app", "models", filepath.FromSlash(name)+".rb"), "")
			}
			name, plural, err := related.ResolveLookup(root, tc.cfg, tc.input, pluralize.Default())
			if err != nil {
				t.Fatal(err)
			}
			if name != tc.wantName || plural != tc.wantPlural {
				t.Errorf("got %q and %q, want %q and %q", name, plural, tc.wantName, tc.wantPlural)
			}
		})
	}
}

func TestResolveLookup_SingularErrors(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"user", "billing/movie", "crm/movie"} {
		testutil.WriteFile(t, filepath.Join(root, "app", "models", filepath.FromSlash(name)+".rb"), "")
	}
	p := pluralize.New(map[string]string{"": "blank"})
	for input, want := range map[string]string{
		"app/controllers/houses_controller.rb":  "(tried: hous, house)",
		"app/controllers/widgets_controller.rb": "(tried: widget)",
		"test/fixtures/houses.yml":              "model file not found for 'hous'",
		"test/fixtures/movies.yml":              "ambiguous model name 'movie'",
		"test/fixtures/blank.yml":               "model file not found",
	} {
		if _, _, err := related.ResolveLookup(root, defaultLookupTestConfig(), input, p); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want an error with %q", input, err, want)
		}
	}
}

func TestServiceEnclosingResource(t *testing.T) {
	root := t.TempDir()
	cfg := config.Defaults()
	cfg.ServicesPath = "operations"
	p := pluralize.New(map[string]string{"person": "folk"})
	testutil.WriteFile(t, filepath.Join(root, "app/models/admin/person.rb"), "")
	testutil.WriteFile(t, filepath.Join(root, "operations/admin/folk/create.rb"), "")
	name, plural, err := related.ResolveLookup(root, cfg, "operations/admin/folk/create.rb", p)
	if err != nil || name != "admin/person" || plural != "folk" {
		t.Fatalf("got %q %q %v", name, plural, err)
	}
}
