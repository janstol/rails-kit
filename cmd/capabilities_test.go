package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/janstol/rails-kit/internal/testutil"
)

func TestCapabilities(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	marker := filepath.Join(dir, "bundle-called")
	testutil.WriteFakeBundleEditing(t, dir, marker, "called", "")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	runOK := func(args ...string) string {
		t.Helper()
		out, stderr, code := runTopLevelForTest(t, args)
		if code != 0 || stderr != "" {
			t.Fatalf("%v: exit %d, stderr %q", args, code, stderr)
		}
		return out
	}
	out := runOK("capabilities", "--json")
	var report capabilitiesJSON
	unwrapJSONEnvelope(t, out, "capabilities", &report)
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &envelope); err != nil || len(envelope) != 3 {
		t.Fatalf("unexpected envelope keys or invalid JSON: %v", err)
	}
	var info struct{ Version string }
	unwrapJSONEnvelope(t, runOK("version", "--json"), "version", &info)
	if report.CLIVersion == "" || report.CLIVersion != info.Version {
		t.Fatalf("cli_version = %q, want %q", report.CLIVersion, info.Version)
	}
	human := runOK("capabilities")
	for _, want := range []string{"rails-kit " + info.Version, fmt.Sprintf("JSON schema %d", jsonSchemaVersion), "completion bash", "json, text"} {
		if !strings.Contains(human, want) {
			t.Errorf("missing %q in %s", want, human)
		}
	}
	missing := filepath.Join(dir, "missing")
	if again := runOK("--root", missing, "--color", "always", "capabilities", "--json"); again != out {
		t.Error("inventory changed after running other commands or setting persistent flags")
	}
	stdout, stderr, code := runTopLevelForTest(t, []string{"--json", "capabilities", "extra"})
	assertJSONErrorEnvelope(t, stdout, stderr, code, "capabilities", codeInvalidArgument)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("unexpected bundle marker: %v", err)
	}

	commands := make(map[string]commandCapability)
	previous := ""
	for _, c := range report.Commands {
		if c.Path <= previous || c.Aliases == nil || !slices.IsSorted(c.Aliases) || c.RailsBoot.Rules == nil || c.Flags == nil {
			t.Errorf("unordered path or invalid collections for %q", c.Path)
		}
		previous = c.Path
		commands[c.Path] = c
		checkCapabilityBehavior(t, c)
	}
	checkRegisteredCapabilities(t, commands)
}

func checkRegisteredCapabilities(t *testing.T, commands map[string]commandCapability) {
	t.Helper()
	queue := []*cobra.Command{rootCmd}
	seen := 0
	for len(queue) > 0 {
		cmd := queue[0]
		queue = queue[1:]
		if cmd.Hidden || cmd.Name() == "help" || cmd.Deprecated != "" {
			continue
		}
		queue = append(queue, cmd.Commands()...)
		if !cmd.Runnable() {
			continue
		}
		seen++
		path := strings.TrimPrefix(cmd.CommandPath(), "rails-kit ")
		got, ok := commands[path]
		if !ok || got.Usage != cmd.UseLine() || !slices.Equal(got.Aliases, slices.Sorted(slices.Values(cmd.Aliases))) {
			t.Errorf("missing or incorrect command %q", path)
		}
		want := map[string]flagCapability{}
		for owner := cmd; owner != nil; owner = owner.Parent() {
			flags := owner.PersistentFlags()
			if owner == cmd {
				flags = cmd.LocalFlags()
			}
			flags.VisitAll(func(f *pflag.Flag) {
				if _, exists := want[f.Name]; !exists && !f.Hidden && f.Name != "help" && f.Name != "version" {
					want[f.Name] = flagCapability{f.Name, f.Shorthand, f.Value.Type(), f.DefValue, owner != cmd}
				}
			})
		}
		prev := ""
		for _, f := range got.Flags {
			if f.Name <= prev || want[f.Name] != f {
				t.Errorf("%s unexpected flag %+v", path, f)
			}
			prev = f.Name
			delete(want, f.Name)
		}
		if len(want) != 0 {
			t.Errorf("%s missing flags %v", path, want)
		}
	}
	if seen != len(commands) {
		t.Errorf("got %d commands, want %d", len(commands), seen)
	}
	for _, path := range []string{"routes", "model", "context"} {
		if !slices.Contains(commands[path].Flags, flagCapability{Name: "strict", Type: "bool", Default: "false"}) {
			t.Errorf("%s missing --strict", path)
		}
	}
}

func checkCapabilityBehavior(t *testing.T, c commandCapability) {
	t.Helper()
	modes, project, repeat, argsFlag := "json,text", "required", "", ""
	switch {
	case strings.HasPrefix(c.Path, "completion "):
		modes, project = "script", "none"
	case strings.HasPrefix(c.Path, "skill "):
		modes, project = "text", "local_only"
	case c.Path == "version" || c.Path == "capabilities":
		project = "none"
	case c.Path == "routes":
		repeat = "watch"
	case c.Path == "doctor":
		argsFlag = "models"
	}
	if strings.Join(c.OutputModes, ",") != modes || c.Project != project || c.RepeatFlag != repeat || c.ArgsFlag != argsFlag {
		t.Errorf("%s unexpected modes %v, project %q, repeat flag %q or args flag %q", c.Path, c.OutputModes, c.Project, c.RepeatFlag, c.ArgsFlag)
	}
	check := func(want string, enabled ...string) {
		t.Helper()
		got := c.RailsBoot.Fallback
		for _, r := range c.RailsBoot.Rules {
			match := true
			for name, value := range r.When {
				if slices.Contains(enabled, name) != value {
					match = false
				}
			}
			if match {
				got = r.Boot
				break
			}
		}
		if got != want {
			t.Errorf("%s %v boot = %q, want %q", c.Path, enabled, got, want)
		}
	}
	switch c.Path {
	case "routes":
		check("always", "static", "check")
		for _, extra := range [][]string{nil, {"watch"}} {
			check("on_cache_miss", extra...)
			check("never", append(extra, "static")...)
			check("always", append(extra, "refresh")...)
			check("always", append(extra, "no-cache")...)
		}
	case "about":
		check("never")
		check("always", "runtime")
	default:
		check("never")
		if len(c.RailsBoot.Rules) != 0 {
			t.Errorf("unexpected boot rules for %s", c.Path)
		}
	}
}

func TestCapabilitiesShadowedFlag(t *testing.T) {
	root := &cobra.Command{Use: "root"}
	root.PersistentFlags().Bool("shared", false, "")
	child := &cobra.Command{Use: "child"}
	root.AddCommand(child)
	child.Flags().String("shared", "local", "")
	child.InitDefaultHelpFlag()
	want := []flagCapability{{Name: "shared", Type: "string", Default: "local"}}
	if got := capabilityFlags(child); !slices.Equal(got, want) {
		t.Fatalf("flags %v, want %v", got, want)
	}
}
