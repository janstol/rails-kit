package cmd

import (
	"fmt"
	"slices"

	"github.com/spf13/cobra"
)

type argBounds struct {
	Min int  `json:"min"`
	Max *int `json:"max"`
}

var (
	noArgs      = argBounds{0, new(0)}
	optionalArg = argBounds{0, new(1)}
	oneArg      = argBounds{1, new(1)}
	anyArgs     = argBounds{0, nil}
	someArgs    = argBounds{1, nil}
)

type flagRules struct {
	AcceptedValues []string   `json:"accepted_values"`
	PerItem        bool       `json:"per_item,omitempty"`
	NonEmpty       bool       `json:"non_empty,omitempty"`
	Format         string     `json:"format,omitempty"`
	Minimum        string     `json:"minimum,omitempty"`
	Requires       []string   `json:"requires,omitempty"`
	Conflicts      []string   `json:"conflicts,omitempty"`
	DistinctFrom   string     `json:"distinct_from,omitempty"`
	Args           *argBounds `json:"args,omitempty"`
}

type exitPolicy struct {
	Success               int             `json:"success"`
	Error                 int             `json:"error"`
	RetainedReports       []reportFailure `json:"retained_reports"`
	ContinueOnRenderError string          `json:"continue_on_render_error,omitempty"`
}

type reportFailure struct {
	Flag   string `json:"flag,omitempty"`
	Reason string `json:"reason"`
	Code   string `json:"code"`
}

type fileEffect struct {
	Operation   string          `json:"operation"`
	Destination string          `json:"destination"`
	When        map[string]bool `json:"when,omitempty"`
	Condition   string          `json:"condition,omitempty"`
	Target      string          `json:"target,omitempty"`
}

type commandSpec struct {
	args                 argBounds
	flags                map[string]flagRules
	project              string
	modes                []string
	boot                 bootPolicy
	repeatFlag, argsFlag string
	failures             []reportFailure
	effects              []fileEffect
}

var commandSpecs = map[*cobra.Command]commandSpec{}

// Register public commands with the same bounds used for Cobra validation. Keep custom validators (doctor) for their specific diagnostics.
func registerCommand(parent, cmd *cobra.Command, args argBounds, spec commandSpec) {
	spec.args = args
	commandSpecs[cmd] = spec
	if cmd.Args == nil {
		switch {
		case args.Max == nil && args.Min > 0:
			cmd.Args = countArgs(cobra.MinimumNArgs(args.Min))
		case args.Max == nil:
			// Unrestricted.
		case *args.Max == 0:
			cmd.Args = countArgs(cobra.NoArgs)
		case args.Min == 0:
			cmd.Args = countArgs(cobra.MaximumNArgs(*args.Max))
		case args.Min == *args.Max:
			cmd.Args = countArgs(cobra.ExactArgs(args.Min))
		default:
			cmd.Args = countArgs(cobra.RangeArgs(args.Min, *args.Max))
		}
	}
	parent.AddCommand(cmd)
}

func prismEffects(when map[string]bool) []fileEffect {
	const dir = "<user_cache>/rails-kit/wazero"
	return []fileEffect{
		{Operation: "read", Destination: dir, When: when, Condition: "prism_parse"},
		{Operation: "write", Destination: dir, When: when, Condition: "prism_cache_miss"},
		{Operation: "remove_tree", Destination: dir, When: when, Condition: "cached_parser_init_failed"},
	}
}

func (c *commandCapability) setBehavior(cmd *cobra.Command) error {
	s, ok := commandSpecs[cmd]
	if !ok {
		return fmt.Errorf("missing capability metadata for %q", c.Path)
	}
	c.Args, c.ArgsFlag, c.RepeatFlag = s.args, s.argsFlag, s.repeatFlag
	c.Project = s.project
	if c.Project == "" {
		c.Project = "required"
	}
	c.OutputModes = s.modes
	if c.OutputModes == nil {
		c.OutputModes = []string{"json", "text"}
	}
	c.RailsBoot = s.boot
	if c.RailsBoot.Rules == nil {
		c.RailsBoot.Rules = []bootRule{}
	}
	if c.RailsBoot.Fallback == "" {
		c.RailsBoot.Fallback = "never"
	}
	if len(c.RailsBoot.Rules) > 0 || c.RailsBoot.Fallback != "never" {
		c.BootedAppEffects = "unknown"
	}
	c.Exit = exitPolicy{Success: 0, Error: 1, RetainedReports: append([]reportFailure{}, s.failures...), ContinueOnRenderError: s.repeatFlag}
	c.FileEffects = append([]fileEffect{}, s.effects...)
	for i := range c.Flags {
		f := &c.Flags[i]
		if rules, exists := s.flags[f.Name]; exists {
			f.flagRules = rules
		}
	}
	return c.validate(s.flags)
}

func (a argBounds) valid() bool {
	return a.Min >= 0 && (a.Max == nil || *a.Max >= a.Min)
}

func (c commandCapability) validate(rules map[string]flagRules) error {
	flags := map[string]flagCapability{}
	for _, f := range c.Flags {
		flags[f.Name] = f
	}
	if !c.Args.valid() {
		return fmt.Errorf("%s: invalid argument bounds", c.Path)
	}
	for name := range rules {
		if _, ok := flags[name]; !ok {
			return fmt.Errorf("%s: unknown flag %q", c.Path, name)
		}
	}
	for _, f := range c.Flags {
		if (f.Args != nil && !f.Args.valid()) || (f.AcceptedValues != nil && len(f.AcceptedValues) == 0) {
			return fmt.Errorf("%s: invalid constraints for --%s", c.Path, f.Name)
		}
		if f.DistinctFrom != "" && (f.DistinctFrom == f.Name || flags[f.DistinctFrom].Type != f.Type) {
			return fmt.Errorf("%s: invalid distinct_from for --%s", c.Path, f.Name)
		}
		for _, name := range f.Conflicts {
			if _, ok := flags[name]; !ok || name == f.Name {
				return fmt.Errorf("%s: invalid conflict between --%s and --%s", c.Path, f.Name, name)
			}
		}
		if err := validateRequirements(f, flags); err != nil {
			return fmt.Errorf("%s: %w", c.Path, err)
		}
	}
	boolFlags := []string{c.RepeatFlag, c.ArgsFlag}
	for _, r := range c.RailsBoot.Rules {
		for name := range r.When {
			boolFlags = append(boolFlags, name)
		}
	}
	for _, r := range c.Exit.RetainedReports {
		boolFlags = append(boolFlags, r.Flag)
	}
	for _, e := range c.FileEffects {
		for name := range e.When {
			boolFlags = append(boolFlags, name)
		}
		if e.Target != "" && !slices.Contains(flags["target"].AcceptedValues, e.Target) {
			return fmt.Errorf("%s: unknown skill target %q", c.Path, e.Target)
		}
	}
	for _, name := range boolFlags {
		if name != "" && flags[name].Type != "bool" {
			return fmt.Errorf("%s: expected boolean flag %q", c.Path, name)
		}
	}
	return nil
}

// Follow requirements as a group. Cycles are valid for paired flags like --missing and --against.
func validateRequirements(start flagCapability, flags map[string]flagCapability) error {
	required := map[string]bool{start.Name: true}
	queue := []flagCapability{start}
	for i := 0; i < len(queue); i++ {
		f := queue[i]
		for _, name := range f.Requires {
			other, ok := flags[name]
			if !ok || name == f.Name {
				return fmt.Errorf("invalid requirement for --%s: --%s", f.Name, name)
			}
			if !required[name] {
				required[name] = true
				queue = append(queue, other)
			}
		}
	}
	minArgs, maxArgs := 0, -1
	for _, f := range queue {
		for _, name := range f.Conflicts {
			if required[name] {
				return fmt.Errorf("--%s requires conflicting flags --%s and --%s", start.Name, f.Name, name)
			}
		}
		if f.Args != nil {
			minArgs = max(minArgs, f.Args.Min)
			if f.Args.Max != nil && (maxArgs < 0 || *f.Args.Max < maxArgs) {
				maxArgs = *f.Args.Max
			}
			if maxArgs >= 0 && maxArgs < minArgs {
				return fmt.Errorf("--%s requires incompatible argument bounds", start.Name)
			}
		}
	}
	return nil
}
