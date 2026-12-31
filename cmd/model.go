package cmd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/pluralize"
)

var (
	modelLocations bool
	modelInherited bool
	modelIncoming  bool
)

type modelJSON struct {
	ClassName          string              `json:"class_name"`
	ParentClass        string              `json:"parent_class,omitempty"`
	RelPath            string              `json:"rel_path"`
	TableName          string              `json:"table_name,omitempty"`
	TableNameDynamic   bool                `json:"table_name_dynamic,omitempty"`
	Concerns           []string            `json:"concerns,omitempty"`
	Associations       []string            `json:"associations,omitempty"`
	AssociationDetails []model.Association `json:"association_details,omitempty"`
	Validations        []string            `json:"validations,omitempty"`
	Scopes             []string            `json:"scopes,omitempty"`
	Callbacks          []string            `json:"callbacks,omitempty"`
	Enums              []string            `json:"enums,omitempty"`
	Delegates          []string            `json:"delegates,omitempty"`

	// Only set with --locations.
	Methods   []string         `json:"methods,omitempty"`
	Locations *model.Locations `json:"locations,omitempty"`
}

// inheritedModelJSON is the output with --inherited. It is separate from modelJSON because context uses that one too.
type inheritedModelJSON struct {
	modelJSON
	Inherited  []sourceJSON     `json:"inherited"`
	Unresolved []unresolvedJSON `json:"unresolved"`
}

type sourceJSON struct {
	Kind model.SourceKind `json:"kind"`
	modelJSON
	IncludedBy []string `json:"included_by,omitempty"`
}

type unresolvedJSON struct {
	Kind         model.SourceKind `json:"kind"`
	Name         string           `json:"name"`
	ReferencedBy string           `json:"referenced_by"`
	Reason       model.Reason     `json:"reason"`
}

// modelReferencesJSON is the output with --referenced-by.
type modelReferencesJSON struct {
	ClassName    string                       `json:"class_name"`
	RelPath      string                       `json:"rel_path"`
	ReferencedBy []model.AssociationReference `json:"referenced_by"`
	Unresolved   []model.AssociationReference `json:"unresolved_associations"`
}

func trimEntries(entries []string) []string {
	if len(entries) == 0 {
		return nil
	}
	result := make([]string, len(entries))
	for i, e := range entries {
		result[i] = strings.TrimSpace(e)
	}
	return result
}

func newModelJSON(summary *model.Summary) modelJSON {
	return modelJSON{
		ClassName:          summary.ClassName,
		ParentClass:        summary.ParentClass,
		RelPath:            summary.RelPath,
		TableName:          summary.TableName,
		TableNameDynamic:   summary.TableNameDynamic,
		Concerns:           trimEntries(summary.Concerns),
		Associations:       trimEntries(summary.Assocs),
		AssociationDetails: summary.AssocDetails,
		Validations:        trimEntries(summary.Valids),
		Scopes:             trimEntries(summary.Scopes),
		Callbacks:          trimEntries(summary.Callbacks),
		Enums:              trimEntries(summary.Enums),
		Delegates:          trimEntries(summary.Delegates),
	}
}

// newModelJSONForFlags is newModelJSON with the fields that --locations adds.
func newModelJSONForFlags(summary *model.Summary) modelJSON {
	out := newModelJSON(summary)
	if modelLocations {
		out.Methods = trimEntries(summary.Methods)
		out.Locations = &summary.Locations
	}
	return out
}

func runModelInherited(cmd *cobra.Command, root string, cfg config.Config, modelPath string) error {
	result, err := model.ParseInherited(modelPath, root, cfg)
	if err != nil {
		return fmt.Errorf("parsing model: %w", err)
	}
	return printReport(cmd, fileWarnings(root, result.Files), "",
		func() inheritedModelJSON { return newInheritedModelJSON(result) },
		func() string { return model.FormatInherited(result, modelLocations, stdoutStyler()) })
}

func runModelReferences(cmd *cobra.Command, root string, cfg config.Config, modelPath string) error {
	result, err := model.ParseReferences(modelPath, root, cfg)
	if errors.Is(err, model.ErrNotClass) {
		return coded(codeInvalidArgument, err)
	}
	if err != nil {
		return fmt.Errorf("finding references: %w", err)
	}
	return printReport(cmd, fileWarnings(root, result.Files), "",
		func() modelReferencesJSON {
			return modelReferencesJSON{
				ClassName:    result.ClassName,
				RelPath:      result.RelPath,
				ReferencedBy: append([]model.AssociationReference{}, result.ReferencedBy...),
				Unresolved:   append([]model.AssociationReference{}, result.Unresolved...),
			}
		},
		func() string { return model.FormatReferences(result, stdoutStyler()) })
}

func fileWarnings(root string, files []model.File) []jsonWarning {
	var warnings []jsonWarning
	for _, file := range files {
		warnings = append(warnings, syntaxWarnings(root, file.Path, file.ParseErrors)...)
	}
	return warnings
}

func newInheritedModelJSON(result *model.Inherited) inheritedModelJSON {
	out := inheritedModelJSON{
		modelJSON:  newModelJSONForFlags(result.Model),
		Inherited:  make([]sourceJSON, 0, len(result.Sources)),
		Unresolved: make([]unresolvedJSON, 0, len(result.Unresolved)),
	}
	for _, s := range result.Sources {
		out.Inherited = append(out.Inherited, sourceJSON{Kind: s.Kind, modelJSON: newModelJSONForFlags(s.Summary), IncludedBy: s.IncludedBy})
	}
	for _, u := range result.Unresolved {
		out.Unresolved = append(out.Unresolved, unresolvedJSON(u))
	}
	return out
}

var modelCmd = &cobra.Command{
	Use:   "model <name>",
	Short: "Compact model structure summary",
	Long: `Show a compact structural summary of a Rails model file.

Extracts: concerns, associations, validations, scopes, callbacks, enums, delegates.

The name can be a model name (user, order_item), a CamelCase class name
(OrderItem, S3BucketArchivePolicy), or a file path ending in .rb. A plural
name such as a table name (users, order_items) falls back to the singular
model when no model has that exact name.

--locations adds the line numbers of each entry. It also lists the public
instance methods and all class methods. For private methods, such as most
callback targets, use "rails-kit skeleton".

--inherited also shows what the model gets from its parent classes and
included concerns, one block per class or module, and lists those that are not
in the project, such as a parent from a gem.

--referenced-by lists the associations of other models that point to this one,
with their file and line, instead of the summary. It reads all model files.
Associations whose target can't be read from the source, such as polymorphic
ones, are listed separately. It can't be combined with --inherited or
--locations.`,
	ValidArgsFunction: completeModelNames,
	RunE: func(cmd *cobra.Command, args []string) error {
		if modelIncoming && (modelInherited || modelLocations) {
			return coded(codeInvalidArgument, errors.New("--referenced-by cannot be combined with --inherited or --locations"))
		}
		root, cfg, err := loadConfig()
		if err != nil {
			return err
		}

		modelPath, err := model.ResolveName(root, cfg.ModelsPath, args[0], pluralize.New(cfg.Plurals))
		if err != nil {
			return coded(codeNotFound, fmt.Errorf("resolving model: %w", err))
		}

		if modelIncoming {
			return runModelReferences(cmd, root, cfg, modelPath)
		}
		if modelInherited {
			return runModelInherited(cmd, root, cfg, modelPath)
		}

		summary, err := model.Parse(modelPath, root, cfg.ModelsPath)
		if err != nil {
			return fmt.Errorf("parsing model: %w", err)
		}
		warnings := syntaxWarnings(root, modelPath, summary.ParseErrors)
		return printReport(cmd, warnings, "",
			func() modelJSON { return newModelJSONForFlags(summary) },
			func() string {
				if modelLocations {
					return model.FormatWithLocations(summary, stdoutStyler())
				}
				return model.Format(summary, stdoutStyler())
			})
	},
}

func init() {
	registerCommand(rootCmd, modelCmd, oneArg, commandSpec{
		flags:    map[string]flagRules{"referenced-by": {Conflicts: []string{"inherited", "locations"}}},
		failures: []reportFailure{{Flag: "strict", Reason: "syntax_error", Code: codeCheckFailed}},
		effects:  prismEffects(nil),
	})
	modelCmd.Flags().Bool("strict", false, "Exit 1 after reporting syntax warnings, including those from --inherited and --referenced-by")
	modelCmd.Flags().BoolVar(&modelLocations, "locations", false, "Show line numbers and list methods")
	modelCmd.Flags().BoolVar(&modelInherited, "inherited", false, "Include declarations from parent classes and concerns")
	modelCmd.Flags().BoolVar(&modelIncoming, "referenced-by", false, "List associations in the project that point to this model")
}
