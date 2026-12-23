package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/gitfile"
	"github.com/janstol/rails-kit/internal/prism"
	"github.com/janstol/rails-kit/internal/schema"
	"github.com/janstol/rails-kit/internal/term"
)

type schemaDiffJSON struct {
	Base schemaDiffBaseJSON `json:"base"`
	schema.Diff
}

type schemaDiffBaseJSON struct {
	Revision string `json:"revision"`
	Commit   string `json:"commit"`
}

// runSchemaDiff compares the schema file at the revision in schemaDiff with the one in the working tree.
func runSchemaDiff(cmd *cobra.Command, root, schemaPath string, names []string) error {
	label := schemaLabel(root, schemaPath)
	src, err := os.ReadFile(schemaPath)
	if err != nil {
		return coded(codeParseError, fmt.Errorf("cannot open schema: %w", err))
	}
	commit, oldSrc, err := readSchemaAt(schemaPath, label, schemaDiff)
	if err != nil {
		return err
	}

	old, err := parseSchemaVersion(schemaPath, label+" at "+schemaDiff, oldSrc)
	if err != nil {
		return err
	}
	current, err := parseSchemaVersion(schemaPath, label, src)
	if err != nil {
		return err
	}
	warnings := schemaWarnings(root, schemaPath, " (in the version at "+schemaDiff+")", old.Warnings)
	warnings = append(warnings, schemaWarnings(root, schemaPath, "", current.Warnings)...)
	diff, err := schema.Compare(old, current, names)
	if err != nil {
		return withWarnings(coded(codeNotFound, fmt.Errorf("comparing schema: %w", err)), warnings)
	}
	printWarnings(cmd, warnings)

	if jsonFlag {
		return printJSON(cmd, schemaDiffJSON{Base: schemaDiffBaseJSON{Revision: schemaDiff, Commit: commit}, Diff: diff}, warnings...)
	}
	if diff.Empty() {
		fmt.Printf("No schema changes against %s%s.\n", schemaDiff, inTables(names))
		return nil
	}
	fmt.Printf("Comparing %s with %s (%s)\n\n", label, schemaDiff, commit[:7])
	fmt.Print(formatSchemaDiff(diff, stdoutStyler()))
	return nil
}

// schemaLabel returns the schema path for messages, relative to root if the file is inside.
func schemaLabel(root, schemaPath string) string {
	if rel, err := filepath.Rel(root, schemaPath); err == nil && filepath.IsLocal(rel) {
		return filepath.ToSlash(rel)
	}
	return schemaPath
}

func inTables(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return " in " + strings.Join(names, ", ")
}

// readSchemaAt returns the commit that revision names and the schema file at that commit.
func readSchemaAt(schemaPath, label, revision string) (commit string, src []byte, err error) {
	// Git stores a symbolic link as the path it points to, so look up the file behind it.
	if resolved, err := filepath.EvalSymlinks(schemaPath); err == nil {
		schemaPath = resolved
	}
	dir, name := filepath.Split(schemaPath)

	commit, err = gitfile.ResolveCommit(dir, revision)
	if errors.Is(err, gitfile.ErrRevision) {
		return "", nil, coded(codeInvalidArgument, fmt.Errorf("--diff %q does not name a commit in this repository", revision))
	}
	if err != nil {
		return "", nil, fmt.Errorf("resolving --diff %q: %w", revision, err)
	}

	src, err = gitfile.Read(dir, commit, name)
	if errors.Is(err, gitfile.ErrNotExist) {
		alternate := config.AlternateSchemaPath(name)
		if alternate != name {
			if _, altErr := gitfile.Read(dir, commit, alternate); altErr == nil {
				return "", nil, coded(codeNotFound, fmt.Errorf("the schema format changed: %s has %s instead of %s, and the two formats cannot be compared", revision, alternate, name))
			}
		}
		return "", nil, coded(codeNotFound, fmt.Errorf("%s does not exist at %s", label, revision))
	}
	if err != nil {
		return "", nil, fmt.Errorf("reading %s at %s: %w", label, revision, err)
	}
	return commit, src, nil
}

func parseSchemaVersion(schemaPath, label string, src []byte) (*schema.Structure, error) {
	structure, err := schema.ParseStructure(schemaPath, src)
	if err != nil {
		return nil, coded(codeParseError, fmt.Errorf("%s: %w", label, err))
	}
	return structure, nil
}

// schemaWarnings converts what could not be read in the schema file at path. The suffix tells versions of the same file apart.
func schemaWarnings(root, path, suffix string, diagnostics []prism.Diagnostic) []jsonWarning {
	var warnings []jsonWarning
	for _, w := range diagnostics {
		warnings = append(warnings, newWarning(root, warningUnsupportedSchema, path, w.Line, w.Message+suffix))
	}
	return warnings
}

func formatSchemaDiff(diff schema.Diff, st term.Styler) string {
	var sections []string
	addTables := func(title string, tables []schema.DiffTable) {
		if len(tables) == 0 {
			return
		}
		section := st.Bold(title) + "\n"
		for _, table := range tables {
			section += "  " + st.Cyan(table.Name) + "\n"
		}
		sections = append(sections, section)
	}
	addTables("Added tables:", diff.Added)
	addTables("Dropped tables:", diff.Dropped)

	if len(diff.Changed) > 0 {
		section := st.Bold("Changed tables:") + "\n"
		for _, table := range diff.Changed {
			section += "  " + st.Cyan(table.Name) + "\n" + formatTableChange(table)
		}
		sections = append(sections, section)
	}
	return strings.Join(sections, "\n")
}

func formatTableChange(change schema.TableChange) string {
	var rows [][3]string // marker, label, text
	for _, column := range change.AddedColumns {
		rows = append(rows, [3]string{"+", column.Name, describeColumn(column)})
	}
	for _, column := range change.DroppedColumns {
		rows = append(rows, [3]string{"-", column.Name, describeColumn(column)})
	}
	for _, column := range change.ChangedColumns {
		rows = append(rows, [3]string{"~", column.Name, describeChanges(column.Changes)})
	}
	if len(change.ChangedOptions) > 0 {
		rows = append(rows, [3]string{"~", "(table)", describeChanges(change.ChangedOptions)})
	}
	for _, definition := range change.AddedDefinitions {
		rows = append(rows, [3]string{"+", strings.ReplaceAll(definition.Kind, "_", " "), definition.Definition})
	}
	for _, definition := range change.DroppedDefinitions {
		rows = append(rows, [3]string{"-", strings.ReplaceAll(definition.Kind, "_", " "), definition.Definition})
	}

	width := 0
	for _, row := range rows {
		width = max(width, len(row[1]))
	}
	var sb strings.Builder
	for _, row := range rows {
		// SQL strings can contain line breaks.
		text := strings.ReplaceAll(row[2], "\n", `\n`)
		_, _ = fmt.Fprintf(&sb, "    %s %-*s %s\n", row[0], width, row[1], text)
	}
	return sb.String()
}

func describeColumn(column schema.DiffColumn) string {
	parts := []string{column.Type}
	if column.Default != "" {
		parts = append(parts, "default: "+column.Default)
	}
	if !column.Null {
		parts = append(parts, "null: false")
	}
	names := make([]string, 0, len(column.Options))
	for name := range column.Options {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		parts = append(parts, name+": "+column.Options[name])
	}
	return strings.Join(parts, ", ")
}

func describeChanges(changes []schema.ValueChange) string {
	text := func(value *string) string {
		if value == nil {
			return "none"
		}
		return *value
	}
	parts := make([]string, len(changes))
	for i, change := range changes {
		parts[i] = fmt.Sprintf("%s: %s -> %s", change.Attribute, text(change.From), text(change.To))
	}
	return strings.Join(parts, "; ")
}
