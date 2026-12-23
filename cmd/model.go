package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/janstol/rails-kit/internal/model"
	"github.com/janstol/rails-kit/internal/pluralize"
)

var modelLocations bool

type modelJSON struct {
	ClassName    string   `json:"class_name"`
	ParentClass  string   `json:"parent_class,omitempty"`
	RelPath      string   `json:"rel_path"`
	TableName    string   `json:"table_name,omitempty"`
	Concerns     []string `json:"concerns,omitempty"`
	Associations []string `json:"associations,omitempty"`
	Validations  []string `json:"validations,omitempty"`
	Scopes       []string `json:"scopes,omitempty"`
	Callbacks    []string `json:"callbacks,omitempty"`
	Enums        []string `json:"enums,omitempty"`
	Delegates    []string `json:"delegates,omitempty"`

	// Only set with --locations.
	Methods   []string         `json:"methods,omitempty"`
	Locations *model.Locations `json:"locations,omitempty"`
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
		ClassName:    summary.ClassName,
		ParentClass:  summary.ParentClass,
		RelPath:      summary.RelPath,
		TableName:    summary.TableName,
		Concerns:     trimEntries(summary.Concerns),
		Associations: trimEntries(summary.Assocs),
		Validations:  trimEntries(summary.Valids),
		Scopes:       trimEntries(summary.Scopes),
		Callbacks:    trimEntries(summary.Callbacks),
		Enums:        trimEntries(summary.Enums),
		Delegates:    trimEntries(summary.Delegates),
	}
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
callback targets, use "rails-kit skeleton".`,
	Args:              cobra.ExactArgs(1),
	ValidArgsFunction: completeModelNames,
	RunE: func(cmd *cobra.Command, args []string) error {
		root, cfg, err := loadConfig()
		if err != nil {
			return err
		}

		modelPath, err := model.ResolveName(root, cfg.ModelsPath, args[0], pluralize.New(cfg.Plurals))
		if err != nil {
			return coded(codeNotFound, fmt.Errorf("resolving model: %w", err))
		}

		summary, err := model.Parse(modelPath, root, cfg.ModelsPath)
		if err != nil {
			return fmt.Errorf("parsing model: %w", err)
		}
		warnings := syntaxWarnings(root, modelPath, summary.ParseErrors)
		printWarnings(cmd, warnings)

		if jsonFlag {
			out := newModelJSON(summary)
			if modelLocations {
				out.Methods = trimEntries(summary.Methods)
				out.Locations = &summary.Locations
			}
			return printJSON(cmd, out, warnings...)
		}

		if modelLocations {
			fmt.Print(model.FormatWithLocations(summary, stdoutStyler()))
			return nil
		}

		fmt.Print(model.Format(summary, stdoutStyler()))
		return nil
	},
}

func init() {
	rootCmd.AddCommand(modelCmd)
	modelCmd.Flags().BoolVar(&modelLocations, "locations", false, "Show line numbers and list methods")
}
