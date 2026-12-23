package cmd

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/schema"
	"github.com/janstol/rails-kit/internal/term"
)

type schemaReferencesJSON struct {
	Tables []schema.TableReferences `json:"tables"`
}

func runSchemaReferences(cmd *cobra.Command, root, schemaPath string, names []string, p *pluralize.Pluralizer) error {
	src, err := os.ReadFile(schemaPath)
	if err != nil {
		return coded(codeParseError, fmt.Errorf("cannot open schema: %w", err))
	}
	structure, err := parseSchemaVersion(schemaPath, schemaLabel(root, schemaPath), src)
	if err != nil {
		return err
	}
	tables, diagnostics, err := structure.References(names, p)
	warnings := schemaWarnings(root, schemaPath, "", diagnostics)
	if err != nil {
		return withWarnings(schemaExtractError(err), warnings)
	}
	printWarnings(cmd, warnings)

	if jsonFlag {
		return printJSON(cmd, schemaReferencesJSON{Tables: tables}, warnings...)
	}
	fmt.Print(formatReferences(tables, stdoutStyler()))
	return nil
}

func formatReferences(tables []schema.TableReferences, st term.Styler) string {
	titles := map[string]string{schema.Outgoing: "Outgoing", schema.Self: "Self-references", schema.Incoming: "Incoming"}
	sections := make([]string, len(tables))
	for i, table := range tables {
		section := st.Bold(table.Name) + "\n"
		if len(table.References) == 0 {
			section += "  none found\n"
		}
		direction := ""
		for _, ref := range table.References {
			if ref.Direction != direction {
				direction = ref.Direction
				section += "  " + titles[direction] + ":\n"
			}
			section += "    " + formatReference(ref, st) + "\n"
		}
		sections[i] = section
	}
	return strings.Join(sections, "\n")
}

// reGeneratedKeyName matches the names that Rails generates for foreign keys and leaves out of schema.rb.
var reGeneratedKeyName = regexp.MustCompile(`^fk_rails_[0-9a-f]{10}$`)

func formatReference(ref schema.Reference, st term.Styler) string {
	line := formatKeySide(ref.FromTable, ref.FromColumns) + " -> " + formatKeySide(ref.ToTable, ref.ToColumns)
	if ref.Inferred {
		return line + "  " + st.Dim("inferred from the column name, no declared constraint")
	}
	if ref.OnDelete != "" {
		line += "  on_delete: " + ref.OnDelete
	}
	if ref.Name != "" && !reGeneratedKeyName.MatchString(ref.Name) {
		line += "  name: " + strconv.Quote(ref.Name)
	}
	return line
}

func formatKeySide(table string, columns []string) string {
	if len(columns) == 0 {
		return table + "(?)"
	}
	return table + "(" + strings.Join(columns, ", ") + ")"
}
