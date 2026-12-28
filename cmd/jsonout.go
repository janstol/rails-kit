package cmd

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/janstol/rails-kit/internal/prism"
	"github.com/janstol/rails-kit/internal/source"
)

// jsonSchemaVersion is the --json output contract version. Bump only on a
// breaking change (field removed/renamed, type changed, error code's meaning
// changed) — see docs/json.md.
const jsonSchemaVersion = 1

// Closed vocabulary of JSON error codes. Adding a code is additive; changing
// what an existing one means is breaking. Anything not explicitly coded below
// falls through to codeInternal — an honest fallback rather than a fabricated
// taxonomy.
const (
	codeNotARailsRoot   = "not_a_rails_root"
	codeNotFound        = "not_found"
	codeInvalidArgument = "invalid_argument"
	codeParseError      = "parse_error"
	codeCheckFailed     = "check_failed"
	codeInternal        = "internal"
)

// Closed vocabulary of JSON warning codes, with the same rules as the error codes.
const (
	warningSyntaxError       = "syntax_error"
	warningUnsupportedRoute  = "unsupported_route"
	warningUnsupportedSchema = "unsupported_schema"
	warningUnreadableOutput  = "unreadable_output"
)

// jsonEnvelope wraps every successful --json payload written to stdout.
type jsonEnvelope struct {
	SchemaVersion int           `json:"schema_version"`
	Command       string        `json:"command"`
	Data          any           `json:"data"`
	Warnings      []jsonWarning `json:"warnings,omitempty"`
}

// jsonErrorEnvelope wraps every failing --json payload written to stderr.
type jsonErrorEnvelope struct {
	SchemaVersion int           `json:"schema_version"`
	Command       string        `json:"command"`
	Error         jsonError     `json:"error"`
	Warnings      []jsonWarning `json:"warnings,omitempty"`
}

type jsonError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// codedError attaches a closed-vocabulary error code to an existing error so
// the top-level error handler can recover it via errors.As without the
// internal packages knowing anything about JSON.
type codedError struct {
	code string
	err  error
}

func coded(code string, err error) error {
	if err == nil {
		return nil
	}
	return &codedError{code: code, err: err}
}

func (e *codedError) Error() string { return e.err.Error() }
func (e *codedError) Unwrap() error { return e.err }

// countArgs gives errors from Cobra's argument count validators the code invalid_argument.
func countArgs(validate cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		return coded(codeInvalidArgument, validate(cmd, args))
	}
}

// jsonWarning says why a result may be incomplete. It must stay comparable, see uniqueWarnings. Location is empty if the problem is not in a file.
type jsonWarning struct {
	Code     string          `json:"code"`
	Message  string          `json:"message"`
	Location source.Location `json:"location,omitzero"`

	path string // path as shown on stderr
}

func newWarning(root, code, path string, line int, message string) jsonWarning {
	return jsonWarning{Code: code, Message: message, Location: source.Location{Path: rootRelPath(root, path), StartLine: line}, path: path}
}

// syntaxWarnings converts the recoverable syntax errors of the Ruby file at path.
func syntaxWarnings(root, path string, diagnostics []prism.Diagnostic) []jsonWarning {
	var warnings []jsonWarning
	for _, d := range diagnostics {
		warnings = append(warnings, newWarning(root, warningSyntaxError, path, d.Line, d.Message))
	}
	return warnings
}

// rootRelPath is source.RelPath for paths of which only one may be absolute, such as a drawn route file under a relative --root.
func rootRelPath(root, path string) string {
	absRoot, rootErr := filepath.Abs(root)
	absPath, pathErr := filepath.Abs(path)
	if rootErr != nil || pathErr != nil {
		return source.RelPath(root, path)
	}
	return source.RelPath(absRoot, absPath)
}

// uniqueWarnings drops repeated warnings and keeps the order. A route concern, for example, is read again for each use.
func uniqueWarnings(warnings []jsonWarning) []jsonWarning {
	var unique []jsonWarning
	seen := make(map[jsonWarning]bool, len(warnings))
	for _, w := range warnings {
		if !seen[w] {
			seen[w] = true
			unique = append(unique, w)
		}
	}
	return unique
}

func formatWarnings(warnings []jsonWarning) string {
	var sb strings.Builder
	for _, w := range uniqueWarnings(warnings) {
		if w.path == "" {
			_, _ = fmt.Fprintf(&sb, "Warning: %s\n", w.Message)
			continue
		}
		_, _ = fmt.Fprintf(&sb, "Warning: %s:%d: %s\n", w.path, w.Location.StartLine, w.Message)
	}
	return sb.String()
}

func hasPartialResult(warnings []jsonWarning) bool {
	for _, w := range warnings {
		switch w.Code {
		case warningSyntaxError, warningUnsupportedRoute, warningUnsupportedSchema, warningUnreadableOutput:
			return true
		}
	}
	return false
}

// printReport renders only the requested format. A completed check can fail while keeping the report on stdout.
func printReport[T any](cmd *cobra.Command, warnings []jsonWarning, failure string, data func() T, render func() string) error {
	strict, err := cmd.Flags().GetBool("strict")
	if err != nil {
		return err
	}
	if strict && hasPartialResult(warnings) {
		if failure != "" {
			failure += "; "
		}
		failure += "--strict found incomplete parsing results"
	}
	if jsonFlag {
		if err := printJSON(cmd, data(), warnings...); err != nil {
			return err
		}
	} else if _, err := fmt.Fprint(cmd.OutOrStdout(), render()); err != nil {
		return err
	}

	// A failed JSON report already contains the warnings. Keep stderr for a single error envelope.
	if !jsonFlag || failure == "" {
		if _, err := fmt.Fprint(cmd.ErrOrStderr(), formatWarnings(warnings)); err != nil {
			return err
		}
	}
	if failure != "" {
		return coded(codeCheckFailed, errors.New(failure))
	}
	return nil
}

// printWarnings writes warnings to stderr as text, with --json too. Call it only once the command can no longer fail, and use withWarnings before that.
func printWarnings(cmd *cobra.Command, warnings []jsonWarning) {
	_, _ = fmt.Fprint(cmd.ErrOrStderr(), formatWarnings(warnings))
}

// warnedError attaches the warnings found before a fatal error, so that they are reported together with it.
type warnedError struct {
	warnings []jsonWarning
	err      error
}

func withWarnings(err error, warnings []jsonWarning) error {
	if err == nil || len(warnings) == 0 {
		return err
	}
	return &warnedError{warnings: warnings, err: err}
}

func (e *warnedError) Error() string { return e.err.Error() }
func (e *warnedError) Unwrap() error { return e.err }

// errorWarnings returns the warnings attached to err.
func errorWarnings(err error) []jsonWarning {
	var we *warnedError
	if errors.As(err, &we) {
		return we.warnings
	}
	return nil
}
