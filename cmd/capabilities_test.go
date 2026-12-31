package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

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
		for n := range 4 {
			args := make([]string, n)
			valid := cmd.ValidateArgs(args) == nil
			if valid != (n >= got.Args.Min && (got.Args.Max == nil || n <= *got.Args.Max)) {
				t.Errorf("%s: bounds disagree with Cobra for %d arguments", path, n)
			}
		}
		want := map[string]flagCapability{}
		for owner := cmd; owner != nil; owner = owner.Parent() {
			flags := owner.PersistentFlags()
			if owner == cmd {
				flags = cmd.LocalFlags()
			}
			flags.VisitAll(func(f *pflag.Flag) {
				if _, exists := want[f.Name]; !exists && !f.Hidden && f.Name != "help" && f.Name != "version" {
					expected := flagCapability{Name: f.Name, Shorthand: f.Shorthand, Type: f.Value.Type(), Default: f.DefValue, Inherited: owner != cmd, Description: f.Usage}
					switch f.Name {
					case "color":
						expected.AcceptedValues = []string{"auto", "always", "never"}
					case "target":
						expected.AcceptedValues = []string{"claude", "codex", "all"}
					case "only":
						expected.AcceptedValues = []string{"model", "schema", "routes", "related"}
					}
					want[f.Name] = expected
				}
			})
		}
		prev := ""
		for _, f := range got.Flags {
			expected := want[f.Name]
			// Compare the Cobra inventory and choices here. Exercise conditional rules through real invocations below.
			f.flagRules = flagRules{AcceptedValues: f.AcceptedValues}
			if f.Name <= prev || f.Description == "" || !reflect.DeepEqual(expected, f) {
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
		if !slices.ContainsFunc(commands[path].Flags, func(f flagCapability) bool { return f.Name == "strict" && f.Type == "bool" && f.Default == "false" }) {
			t.Errorf("%s missing --strict", path)
		}
	}
}

func checkCapabilityBehavior(t *testing.T, c commandCapability) {
	t.Helper()
	if c.Exit.Success != 0 || c.Exit.Error != 1 || c.Exit.RetainedReports == nil || c.FileEffects == nil {
		t.Errorf("%s: invalid exit or effects metadata", c.Path)
	}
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
			check("never", append(extra, "static", "shadowed")...)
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
	root.PersistentFlags().String("color", "auto", "")
	child := &cobra.Command{Use: "child"}
	root.AddCommand(child)
	child.Flags().String("color", "local", "")
	child.InitDefaultHelpFlag()
	want := []flagCapability{{Name: "color", Type: "string", Default: "local"}}
	if got := capabilityFlags(child); !reflect.DeepEqual(got, want) {
		t.Fatalf("flags %v, want %v", got, want)
	}
}

func capabilityInventory(t *testing.T) map[string]commandCapability {
	t.Helper()
	out, stderr, code := runTopLevelForTest(t, []string{"capabilities", "--json"})
	if code != 0 {
		t.Fatal(stderr)
	}
	var report capabilitiesJSON
	unwrapJSONEnvelope(t, out, "capabilities", &report)
	inventory := map[string]commandCapability{}
	for _, c := range report.Commands {
		inventory[c.Path] = c
	}
	return inventory
}

// Evaluate the published constraints as a client would for these --name=value and boolean examples.
func acceptsInvocation(t *testing.T, c commandCapability, args []string) bool {
	t.Helper()
	values := map[string]string{}
	count := 0
	for _, arg := range args {
		if !strings.HasPrefix(arg, "--") {
			count++
			continue
		}
		name, value, hasValue := strings.Cut(arg[2:], "=")
		if !hasValue {
			value = "true"
		}
		values[name] = value
	}
	active := map[string]bool{}
	for _, f := range c.Flags {
		value, set := values[f.Name]
		active[f.Name] = set && (f.Type != "bool" || value == "true")
	}
	bounds := c.Args
	for _, f := range c.Flags {
		if !active[f.Name] {
			continue
		}
		for _, name := range f.Requires {
			if !active[name] {
				return false
			}
		}
		for _, name := range f.Conflicts {
			if active[name] {
				return false
			}
		}
		if f.Args != nil {
			bounds = *f.Args
		}
		value := values[f.Name]
		if f.DistinctFrom != "" && value == values[f.DistinctFrom] {
			return false
		}
		if f.Minimum != "" {
			minimum, err := time.ParseDuration(f.Minimum)
			if err != nil {
				t.Fatal(err)
			}
			duration, err := time.ParseDuration(value)
			if err != nil || duration < minimum {
				return false
			}
		}
		items := []string{value}
		if f.PerItem {
			items = strings.Split(value, ",")
		}
		for _, item := range items {
			if (f.NonEmpty && item == "") || (f.AcceptedValues != nil && !slices.Contains(f.AcceptedValues, item)) {
				return false
			}
		}
	}
	return count >= bounds.Min && (bounds.Max == nil || count <= *bounds.Max)
}

func TestCapabilitiesValidation(t *testing.T) {
	inventory := capabilityInventory(t)
	root := writeContextRoot(t, map[string]string{"app/controllers/orders_controller.rb": "class OrdersController\nend\n", "app/models/concerns/shared.rb": "module Shared\nend\n", "app/models/broken.rb": "class Broken\n X = [1\nend\n", "config/routes.rb": checkRoutes, "db/schema.rb": "create_table \"orders\" do |t|\nend\n"})
	testutil.WriteFakeBundle(t, fakeBundleDir(t), checkHeader+checkUsers)
	for _, line := range []string{
		"routes --check", "routes --static=false --check", "routes --static --check --locations", "routes --static --check --watch",
		"routes --static --check --watch=false", "routes --static --check=false --locations", "routes --locations", "routes --strict", "routes --static --watch --strict",
		"routes --shadowed", "routes --static --shadowed", "routes --static --shadowed --check", "routes --static --shadowed --watch", "routes --static --shadowed --locations", "routes --static --shadowed --no-cache", "routes --static --shadowed --check=false users",
		"routes --refresh --no-cache", "routes --static --refresh", "routes --static --no-cache", "routes --watch-interval=99ms", "routes --watch-interval=100ms --static",
		"locales --missing=cs", "locales --against=en", "locales --missing= --against=en", "locales --missing=en --against=en", "locales --missing=cs --against=en scope",
		"locales --check", "locales --missing=cs --against=en --check", "locales --missing=cs --against=en --check=false",
		"schema --references", "schema --references orders", "schema --references --diff=HEAD orders", "schema --diff=",
		"gem --why", "doctor --models=false Order", "doctor --models Order", "doctor --models Order Order",
		"context --diff=", "context --staged Order", "context --diff=HEAD Order", "context --diff=HEAD --staged",
		"context", "context Order Order", "context Order --only=model,schema", "context Order --only=model,bad", "context Order --only=",
		"model", "model Order", "model Broken --strict", "model Order --referenced-by", "model Order --referenced-by --inherited", "model Order --referenced-by --locations", "model Order --referenced-by --inherited=false", "context Broken --strict", "skeleton", "skeleton Order",
		"concerns --locations", "concerns shared --locations", "controllers --locations", "controllers --locations=false", "controllers orders --locations", "mailers --locations", "jobs --locations", "services --locations",
		"datagrids --locations", "helpers --locations", "decorators --locations", "formers --locations", "presenters --locations", "validators --locations", "version extra", "version --color=bad",
	} {
		t.Run(line, func(t *testing.T) {
			words := strings.Fields(line)
			name, args := words[0], words[1:]
			c := inventory[name]
			accepted := acceptsInvocation(t, c, args)
			args = append(args, "--json")
			var out, stderr string
			var code int
			switch name {
			case "routes":
				t.Cleanup(func() { routesWatchInterval = time.Second })
				routeRoot := root
				// Never enter a watch loop even if validation regresses.
				if slices.Contains(args, "--watch") {
					routeRoot = filepath.Join(root, "absent")
				}
				out, stderr, code = runRoutesTopLevel(t, routeRoot, args...)
			case "locales":
				out, stderr, code = runLocales(t, args...)
			case "schema":
				out, stderr, code = runSchema(t, root, args...)
			case "context":
				out, stderr, code = runContext(t, root, args...)
			default:
				t.Cleanup(func() { gemWhy, modelInherited, modelLocations, modelIncoming = false, false, false, false })
				if cmd, _, err := rootCmd.Find([]string{name}); err == nil && cmd.Flags().Lookup("locations") != nil {
					applyGoldenFlags(t, cmd, map[string]string{"locations": "false"})
				}
				out, stderr, code = runTopLevelForTest(t, append([]string{name, "--root", root}, args...))
			}
			if !accepted {
				assertJSONErrorEnvelope(t, out, stderr, code, name, codeInvalidArgument)
				return
			}
			if !json.Valid([]byte(out)) {
				t.Fatalf("expected report, got exit %d: %s %s", code, stderr, out)
			}
			flag := ""
			if slices.Contains(args, "--check") {
				flag = "check"
			}
			if slices.Contains(args, "--strict") {
				flag = "strict"
			}
			if flag != "" || name == "doctor" {
				if code != c.Exit.Error || jsonErrorOf(t, stderr).Code != codeCheckFailed || !slices.ContainsFunc(c.Exit.RetainedReports, func(r reportFailure) bool { return r.Flag == flag && r.Code == codeCheckFailed }) {
					t.Fatalf("missing retained check report: %d %s", code, stderr)
				}
			} else if code != c.Exit.Success {
				t.Fatalf("unexpected failure: %d %s", code, stderr)
			}
		})
	}
}

func TestCapabilitiesCacheEffects(t *testing.T) {
	inventory := capabilityInventory(t)
	c := inventory["routes"]
	if c.Exit.ContinueOnRenderError != "watch" || c.BootedAppEffects != "unknown" {
		t.Fatal("missing watch or boot behavior")
	}
	for _, mode := range []string{"", "refresh", "no-cache", "static", "check"} {
		t.Run(mode, func(t *testing.T) {
			root := writeCheckRoot(t)
			marker := filepath.Join(root, "called")
			testutil.WriteFakeBundleEditing(t, fakeBundleDir(t), marker, "called", checkClean)
			args := []string{"--json"}
			enabled := map[string]bool{}
			if mode != "" {
				args = append(args, "--"+mode)
				enabled[mode] = true
			}
			if mode == "check" {
				args = append(args, "--static")
				enabled["static"] = true
			}
			var read, write, prism bool
			for _, e := range c.FileEffects {
				matches := true
				for flag, want := range e.When {
					if enabled[flag] != want {
						matches = false
					}
				}
				if !matches {
					continue
				}
				switch e.Destination {
				case "<root>/tmp/routes_cache_v1_<digest>.json":
					read = read || e.Operation == "read"
					write = write || e.Operation == "write" && (e.Condition == "cache_miss" || e.Condition == "")
				case "<user_cache>/rails-kit/wazero":
					prism = prism || e.Operation == "write"
				}
			}
			for i := range 2 {
				_, stderr, code := runRoutesTopLevel(t, root, args...)
				if code != 0 {
					t.Fatal(stderr)
				}
				_, err := os.Stat(marker)
				if (err == nil) != (mode != "static" && (i == 0 || !read)) {
					t.Fatalf("render %d bundle marker: %v", i, err)
				}
				if err == nil {
					if err := os.Remove(marker); err != nil {
						t.Fatal(err)
					}
				}
			}
			files, err := filepath.Glob(filepath.Join(root, "tmp", "routes_cache_v1_*.json"))
			if err != nil || (len(files) > 0) != write || prism != enabled["static"] {
				t.Fatalf("files %v, write %v, prism %v, error %v", files, write, prism, err)
			}
		})
	}
}

func TestCapabilitiesInvalidMetadata(t *testing.T) {
	c := commandCapability{Path: "test", Flags: []flagCapability{{Name: "a", Type: "bool"}, {Name: "b", Type: "bool"}}}
	if err := c.setBehavior(&cobra.Command{}); err == nil {
		t.Fatal("missing command accepted")
	}
	if err := c.validate(map[string]flagRules{"obsolete": {}}); err == nil {
		t.Fatal("unknown flag accepted")
	}
	for _, r := range []flagRules{{Requires: []string{"removed"}}, {Requires: []string{"b"}, Conflicts: []string{"b"}}, {Args: &argBounds{2, new(1)}}} {
		c.Flags[0].flagRules = r
		if err := c.validate(nil); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
	c.Flags[0].flagRules = flagRules{Requires: []string{"b"}, Args: &noArgs}
	c.Flags[1].Args = &oneArg
	if err := c.validate(nil); err == nil {
		t.Fatal("inconsistent positional constraints accepted")
	}
	c.Flags[1].flagRules = flagRules{Requires: []string{"c"}}
	c.Flags = append(c.Flags, flagCapability{Name: "c", Type: "bool", flagRules: flagRules{Conflicts: []string{"a"}}})
	if err := c.validate(nil); err == nil {
		t.Fatal("transitive conflict accepted")
	}
}

func TestCapabilitiesSkillEffects(t *testing.T) {
	inventory := capabilityInventory(t)
	for _, op := range []string{"install", "uninstall"} {
		c := inventory["skill "+op]
		for _, local := range []bool{false, true} {
			base := "<home>"
			if local {
				base = "<root>"
			}
			for _, target := range []string{"claude", "codex", "all"} {
				targets, err := skillTargets(target)
				if err != nil {
					t.Fatal(err)
				}
				var got, want []string
				for _, effect := range c.FileEffects {
					if enabled, ok := effect.When["local"]; ok && enabled == local && slices.Contains(targets, effect.Target) {
						got = append(got, effect.Operation+" "+effect.Destination)
					}
				}
				for _, name := range targets {
					dir := base + "/.claude/skills/rails-kit"
					if name == "codex" {
						dir = base + "/.agents/skills/rails-kit"
					}
					if op == "uninstall" {
						want = append(want, "remove_tree "+dir)
						continue
					}
					want = append(want, "write "+dir+"/SKILL.md")
					if name == "codex" {
						want = append(want, "write "+dir+"/agents/openai.yaml")
					}
				}
				if !slices.Equal(got, want) {
					t.Errorf("%s local=%t target=%s: got %v, want %v", op, local, target, got, want)
				}
			}
		}
	}
}
