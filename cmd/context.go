package cmd

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/modelcontext"
	"github.com/janstol/rails-kit/internal/related"
	"github.com/janstol/rails-kit/internal/routes"
	"github.com/janstol/rails-kit/internal/schema"
	"github.com/janstol/rails-kit/internal/term"
)

var contextOnly []string

type contextJSON struct {
	Input       *modelcontext.Input      `json:"input,omitempty"`
	Name        string                   `json:"name"`
	Model       *modelJSON               `json:"model,omitempty"`
	Schema      *contextSchemaJSON       `json:"schema,omitempty"`
	Routes      *contextRoutesJSON       `json:"routes,omitempty"`
	Related     *contextRelatedJSON      `json:"related,omitempty"`
	Unavailable []contextUnavailableJSON `json:"unavailable"`
}

type contextSchemaJSON struct {
	Table           string   `json:"table"`
	Source          string   `json:"source"`
	Inferred        bool     `json:"inferred"`
	OtherCandidates []string `json:"other_candidates"`
	Definition      string   `json:"definition"`
}

type contextRoutesJSON struct {
	Controller string              `json:"controller"`
	Inferred   bool                `json:"inferred"`
	Routes     []routes.RouteEntry `json:"routes"`
}

type contextRelatedJSON struct {
	Categories []contextCategoryJSON `json:"categories"`
}

type contextCategoryJSON struct {
	Label    string   `json:"label"`
	Match    string   `json:"match"`
	Inferred bool     `json:"inferred"`
	Files    []string `json:"files"`
}

type contextUnavailableJSON struct {
	Section    string   `json:"section"`
	Reason     string   `json:"reason"`
	Candidates []string `json:"candidates,omitempty"`
}

var contextCmd = &cobra.Command{
	Use:   "context <target> | --diff <revision> | --staged",
	Short: "Show model, schema, routes and related files for a target or Git changes",
	Long: `Read project files offline. Accepts model names, constants, plurals and paths, controller and service files, or an exact controller#action.

Controller paths select all their static routes. An action selects every matching verb and path. Service files suggest a model by name or enclosing resource. Ambiguous model matches leave dependent sections unavailable.

With no target, use --diff to compare a commit with tracked working files (including staged edits), or --staged to compare HEAD with the index. Both read each side independently.

Use --only to select model, schema, routes or related. Unavailable sections alone leave the exit status at 0.`,
	Example: `  rails-kit context Admin::Order
  rails-kit context app/controllers/admin/users_controller.rb
  rails-kit context 'users#update' --only routes
  rails-kit context app/services/users/create.rb
  rails-kit context --diff main
  rails-kit context --staged --only routes`,
	Args: countArgs(func(cmd *cobra.Command, args []string) error {
		if gitContext(cmd) {
			if len(args) != 0 {
				return errors.New("--diff and --staged take no positional target")
			}
			return nil
		}
		return cobra.ExactArgs(1)(cmd, args)
	}),
	ValidArgsFunction: func(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
		if gitContext(cmd) {
			return cobra.NoFileCompletions(cmd, args, prefix)
		}
		return completeModelNames(cmd, args, prefix)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		selected, err := contextSections(cmd)
		if err != nil {
			return coded(codeInvalidArgument, err)
		}
		if gitContext(cmd) {
			return runGitContext(cmd, selected)
		}
		root, cfg, err := loadConfig()
		if err != nil {
			return err
		}

		c, err := modelcontext.Collect(root, cfg, args[0], selected)
		if err != nil {
			if errors.Is(err, modelcontext.ErrInvalidAction) {
				return coded(codeInvalidArgument, err)
			}
			if errors.Is(err, modelcontext.ErrModelNotFound) || errors.Is(err, modelcontext.ErrInputNotFound) {
				return coded(codeNotFound, err)
			}
			return err
		}
		var warnings []jsonWarning
		if c.Model != nil {
			warnings = syntaxWarnings(root, c.ModelPath, c.Model.ParseErrors)
		}
		for _, parent := range c.Parents {
			warnings = append(warnings, syntaxWarnings(root, parent.Path, parent.ParseErrors)...)
		}
		warnings = append(warnings, routeWarnings(root, c.RouteSyntaxErrors, c.RouteWarnings)...)
		return printReport(cmd, warnings, "",
			func() contextJSON { return newContextJSON(c, selected) },
			func() string { return formatContext(c, selected, stdoutStyler()) })
	},
}

// contextSections returns the sections chosen with --only, or all of them.
func contextSections(cmd *cobra.Command) (map[string]bool, error) {
	names := modelcontext.Sections
	if cmd.Flags().Changed("only") {
		names = contextOnly
		if len(names) == 0 {
			names = []string{""}
		}
	}
	selected := make(map[string]bool, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if !slices.Contains(modelcontext.Sections, name) {
			return nil, fmt.Errorf("invalid --only value %q (use %s)", name, strings.Join(modelcontext.Sections, ", "))
		}
		selected[name] = true
	}
	return selected, nil
}

func newContextJSON(c *modelcontext.Context, selected map[string]bool) contextJSON {
	out := contextJSON{Input: c.Input, Name: c.Name, Unavailable: make([]contextUnavailableJSON, len(c.Unavailable))}
	if selected[modelcontext.SectionModel] && c.Model != nil {
		m := newModelJSON(c.Model)
		out.Model = &m
	}
	if c.Schema != nil {
		out.Schema = &contextSchemaJSON{
			Table:           c.Schema.Name,
			Source:          string(c.Schema.Source),
			Inferred:        c.Schema.Inferred(),
			OtherCandidates: c.Schema.OtherCandidates,
			Definition:      c.Schema.Definition,
		}
	}
	if c.Routes != nil {
		out.Routes = &contextRoutesJSON{Controller: c.Routes.Controller, Inferred: c.Routes.Inferred, Routes: c.Routes.Entries}
	}
	if c.Related != nil {
		out.Related = &contextRelatedJSON{Categories: make([]contextCategoryJSON, len(c.Related))}
		for i, category := range c.Related {
			out.Related.Categories[i] = contextCategoryJSON{Label: category.Label, Match: string(category.Match), Inferred: true, Files: category.Files}
		}
	}
	for i, u := range c.Unavailable {
		out.Unavailable[i] = contextUnavailableJSON(u)
	}
	return out
}

// formatContext starts with the output of the model command, or only its title when that section is not selected, followed by the other sections.
func formatContext(c *modelcontext.Context, selected map[string]bool, st term.Styler) string {
	summary := c.Model
	if summary != nil && !selected[modelcontext.SectionModel] {
		summary = &model.Summary{ClassName: summary.ClassName, ParentClass: summary.ParentClass, RelPath: summary.RelPath}
	}

	var sections []string
	add := func(title, note, body string) {
		sections = append(sections, st.Bold(title)+" "+st.Dim("("+note+")")+"\n"+body)
	}
	addUnavailable := func(title, section string) {
		for _, u := range c.Unavailable {
			if u.Section == section {
				sections = append(sections, st.Bold(title+":")+" not available: "+u.Reason+"\n")
			}
		}
	}

	var header string
	if c.Input != nil {
		header = st.Bold(c.Input.Target)
		if c.Input.ModelInferred {
			header += st.Dim(" (inferred model: " + c.Name + ")")
		}
		header += "\n\n"
	}
	if summary != nil && (c.Input == nil || selected[modelcontext.SectionModel]) {
		header += model.Format(summary, st)
	}
	addUnavailable("Model", modelcontext.SectionModel)
	if c.Schema != nil {
		add("Schema: "+c.Schema.Name, tableNote(c.Schema.Table), schema.Highlight(c.Schema.Path, c.Schema.Definition, st))
	}
	addUnavailable("Schema", modelcontext.SectionSchema)
	if c.Routes != nil {
		body := "  none found\n"
		if len(c.Routes.Entries) > 0 {
			body = routes.FormatTable(c.Routes.Entries)
		}
		note := "exact target, static approximation"
		if c.Routes.Inferred {
			note = "inferred from the controller name, static approximation"
		}
		add("Routes: "+c.Routes.Controller, note, body)
	}
	addUnavailable("Routes", modelcontext.SectionRoutes)
	if c.Related != nil {
		add("Related files", "inferred from file names", formatRelated(c.Related))
	}
	addUnavailable("Related files", modelcontext.SectionRelated)
	return header + strings.Join(sections, "\n")
}

func tableNote(table modelcontext.Table) string {
	var note string
	switch table.Source {
	case modelcontext.SourceDeclared:
		return "set in the model"
	case modelcontext.SourceParentModel:
		note = "inferred from the parent model"
	default:
		note = "inferred from the class name"
	}
	if len(table.OtherCandidates) > 0 {
		note += "; could also be " + strings.Join(table.OtherCandidates, ", ")
	}
	return note
}

func formatRelated(categories []related.Category) string {
	if len(categories) == 0 {
		return "  none found\n"
	}
	var sb strings.Builder
	for _, category := range categories {
		label := category.Label
		if category.Match == related.MatchNameSegment {
			label += " (partial name match)"
		}
		if len(category.Files) == 1 {
			_, _ = fmt.Fprintf(&sb, "  %s: %s\n", label, category.Files[0])
			continue
		}
		_, _ = fmt.Fprintf(&sb, "  %s:\n    %s\n", label, strings.Join(category.Files, "\n    "))
	}
	return sb.String()
}

// completeContextSections completes the last item of a comma-separated list with the sections not listed yet.
func completeContextSections(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	prefix := toComplete[:strings.LastIndex(toComplete, ",")+1]
	var candidates []string
	for _, name := range excludeArgs(modelcontext.Sections, strings.Split(prefix, ",")) {
		candidates = append(candidates, prefix+name)
	}
	return candidates, cobra.ShellCompDirectiveNoFileComp
}

func init() {
	registerCommand(rootCmd, contextCmd, oneArg, commandSpec{
		flags: map[string]flagRules{
			"diff":   {NonEmpty: true, Format: "git_commit", Conflicts: []string{"staged"}, Args: &noArgs},
			"staged": {Conflicts: []string{"diff"}, Args: &noArgs},
			"only":   {AcceptedValues: modelcontext.Sections, PerItem: true, NonEmpty: true},
		},
		failures: []reportFailure{{Flag: "strict", Reason: "parsing_warning", Code: codeCheckFailed}},
		effects: append(prismEffects(nil),
			fileEffect{Operation: "write", Destination: "<temp>/rails-kit-context-*", Condition: "git_context"},
			fileEffect{Operation: "remove_tree", Destination: "<temp>/rails-kit-context-*", Condition: "git_context"},
		),
	})
	contextCmd.Flags().String("diff", "", "Compare tracked working files with a Git commit")
	contextCmd.Flags().Bool("staged", false, "Compare staged files with HEAD")
	if err := contextCmd.RegisterFlagCompletionFunc("diff", cobra.NoFileCompletions); err != nil {
		panic(err)
	}
	contextCmd.Flags().Bool("strict", false, "Exit 1 on model, schema or route parsing warnings. Unavailable sections alone are allowed")
	contextCmd.Flags().StringSliceVar(&contextOnly, "only", nil, "Sections to show, separated by commas: model, schema, routes, related (default all)")
	if err := contextCmd.RegisterFlagCompletionFunc("only", completeContextSections); err != nil {
		panic(err)
	}
}
