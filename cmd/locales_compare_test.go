package cmd

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/pflag"

	"github.com/janstol/rails-kit/internal/testutil"
)

// runLocales runs `locales` against the comparison fixture through the top-level entry point. Flags keep their value and Changed state between runs, so both are reset.
func runLocales(t *testing.T, args ...string) (stdout, stderr string, exitCode int) {
	t.Helper()
	root, err := filepath.Abs("testdata/locale_compare")
	if err != nil {
		t.Fatal(err)
	}
	return runLocalesAt(t, root, args...)
}

func runLocalesAt(t *testing.T, root string, args ...string) (stdout, stderr string, exitCode int) {
	t.Helper()
	reset := func() {
		localesCmd.LocalFlags().VisitAll(func(f *pflag.Flag) {
			if f.Name == "missing" || f.Name == "against" || f.Name == "check" {
				_ = f.Value.Set(f.DefValue)
				f.Changed = false
			}
		})
	}
	reset()
	t.Cleanup(reset)
	return runTopLevelForTest(t, append([]string{"locales", "--root", root}, args...))
}

func jsonErrorOf(t *testing.T, stderr string) jsonError {
	t.Helper()
	var envelope jsonErrorEnvelope
	if err := json.Unmarshal([]byte(stderr), &envelope); err != nil {
		t.Fatalf("stderr is not one JSON envelope: %v\nstderr: %s", err, stderr)
	}
	return envelope.Error
}

func TestLocalesCompare(t *testing.T) {
	const summary = "cs has 2 missing keys, 2 keys with a different structure and 2 placeholder differences"
	problems := []string{"--missing", "cs", "--against", "en"}
	clean := []string{"--missing", "de", "--against", "en"}

	for _, tt := range []struct {
		name   string
		args   []string
		golden string
		failed bool
	}{
		{"problems", problems, "locales_compare", false},
		{"problems with check", append(problems, "--check"), "locales_compare", true},
		{"clean", clean, "locales_compare_clean", false},
		{"clean with check", append(clean, "--check"), "locales_compare_clean", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			wantExit := 0
			if tt.failed {
				wantExit = 1
			}

			stdout, stderr, exitCode := runLocales(t, tt.args...)
			compareGolden(t, filepath.Join("testdata/golden", tt.golden+".golden"), stdout)
			wantStderr := ""
			if tt.failed {
				wantStderr = "Error: " + summary + "\n"
			}
			if exitCode != wantExit || stderr != wantStderr {
				t.Errorf("text: exit = %d, stderr = %q", exitCode, stderr)
			}

			stdout, stderr, exitCode = runLocales(t, append(tt.args, "--json")...)
			compareGolden(t, filepath.Join("testdata/golden", tt.golden+"_json.golden"), stdout)
			if exitCode != wantExit {
				t.Errorf("json: exit = %d, want %d", exitCode, wantExit)
			}
			if !tt.failed {
				if stderr != "" {
					t.Errorf("json: stderr = %q, want empty", stderr)
				}
			} else if got := jsonErrorOf(t, stderr); got.Code != codeCheckFailed || got.Message != summary {
				t.Errorf("json: error = %+v", got)
			}
		})
	}
}

func TestLocalesComparePluralList(t *testing.T) {
	root := t.TempDir()
	testutil.WriteFile(t, filepath.Join(root, "config/application.rb"), "")
	file := filepath.Join(root, "config/locales/apples.yml")
	const translations = "en:\n  apples: {one: apple, other: apples}\ncs:\n  apples: {other: [jablka]}\n"
	testutil.WriteFile(t, file, translations)

	const summary = "cs has 1 key with a different structure"
	args := []string{"--missing", "cs", "--against", "en"}
	stdout, stderr, exit := runLocalesAt(t, root, args...)
	if exit != 0 || stderr != "" || stdout != "Different structure in cs (1):\n  apples.other\n" {
		t.Errorf("text: exit = %d, stderr = %q, stdout = %q", exit, stderr, stdout)
	}
	checked, stderr, exit := runLocalesAt(t, root, append(args, "--check")...)
	if exit != 1 || stderr != "Error: "+summary+"\n" || checked != stdout {
		t.Errorf("text check: exit = %d, stderr = %q, stdout = %q", exit, stderr, checked)
	}

	stdout, stderr, exit = runLocalesAt(t, root, append(args, "--json")...)
	if exit != 0 || stderr != "" {
		t.Fatalf("JSON: exit = %d, stderr = %q", exit, stderr)
	}
	var data localesCompareJSON
	unwrapJSONEnvelope(t, stdout, "locales", &data)
	if !reflect.DeepEqual(data.TypeMismatches, []string{"apples.other"}) || len(data.Missing) != 0 || len(data.Placeholders) != 0 {
		t.Errorf("unexpected comparison: %+v", data)
	}
	checked, stderr, exit = runLocalesAt(t, root, append(args, "--json", "--check")...)
	if exit != 1 || checked != stdout || jsonErrorOf(t, stderr).Code != codeCheckFailed {
		t.Errorf("JSON check: exit = %d, stderr = %q, stdout = %q", exit, stderr, checked)
	}

	testutil.WriteFile(t, file, strings.Replace(translations, "[jablka]", "jablka", 1))
	stdout, stderr, exit = runLocalesAt(t, root, append(args, "--check")...)
	if exit != 0 || stderr != "" || stdout != "cs has all keys from en.\n" {
		t.Errorf("corrected: exit = %d, stderr = %q, stdout = %q", exit, stderr, stdout)
	}
}

func TestLocalesCompareInvalidInput(t *testing.T) {
	for _, tt := range []struct {
		args    string
		code    string
		message string
	}{
		{"--missing=cs", codeInvalidArgument, "must both name a locale"},
		{"--against=en", codeInvalidArgument, "must both name a locale"},
		{"--missing= --against=en", codeInvalidArgument, "must both name a locale"},
		{"--missing= --against=", codeInvalidArgument, "must both name a locale"},
		{"--missing=en --against=en", codeInvalidArgument, "different locales"},
		{"--check", codeInvalidArgument, "--check requires"},
		{"en.orders --check", codeInvalidArgument, "--check requires"},
		{"en.orders --missing=cs --against=en", codeInvalidArgument, "scope cannot be combined"},
		{"--missing=xx --against=en", codeNotFound, "available: cs, de, en"},
		{"--missing=cs --against=xx", codeNotFound, "available: cs, de, en"},
	} {
		t.Run(tt.args, func(t *testing.T) {
			stdout, stderr, exitCode := runLocales(t, append(strings.Fields(tt.args), "--json")...)
			if exitCode != 1 || stdout != "" {
				t.Errorf("exit = %d, stdout = %q", exitCode, stdout)
			}
			if got := jsonErrorOf(t, stderr); got.Code != tt.code || !strings.Contains(got.Message, tt.message) {
				t.Errorf("error = %+v, want code %s and message with %q", got, tt.code, tt.message)
			}
		})
	}
}

func TestLocalesCompareFlagCompletion(t *testing.T) {
	for _, flag := range []string{"--missing", "--against"} {
		root, err := filepath.Abs("testdata/locale_compare")
		if err != nil {
			t.Fatal(err)
		}
		stdout, _, exitCode := runTopLevelForTest(t, []string{"__complete", "--root", root, "locales", flag, ""})
		got := strings.Split(strings.TrimSpace(stdout), "\n")
		if want := []string{"cs", "de", "en", ":4"}; exitCode != 0 || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: exit = %d, candidates = %v, want %v", flag, exitCode, got, want)
		}
	}
}
