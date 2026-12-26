package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/janstol/rails-kit/internal/testutil"
)

// warningsEnvelope is a success or error envelope. Its warnings are decoded as plain maps so that unexpected fields show up.
type warningsEnvelope struct {
	Data     json.RawMessage  `json:"data"`
	Error    *jsonError       `json:"error"`
	Warnings []map[string]any `json:"warnings"`
}

func decodeWarnings(t *testing.T, out string) warningsEnvelope {
	t.Helper()
	var envelope warningsEnvelope
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatalf("not one JSON envelope: %v\n%s", err, out)
	}
	return envelope
}

// warningLines renders warnings as "code path:line", and checks that nothing but the documented fields is present.
func warningLines(t *testing.T, warnings []map[string]any) []string {
	t.Helper()
	var lines []string
	for _, w := range warnings {
		location, _ := w["location"].(map[string]any)
		message, _ := w["message"].(string)
		if len(w) != 3 || len(location) != 2 || message == "" {
			t.Errorf("unexpected warning: %v", w)
		}
		lines = append(lines, fmt.Sprintf("%v %v:%v", w["code"], location["path"], location["start_line"]))
	}
	return lines
}

// compactLines drops consecutive repeats: Prism reports one mistake as several errors, often on the same line.
func compactLines(lines []string) []string {
	var compact []string
	for _, line := range lines {
		if len(compact) == 0 || compact[len(compact)-1] != line {
			compact = append(compact, line)
		}
	}
	return compact
}

func assertWarningLines(t *testing.T, warnings []map[string]any, want ...string) {
	t.Helper()
	if got := compactLines(warningLines(t, warnings)); !reflect.DeepEqual(got, want) {
		t.Errorf("warnings = %q, want %q", got, want)
	}
}

func writeWarningsRoot(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "config", "application.rb"), "")
	for name, content := range files {
		testutil.WriteFile(t, filepath.Join(root, filepath.FromSlash(name)), content)
	}
	return root
}

func TestWarningsForSyntaxErrorsInReaders(t *testing.T) {
	cases := []struct{ command, arg, path, class string }{
		{"model", "broken", "app/models/broken.rb", "Broken"},
		{"context", "broken", "app/models/broken.rb", "Broken"},
		{"concerns", "model/broken", "app/models/concerns/broken.rb", "Broken"},
		{"controllers", "broken", "app/controllers/broken_controller.rb", "BrokenController"},
		{"mailers", "broken", "app/mailers/broken_mailer.rb", "BrokenMailer"},
		{"jobs", "broken", "app/jobs/broken_job.rb", "BrokenJob"},
		{"services", "broken", "app/services/broken.rb", "Broken"},
		{"datagrids", "broken", "app/datagrids/broken_datagrid.rb", "BrokenDatagrid"},
		{"helpers", "broken", "app/helpers/broken_helper.rb", "BrokenHelper"},
		{"decorators", "broken", "app/decorators/broken_decorator.rb", "BrokenDecorator"},
		{"formers", "broken", "app/formers/broken_former.rb", "BrokenFormer"},
		{"presenters", "broken", "app/presenters/broken_presenter.rb", "BrokenPresenter"},
		{"validators", "broken", "app/validators/broken_validator.rb", "BrokenValidator"},
	}
	for _, tc := range cases {
		t.Run(tc.command, func(t *testing.T) {
			keyword := "class"
			if tc.command == "concerns" {
				keyword = "module"
			}
			root := writeWarningsRoot(t, map[string]string{tc.path: keyword + " " + tc.class + "\n  def call\n  end\n\n  X = [1\nend\n"})

			run := runTopLevelForTest
			args := []string{tc.command, "--root", root, tc.arg, "--json"}
			if tc.command == "context" {
				run = func(t *testing.T, args []string) (string, string, int) { return runContext(t, root, args[3:]...) }
			}
			stdout, stderr, exitCode := run(t, args)
			if exitCode != 0 {
				t.Fatalf("exit = %d, stderr = %q", exitCode, stderr)
			}

			envelope := decodeWarnings(t, stdout)
			if !strings.Contains(string(envelope.Data), `"`+tc.class+`"`) {
				t.Errorf("data = %s, want the recovered %s", envelope.Data, tc.class)
			}
			assertWarningLines(t, envelope.Warnings, "syntax_error "+tc.path+":6")

			var wantStderr strings.Builder
			for _, w := range envelope.Warnings {
				_, _ = fmt.Fprintf(&wantStderr, "Warning: %s:6: %s\n", filepath.Join(root, filepath.FromSlash(tc.path)), w["message"])
			}
			if stderr != wantStderr.String() {
				t.Errorf("stderr = %q, want %q", stderr, wantStderr.String())
			}
		})
	}
}

func TestWarningsSkeleton(t *testing.T) {
	root := writeWarningsRoot(t, map[string]string{
		"app/services/clean.rb":  "class Clean\nend\n",
		"app/services/broken.rb": "class Broken\n  X = [1\nend\n",
	})
	stdout, stderr, exitCode := runTopLevelForTest(t, []string{"skeleton", "--root", root, "app/services/clean.rb", "app/services/broken.rb", "--json"})
	if exitCode != 0 || stderr != "" {
		t.Fatalf("exit = %d, stderr = %q", exitCode, stderr)
	}
	envelope := decodeWarnings(t, stdout)
	assertWarningLines(t, envelope.Warnings, "syntax_error app/services/broken.rb:3")

	var data skeletonJSON
	if err := json.Unmarshal(envelope.Data, &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Files) != 2 || data.Files[0].ParseErrors != nil || len(data.Files[1].ParseErrors) == 0 {
		t.Errorf("unexpected files: %+v", data.Files)
	}
}

const unsupportedMount = "  mount app_for(:generic), at: \"/engine\"\n"

func TestWarningsStaticRoutes(t *testing.T) {
	draw := func(body string) string { return "Rails.application.routes.draw do\n" + body + "end\n" }
	cases := []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{
			name:  "unsupported route",
			files: map[string]string{"config/routes.rb": draw("  resources :posts, only: :index\n" + unsupportedMount)},
			want:  []string{"unsupported_route config/routes.rb:3"},
		},
		{
			name:  "syntax error",
			files: map[string]string{"config/routes.rb": draw("  get \"/a\", to: \"a#b\"\n  resources :posts, only: [:index\n  resources :users\n")},
			want:  []string{"syntax_error config/routes.rb:4", "syntax_error config/routes.rb:5"},
		},
		{
			name: "syntax errors before unsupported routes",
			files: map[string]string{
				"config/routes.rb":       draw(unsupportedMount + "  draw :admin\n"),
				"config/routes/admin.rb": "resources :users, only: [:index\n",
			},
			want: []string{"syntax_error config/routes/admin.rb:2", "syntax_error config/routes/admin.rb:1", "unsupported_route config/routes.rb:2"},
		},
		{
			name:  "no usable tree",
			files: map[string]string{"config/routes.rb": ")\n"},
			want:  []string{"syntax_error config/routes.rb:1"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := writeWarningsRoot(t, tc.files)
			stdout, stderr, exitCode := runRoutesFilter(t, root, "--static", "--json")
			if exitCode != 0 {
				t.Fatalf("exit = %d, stderr = %q", exitCode, stderr)
			}
			envelope := decodeWarnings(t, stdout)
			assertWarningLines(t, envelope.Warnings, tc.want...)
			if got := strings.Count(stderr, "Warning: "); got != len(envelope.Warnings) {
				t.Errorf("stderr has %d warnings, JSON has %d: %q", got, len(envelope.Warnings), stderr)
			}
		})
	}
}

func TestWarningsAreReportedOnce(t *testing.T) {
	root := writeWarningsRoot(t, map[string]string{"config/routes.rb": "Rails.application.routes.draw do\n  concern :mountable do\n  " + unsupportedMount +
		"  end\n  namespace :a do\n    concerns :mountable\n  end\n  concerns :mountable\nend\n"})
	stdout, stderr, _ := runRoutesFilter(t, root, "--static", "--json")
	if got := warningLines(t, decodeWarnings(t, stdout).Warnings); !reflect.DeepEqual(got, []string{"unsupported_route config/routes.rb:3"}) {
		t.Errorf("warnings = %q", got)
	}
	if got := strings.Count(stderr, "Warning: "); got != 1 {
		t.Errorf("stderr has %d warnings: %q", got, stderr)
	}
}

func TestWarningsKeepDifferentMessagesForOneLine(t *testing.T) {
	first := newWarning("app", warningSyntaxError, filepath.Join("app", "a.rb"), 1, "one")
	second := newWarning("app", warningSyntaxError, filepath.Join("app", "a.rb"), 1, "two")
	if got := uniqueWarnings([]jsonWarning{first, second, first}); !reflect.DeepEqual(got, []jsonWarning{first, second}) {
		t.Errorf("uniqueWarnings = %+v", got)
	}
}

func TestWarningsContext(t *testing.T) {
	const broken = "  X = [1\nend\n"
	root := writeWarningsRoot(t, map[string]string{
		"app/models/order.rb":    "class Order < Purchase\n" + broken,
		"app/models/purchase.rb": "\nclass Purchase < ApplicationRecord\n" + broken,
		"config/routes.rb":       "Rails.application.routes.draw do\n" + unsupportedMount + "  draw :admin\nend\n",
		"config/routes/admin.rb": "resources :users, only: [:index\n",
		"db/schema.rb":           "ActiveRecord::Schema[7.2].define(version: 1) do\n  create_table \"purchases\" do |t|\n  end\nend\n",
	})

	stdout, stderr, exitCode := runContext(t, root, "order", "--json")
	if exitCode != 0 {
		t.Fatalf("exit = %d, stderr = %q", exitCode, stderr)
	}
	assertWarningLines(t, decodeWarnings(t, stdout).Warnings,
		"syntax_error app/models/order.rb:3",
		"syntax_error app/models/purchase.rb:4",
		"syntax_error config/routes/admin.rb:2",
		"syntax_error config/routes/admin.rb:1",
		"unsupported_route config/routes.rb:2")
	if data := contextData(t, stdout); data.Schema == nil || data.Schema.Table != "purchases" {
		t.Errorf("schema = %+v, want purchases", data.Schema)
	}

	stdout, _, _ = runContext(t, root, "order", "--only", "related", "--json")
	assertWarningLines(t, decodeWarnings(t, stdout).Warnings, "syntax_error app/models/order.rb:3")
}

func TestWarningPaths(t *testing.T) {
	t.Run("relative root", func(t *testing.T) {
		root := writeWarningsRoot(t, map[string]string{
			"config/routes.rb":       "Rails.application.routes.draw do\n" + unsupportedMount + "  draw :admin\nend\n",
			"config/routes/admin.rb": unsupportedMount,
		})
		t.Chdir(filepath.Dir(root))
		stdout, stderr, _ := runRoutesFilter(t, filepath.Base(root), "--static", "--json")
		assertWarningLines(t, decodeWarnings(t, stdout).Warnings, "unsupported_route config/routes.rb:2", "unsupported_route config/routes/admin.rb:1")
		// The text keeps the path the file was read from.
		if want := "Warning: " + filepath.Join(filepath.Base(root), "config", "routes.rb") + ":2: "; !strings.HasPrefix(stderr, want) {
			t.Errorf("stderr = %q, want prefix %q", stderr, want)
		}
	})

	t.Run("outside root", func(t *testing.T) {
		models := t.TempDir()
		modelPath := filepath.Join(models, "broken.rb")
		testutil.WriteFile(t, modelPath, "class Broken\n  X = [1\nend\n")
		root := writeWarningsRoot(t, map[string]string{".rails-kit.yml": "models_path: " + models + "\n"})
		stdout, _, _ := runTopLevelForTest(t, []string{"model", "--root", root, "broken", "--json"})
		assertWarningLines(t, decodeWarnings(t, stdout).Warnings, "syntax_error "+filepath.ToSlash(modelPath)+":3")
	})
}

func TestWarningsWithFatalError(t *testing.T) {
	root := writeWarningsRoot(t, map[string]string{"config/routes.rb": "Rails.application.routes.draw do\n  resources :posts\n" + unsupportedMount + "end\n"})
	const message = "filtering routes: no routes matching: nomatch"

	stdout, stderr, exitCode := runRoutesFilter(t, root, "nomatch", "--static", "--json")
	assertRoutesJSONError(t, stdout, stderr, exitCode, codeNotFound, message)
	assertWarningLines(t, decodeWarnings(t, stderr).Warnings, "unsupported_route config/routes.rb:3")

	stdout, stderr, exitCode = runRoutesFilter(t, root, "nomatch", "--static")
	want := "Warning: " + filepath.Join(root, "config", "routes.rb") + ":3: dynamic mount target is not modeled: " + strings.TrimSpace(unsupportedMount) + "\nError: " + message + "\n"
	if exitCode != 1 || stdout != "" || stderr != want {
		t.Errorf("exit = %d, stdout = %q, stderr = %q, want %q", exitCode, stdout, stderr, want)
	}

	testutil.WriteFile(t, filepath.Join(root, "config", "routes.rb"), "Rails.application.routes.draw do\n  resources :posts\nend\n")
	_, stderr, _ = runRoutesFilter(t, root, "nomatch", "--static", "--json")
	if strings.Contains(stderr, `"warnings"`) {
		t.Errorf("error without warnings has a warnings field: %s", stderr)
	}
}

func TestWarningsWatchJSON(t *testing.T) {
	root := writeWarningsRoot(t, map[string]string{"config/routes.rb": "Rails.application.routes.draw do\n  resources :posts\n" + unsupportedMount + "end\n"})
	prevStatic, prevWatch, prevInterval := routesStatic, routesWatch, routesWatchInterval
	t.Cleanup(func() { routesStatic, routesWatch, routesWatchInterval = prevStatic, prevWatch, prevInterval })
	routesStatic, routesWatch, routesWatchInterval = true, true, 100*time.Millisecond

	// A canceled context stops the loop after the first render.
	prevCtx := routesCmd.Context()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	routesCmd.SetContext(ctx)
	t.Cleanup(func() { routesCmd.SetContext(prevCtx) })

	stdout, stderr, err := runCmdForTestJSON(t, routesCmd, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertWarningLines(t, decodeWarnings(t, stdout).Warnings, "unsupported_route config/routes.rb:3")
	if strings.Count(stderr, "Warning: ") != 1 {
		t.Errorf("stderr = %q, want one warning", stderr)
	}

	stdout, stderr, err = runCmdForTestJSON(t, routesCmd, root, []string{"nomatch"})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	if stdout != "" || len(lines) != 2 || !strings.HasPrefix(lines[0], "Warning: ") || lines[1] != "filtering routes: no routes matching: nomatch" {
		t.Errorf("stdout = %q, stderr = %q", stdout, stderr)
	}
}

func TestWarningsResourceOptionsJSON(t *testing.T) {
	root := writeWarningsRoot(t, map[string]string{
		"config/routes.rb": "Rails.application.routes.draw do\n  resources :posts, only: :index\n  resources :comments, only: :index, shallow: true\nend\n",
	})
	stdout, _, exitCode := runRoutesFilter(t, root, "--static", "--json")
	if exitCode != 0 {
		t.Fatalf("exit = %d", exitCode)
	}
	assertWarningLines(t, decodeWarnings(t, stdout).Warnings, "unsupported_route config/routes.rb:3")
}

const strictFailure = "--strict found incomplete parsing results"

func TestStrictReports(t *testing.T) {
	root := writeWarningsRoot(t, map[string]string{
		"app/models/order.rb":    "class Order < Purchase\nend\n",
		"app/models/purchase.rb": "class Purchase < ApplicationRecord\n  X = [1\nend\n",
		"app/models/user.rb":     "class User < ApplicationRecord\nend\n",
		"config/routes.rb":       "Rails.application.routes.draw do\n  resources :users\n  concern :bad do\n" + unsupportedMount + "  end\n  concerns :bad\n  concerns :bad\nend\n",
	})
	for _, tc := range []struct {
		name, command, warning string
		args                   []string
		exit                   int
	}{
		{"clean model", "model", "", []string{"user"}, 0},
		{"syntax", "model", "syntax_error", []string{"purchase", "--locations"}, 0},
		{"parent", "model", "syntax_error", []string{"order", "--inherited"}, 0},
		{"missing model", "model", "", []string{"absent"}, 1},
		{"optional schema", "context", "", []string{"user", "--only", "schema"}, 0},
		{"context routes", "context", "unsupported_route", []string{"user"}, 0},
		{"missing context", "context", "", []string{"absent"}, 1},
		{"filtered", "routes", "unsupported_route", []string{"--static", "users"}, 0},
		{"fatal filter", "routes", "", []string{"--static", "absent"}, 1},
	} {
		for _, format := range []string{"text", "json"} {
			t.Run(tc.name+"/"+format, func(t *testing.T) {
				t.Cleanup(func() { modelInherited, modelLocations = false, false })
				runCommand := func(args ...string) (string, string, int) {
					switch tc.command {
					case "routes":
						return runRoutesTopLevel(t, root, args...)
					case "context":
						return runContext(t, root, args...)
					default:
						return runTopLevelForTest(t, append([]string{"model", "--root", root}, args...))
					}
				}
				args := tc.args
				if format == "json" {
					args = append(args, "--json")
				}
				out, diagnostics, status := runCommand(args...)
				stdout, stderr, exit := runCommand(append(args, "--strict")...)
				if status != tc.exit || (out == "") != (status == 1) || stdout != out {
					t.Fatalf("default (%d) %q %q, strict (%d) %q %q", status, out, diagnostics, exit, stdout, stderr)
				}
				if tc.warning == "" {
					if exit != status || stderr != diagnostics {
						t.Errorf("exit %d, stderr %q, want %d %q", exit, stderr, status, diagnostics)
					}
					return
				}
				if exit != 1 || !strings.Contains(diagnostics, "Warning: ") {
					t.Fatalf("exit %d, default stderr %q", exit, diagnostics)
				}
				if format == "json" {
					assertCheckFailure(t, stderr, tc.command, strictFailure)
					warnings := decodeWarnings(t, stdout).Warnings
					if len(warnings) == 0 || warnings[0]["code"] != tc.warning || (tc.warning == "unsupported_route" && len(warnings) != 1) {
						t.Errorf("warnings: %v", warnings)
					}
				} else if stderr != diagnostics+"Error: "+strictFailure+"\n" {
					t.Errorf("stderr %q", stderr)
				}
			})
		}
	}
}

func TestStrictRouteFlags(t *testing.T) {
	root := writeCheckRoot(t)
	for _, tc := range []struct {
		args    []string
		message string
	}{
		{nil, "--strict requires --static"},
		{[]string{"--static", "--watch"}, "--strict cannot be combined with --watch"},
	} {
		stdout, stderr, exit := runRoutesTopLevel(t, root, append([]string{"--strict", "--json"}, tc.args...)...)
		assertRoutesJSONError(t, stdout, stderr, exit, codeInvalidArgument, tc.message)
	}
}
