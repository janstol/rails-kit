package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/janstol/rails-kit/internal/modelcontext"
	"github.com/janstol/rails-kit/internal/testutil"
)

func TestGitContextSides(t *testing.T) {
	const routes = "Rails.application.routes.draw do\n  draw :shop\nend\n"
	root := writeContextRoot(t, map[string]string{"config/routes.rb": routes, "spec/models/order_spec.rb": "describe Order", "app/services/orders/create.rb": "class Create\nend"})
	testutil.InitGitRepo(t, root)
	write := func(file, data string) { testutil.WriteFile(t, filepath.Join(root, file), data) }
	update := func(label string) {
		write(".rails-kit.yml", "models_path: custom models\nservices_path: "+label+"\n")
		write("custom models/order.rb", "class Order < ApplicationRecord\n # "+label+"\nend\n")
		write("config/routes/shop.rb", "get '"+label+"', to: 'orders#index'\n")
		write("db/schema.rb", "create_table 'orders' do |t|\n t.string :"+label+"\nend\n")
	}
	update("base")
	write("staged/orders/create.rb", "")
	write("working/orders/send.rb", "")
	testutil.GitCommit(t, root, "config", "custom models", "spec", "db", ".rails-kit.yml", "staged", "working")
	update("staged")
	testutil.Git(t, root, "add", "config", "custom models", "db", ".rails-kit.yml")
	bin := t.TempDir()
	marker := filepath.Join(bin, "boot")
	testutil.WriteFakeBundleEditing(t, bin, marker, "called", "")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	run := func(args ...string) string {
		out, stderr, code := runContext(t, root, args...)
		if code != 0 || stderr != "" || strings.Contains(out, "rails-kit-context-") {
			t.Fatalf("%d: %s %s", code, stderr, out)
		}
		return out
	}
	before := run("--staged", "--json")
	update("working")
	write("custom models/untracked.rb", "class Untracked\nend")
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	index, head, file := read(".git/index"), testutil.Git(t, root, "rev-parse", "HEAD"), read("custom models/order.rb")
	if got := run("--staged", "--json"); got != before {
		t.Fatalf("staged changed\n%s\n%s", before, got)
	}
	var data modelcontext.Batch
	unwrapJSONEnvelope(t, before, "context", &data)
	if data.Base != head || data.Mode != "staged" || len(data.Models) != 1 || len(data.Models[0].Evidence) < 4 || data.Schema == nil || len(data.Schema.Changed) != 1 || data.Routes == nil || len(*data.Routes) != 2 {
		t.Fatal(before)
	}
	for _, expected := range []string{"staged/orders/create.rb", "spec/models/order_spec.rb", "config/routes/shop.rb", "/staged", "custom models/order.rb"} {
		if !strings.Contains(before, expected) {
			t.Errorf("missing %s: %s", expected, before)
		}
	}
	diff := run("--diff", "HEAD", "--json")
	if strings.Contains(diff, "untracked") || !strings.Contains(diff, "working/orders/send.rb") || !strings.Contains(diff, "/working") {
		t.Fatal(diff)
	}
	if a, b := run("--diff", "HEAD"), run("--diff", "HEAD"); a != b || !strings.Contains(a, "config/routes/shop.rb:1") {
		t.Fatal(a, b)
	}
	if index != read(".git/index") || head != testutil.Git(t, root, "rev-parse", "HEAD") || file != read("custom models/order.rb") {
		t.Fatal("repository changed")
	}
	for _, name := range []string{marker, filepath.Join(root, "tmp")} {
		if _, err := os.Stat(name); !os.IsNotExist(err) {
			t.Fatal(name, err)
		}
	}
}

func TestGitContextValidation(t *testing.T) {
	root := writeContextRoot(t, nil)
	testutil.InitGitRepo(t, root)
	for _, args := range [][]string{{"--diff="}, {"--diff", " "}, {"--diff", "missing"}, {"--diff", "HEAD", "--staged"}, {"--diff", "HEAD", "order"}, {"order", "--staged"}} {
		out, stderr, code := runContext(t, root, append(args, "--json")...)
		assertJSONErrorEnvelope(t, out, stderr, code, "context", codeInvalidArgument)
	}
	testutil.WriteFile(t, filepath.Join(root, "app/models/order.rb"), "class Order < ApplicationRecord\n def broken(\n")
	testutil.Git(t, root, "add", "app/models/order.rb")
	out, stderr, code := runContext(t, root, "--staged", "--strict", "--json")
	if code != 1 || !strings.Contains(out, "syntax_error") || !strings.Contains(stderr, "check_failed") {
		t.Fatal(out, stderr, code)
	}
	out, stderr, code = runContext(t, root, "--staged", "--only=related", "--strict", "--json")
	if code != 0 || strings.Contains(out, "syntax_error") || strings.Contains(out, "definitions") || !strings.Contains(out, "order.rb") {
		t.Fatal(out, stderr, code)
	}
}
