package cmd

import (
	"errors"
	"fmt"
	"sort"

	"github.com/spf13/cobra"

	"github.com/janstol/rails-kit/internal/config"
	"github.com/janstol/rails-kit/internal/pluralize"
	"github.com/janstol/rails-kit/internal/schema"
)

// schemaTableJSON is one entry of the schema command's data.tables array.
// Definition is the raw DDL block text (create_table + indexes + foreign
// keys), not structured columns — internal/schema.ExtractTableMap returns
// map[string]string, not a parsed column list. It is omitted in list mode.
type schemaTableJSON struct {
	Name       string `json:"name"`
	Definition string `json:"definition,omitempty"`
}

type schemaJSON struct {
	Tables []schemaTableJSON `json:"tables"`
}

var (
	schemaDiff       string
	schemaReferences bool
)

var schemaCmd = &cobra.Command{
	Use:   "schema [table...]",
	Short: "Extract table definitions from schema.rb or structure.sql",
	Long: `Extract table definitions from db/schema.rb or db/structure.sql.

Both formats are supported. If schema.rb is not found, structure.sql is
tried automatically. The path can also be set via schema_path in .rails-kit.yml.

With no arguments, lists all table names.
With table names, prints the full table definition plus associated
indexes and foreign keys for each table.

A table name that exists in several PostgreSQL schemas is listed with its
schema and must be requested that way, for example audit.users.

With --diff main, lists the tables, columns, indexes, keys and constraints that
were added, dropped or changed since that Git revision, including uncommitted
edits. Any commit, branch or tag works. Table names limit the comparison. The
checkout is not touched. MySQL and SQLite are supported through schema.rb only.

With table names and --references, lists the foreign keys from and to each table
instead of its definition. Columns such as user_id without a declared constraint
are matched by name and marked as inferred.`,
	ValidArgsFunction: completeSchemaArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		diff := cmd.Flags().Changed("diff")
		if diff && schemaDiff == "" {
			return coded(codeInvalidArgument, fmt.Errorf("--diff needs a Git revision, for example --diff main"))
		}
		if schemaReferences && diff {
			return coded(codeInvalidArgument, fmt.Errorf("--references and --diff cannot be used together"))
		}
		if schemaReferences && len(args) == 0 {
			return coded(codeInvalidArgument, fmt.Errorf("--references needs at least one table"))
		}

		root, cfg, err := loadConfig()
		if err != nil {
			return err
		}
		schemaPath := config.ResolveSchemaPath(root, cfg)

		if diff {
			return runSchemaDiff(cmd, root, schemaPath, args)
		}
		if schemaReferences {
			return runSchemaReferences(cmd, root, schemaPath, args, pluralize.New(cfg.Plurals))
		}

		if len(args) == 0 {
			tables, err := schema.ListTables(schemaPath)
			if err != nil {
				return coded(codeParseError, fmt.Errorf("listing tables: %w", err))
			}
			if jsonFlag {
				out := schemaJSON{Tables: make([]schemaTableJSON, len(tables))}
				for i, t := range tables {
					out.Tables[i] = schemaTableJSON{Name: t}
				}
				return printJSON(cmd, out)
			}
			for _, t := range tables {
				fmt.Println(t)
			}
			return nil
		}

		if jsonFlag {
			result, err := schema.ExtractTableMap(schemaPath, args)
			if err != nil {
				return schemaExtractError(err)
			}
			names := make([]string, 0, len(result))
			for name := range result {
				names = append(names, name)
			}
			sort.Strings(names)
			out := schemaJSON{Tables: make([]schemaTableJSON, len(names))}
			for i, name := range names {
				out.Tables[i] = schemaTableJSON{Name: name, Definition: result[name]}
			}
			return printJSON(cmd, out)
		}

		out, err := schema.ExtractTables(schemaPath, args)
		if err != nil {
			return schemaExtractError(err)
		}
		fmt.Print(schema.Highlight(schemaPath, out, stdoutStyler()))
		return nil
	},
}

func schemaExtractError(err error) error {
	code := codeParseError
	var lookupErr *schema.LookupError
	if errors.As(err, &lookupErr) {
		code = codeNotFound
	}
	return coded(code, fmt.Errorf("extracting schema: %w", err))
}

func init() {
	registerCommand(rootCmd, schemaCmd, anyArgs, commandSpec{
		flags: map[string]flagRules{
			"diff":       {NonEmpty: true, Format: "git_commit"},
			"references": {Args: &someArgs, Conflicts: []string{"diff"}},
		},
		effects: prismEffects(nil),
	})
	schemaCmd.Flags().StringVar(&schemaDiff, "diff", "", "Show what changed since this Git revision, for example main or HEAD~5")
	schemaCmd.Flags().BoolVar(&schemaReferences, "references", false, "Show foreign keys from and to the named tables, with columns")
	if err := schemaCmd.RegisterFlagCompletionFunc("diff", cobra.NoFileCompletions); err != nil {
		panic(err)
	}
}
