package modelcontext

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/janstol/rails-kit/internal/testutil"
)

func TestChangesEvidence(t *testing.T) {
	repo := t.TempDir()
	testutil.InitGitRepo(t, repo)
	write := func(name, content string) { testutil.WriteFile(t, filepath.Join(repo, name), content) }
	const route = "get 'ping', to: 'health#index'\n"
	const draw = "Rails.application.routes.draw do\n"
	const orders = "create_table 'orders' do |t|\n end\n"
	write("app/models/a/order.rb", "class A::Order < ApplicationRecord\nend")
	write("app/models/b/order.rb", "class B::Order < ApplicationRecord\nend")
	write("app/controllers/health_controller.rb", "# health")
	write("app/services/orders/create.rb", "class Create\nend")
	write("config/routes.rb", draw+route+"end")
	write("db/schema.rb", orders)
	write("README", "original")
	testutil.GitCommit(t, repo, "app", "config", "db", "README")
	collect := func() *Batch {
		t.Helper()
		b, err := CollectChanges(repo, "HEAD", false, map[string]bool{SectionModel: true, SectionSchema: true, SectionRoutes: true, SectionRelated: true})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	write("README", "updated")
	if b := collect(); len(b.Changes) != 0 || len(b.Unavailable) != 0 {
		t.Fatal(b)
	}
	write("config/routes.rb", draw+"\n"+route+"end")
	if b := collect(); len(*b.Routes) != 0 {
		t.Fatal(b)
	}
	write("config/routes.rb", draw+route+route+"end")
	if b := collect(); len(*b.Routes) != 1 || (*b.Routes)[0].Status != "added" || (*b.Routes)[0].Location.StartLine != 3 {
		t.Fatal(b)
	}
	write("config/routes.rb", draw+route+"end")
	write("db/schema.rb", orders+"create_table 'unmatched' do |t|\nend\n")
	if b := collect(); b.Schema == nil || len(b.Schema.Added) != 1 || len(b.Models) != 0 {
		t.Fatal(b)
	}
	write("db/schema.rb", strings.Replace(orders, " end", " t.string :sku\n end", 1))
	if b := collect(); len(b.Models) != 2 || len(b.Models[0].Evidence) != 2 {
		t.Fatal(b)
	}
	write("db/schema.rb", orders)
	write("app/controllers/health_controller.rb", "# check")
	write("app/views/orders/index.html.erb", "")
	testutil.Git(t, repo, "add", "app/views")
	if err := os.Remove(filepath.Join(repo, "app/services/orders/create.rb")); err != nil {
		t.Fatal(err)
	}
	b := collect()
	if len(b.Models) != 2 || len(*b.Routes) != 1 || (*b.Routes)[0].Status != "controller" {
		t.Fatal(b)
	}
	for _, m := range b.Models {
		if len(m.Evidence) != 2 || m.Evidence[0].Match != "ambiguous" || m.Evidence[0].Side != "before" || m.Evidence[1].Side != "after" {
			t.Fatal(m)
		}
	}
	testutil.Git(t, repo, "mv", "app/models/a/order.rb", "app/models/a/invoice.rb")
	if b := collect(); len(b.Models) != 3 || b.Models[0].Path != "app/models/a/invoice.rb" || b.Models[1].Evidence[0].Side != "before" {
		t.Fatal(b)
	}
}

func TestChangesLargeBatch(t *testing.T) {
	repo := t.TempDir()
	testutil.InitGitRepo(t, repo)
	const count = 150
	for i := range count {
		testutil.WriteFile(t, filepath.Join(repo, fmt.Sprintf("app/models/item%d.rb", i)), fmt.Sprintf("class Item%d < ApplicationRecord\nend", i))
		testutil.WriteFile(t, filepath.Join(repo, fmt.Sprintf("test/models/item%d_test.rb", i)), "")
	}
	testutil.Git(t, repo, "add", "app", "test")
	start := time.Now()
	b, err := CollectChanges(repo, "", true, map[string]bool{SectionModel: true, SectionRelated: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Models) != count || len(b.Changes) != 2*count || b.Base != "" {
		t.Fatal(len(b.Models), len(b.Changes), b.Base)
	}
	for _, m := range b.Models {
		if len(m.Related) != 1 || len(m.Evidence) != 2 {
			t.Fatal(m)
		}
	}
	t.Logf("%d paths, %d models in %s", len(b.Changes), len(b.Models), time.Since(start))
}

func TestChangesSnapshotLimits(t *testing.T) {
	repo := t.TempDir()
	testutil.InitGitRepo(t, repo)
	write := func(name, content string) { testutil.WriteFile(t, filepath.Join(repo, name), content) }
	write("db/schema.rb", "create_table 'orders' do |t|\nend\n")
	write("app/models/order.rb", "class Order < ApplicationRecord\nend\n")
	testutil.GitCommit(t, repo, "db", "app")
	testutil.Git(t, repo, "mv", "db/schema.rb", "db/structure.sql")
	write("db/structure.sql", "CREATE TABLE orders (id integer);")
	write("db/migrate/123_change_orders.rb", "# change orders")
	if err := os.Symlink("order.rb", filepath.Join(repo, "app/models/alias.rb")); err != nil {
		t.Skip(err)
	}
	testutil.Git(t, repo, "add", "db", "app")
	selected := map[string]bool{SectionModel: true, SectionSchema: true}
	b, err := CollectChanges(repo, "", true, selected)
	if err != nil {
		t.Fatal(err)
	}
	if b.Schema != nil || len(b.Models) != 0 {
		t.Fatal(b)
	}
	for _, expected := range []string{"different schema formats", "file evidence only", "alias.rb is a link"} {
		if !strings.Contains(fmt.Sprint(b.Unavailable), expected) {
			t.Fatal(b.Unavailable)
		}
	}
	write(".rails-kit.yml", "models_path: ../other\n")
	if _, err := CollectChanges(repo, "", true, selected); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, repo, "add", ".rails-kit.yml")
	if _, err := CollectChanges(repo, "", true, selected); err == nil || !strings.Contains(err.Error(), "must stay inside") || strings.Contains(err.Error(), "rails-kit-context-") {
		t.Fatal(err)
	}
}
