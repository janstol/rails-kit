# `--json` output contract

`--json` is a persistent flag accepted by every data command. This page defines the contract:
the envelope, the shape of each command's `data`, the error-code vocabulary, and the stability
policy that governs future changes.

## Envelope

Each successful data command with `--json` writes one JSON object to **stdout** per render. With `routes --watch`, expect repeated objects as files change.

```json
{ "schema_version": 1, "command": "model", "data": { "class_name": "User", "...": "..." } }
```

Every failing `--json` invocation writes exactly one JSON object to **stderr**, leaves stdout
empty, and exits with status 1:

```json
{ "schema_version": 1, "command": "model", "error": { "code": "not_found", "message": "model \"nope\" not found" } }
```

**Exception:** when `doctor` finds blocking errors, `--check` finds problems, `routes --shadowed` finds a route that is certainly hidden or `--strict` detects partial parsing, the report is written to stdout as for a successful run, the error with the code `check_failed` is written to stderr, and the exit status is 1.

`command` is the invoked subcommand's name (e.g. `model`, `schema`, `gem` — not `rails-kit`).

A result that may be incomplete also has [`warnings`](#warnings), next to `data` or `error`.

**Known limitations:** some errors are plain text despite `--json`.

- If a flag cannot be parsed, for example an unknown one, only the flags before it take effect. `rails-kit --json model user --bogus` writes the error as JSON with the code `internal`, but `rails-kit model user --bogus --json` writes plain text. For a recognized command, put `--json` (and `--compact`) first to get flag errors as JSON.
- An unknown command, such as `rails-kit --json modle user`, is always reported as plain text, because commands are resolved before flags are parsed.

## Compact output

JSON is indented by default. Add `--compact` to print each object on one line, ending with a newline:

```bash
rails-kit context user --json --compact
```

Only the whitespace differs. Fields, their order, escaping, warnings and `schema_version` stay the same, and errors on stderr are compact too. Without `--json`, `--compact` fails with `--compact requires --json` in plain text. Completion and skill commands ignore the two flags when given together.

With `routes --watch --json --compact`, stdout has one JSON object per line when it is not a terminal. Notices and failed renders are written to stderr as text.

## Invariants

1. **`data` is always a JSON object** — never an array, never a scalar. Arrays live under a
   named key (e.g. `{"routes": [...]}`), not at the top level.
2. **A command's `data` shape depends only on its mode** (list vs. detail), never on how many
   results came back. A one-file `skeleton` invocation and a hundred-file one both return
   `{"files": [...]}`.
3. **Unknown fields must be ignored by consumers.** Adding a field to the envelope, `data`, `error` or a warning, adding
   an error or warning code, or adding a new command is not a breaking change.
4. **An empty list result is `[]`, never `null`.** Detail values can still be `null` when the source value is, such as a locale key without a translation.

## Stability policy

- `schema_version` bumps only on a breaking change: a field removed or renamed, a field's type
  changed, or an existing error or warning code's meaning changed.
- Additive changes — new fields, new error or warning codes, new commands — do **not** bump it.
- `omitempty` fields may be absent from the JSON entirely; absent means empty or zero, not
  "unknown."
- **Pre-1.0 caveat:** while rails-kit is below 1.0, `schema_version` may bump in a minor
  release. From 1.0 on, a bump is a major-version event.

## Error codes

A small, closed vocabulary. Adding a code is additive; changing what an existing one means is
breaking. Anything not explicitly listed below falls through to `internal` — an honest fallback
rather than a fabricated taxonomy.

| Code | Meaning |
|---|---|
| `not_a_rails_root` | `--root` or auto-detection did not find a Rails project (`config/application.rb` missing) |
| `not_found` | A named lookup (model, table, gem, concern, fixture, locale scope) had no match or was ambiguous, or a `routes` filter matched nothing; for named lookups, the message ends with `did you mean ...?` when close names exist |
| `invalid_argument` | Wrong number of arguments, or conflicting or malformed flags/values (e.g. `--refresh` with `--no-cache`, a bad `--color` value) |
| `parse_error` | A schema, `Gemfile.lock`, routes, or Ruby/Prism parse failure |
| `check_failed` | `doctor`, `--check`, `--shadowed` or `--strict` found a problem and kept the report on stdout |
| `internal` | Fallback for any error not covered above |

## Warnings

When rails-kit could not read part of the source, the command still succeeds with what it found, and the envelope says what is wrong:

```json
{
  "schema_version": 1,
  "command": "routes",
  "data": { "routes": [ { "prefix": "posts", "verb": "GET", "uri_pattern": "/posts", "controller_action": "posts#index" } ] },
  "warnings": [
    {
      "code": "unsupported_route",
      "message": "dynamic mount target is not modeled: mount app_for(:generic), at: \"/engine\"",
      "location": { "path": "config/routes.rb", "start_line": 4 }
    }
  ]
}
```

- `warnings` is absent when there are none. That means no known problem, not that the result is complete: other schema statements the parser does not recognize and routes added by gems, for example, are not reported.
- `code` (string): see the table below. Use it rather than the message, which can change between versions.
- `message` (string): the same text as on stderr, without the `Warning:` prefix and the location.
- `location` (optional): absent when the problem is not in a file. `path` is relative to the Rails root, with forward slashes. A file outside the root has its absolute path. `start_line` starts at 1.

| Code | Meaning |
|---|---|
| `syntax_error` | A Ruby file has a syntax error. Anything in that file can be missing or wrong |
| `unsupported_route` | `routes --static` skipped a route declaration or understood it only partly. Routes can be missing or differ |
| `unsupported_schema` | `schema --diff` skipped a statement in `schema.rb` whose table name is not a plain string, so changes to that table are missing. Or `schema --references` skipped such a statement or a foreign key with computed names, or could not find the column of a foreign key |
| `unreadable_output` | `routes --static --check` skipped lines in the output of `rails routes` that are not routes. Has no `location` |

By default, warnings do not change the exit status, and each one is listed once. They follow the order in which the files are read. A filter does not remove route warnings, since a skipped route might have matched it.

With `model --strict`, `context --strict` and `routes --static --strict`, any `syntax_error`, `unsupported_route` or `unreadable_output` warning causes exit 1 with `check_failed`. This includes warnings from inherited and included files, and with `model --referenced-by` from all model files. Missing optional context sections and inference notes alone do not fail the check. With `--check` or `--shadowed`, findings and parsing warnings share one error. Fatal errors keep their original code.

On success, the same warnings are also written to stderr as text lines, `Warning: path:line: message`, or `Warning: message` without a location. Only `skeleton` writes nothing there. When a command fails after a warning, they are only in the JSON object on stderr, next to `error`, so stderr can still be parsed as one object. When the error code is `check_failed`, the warnings are only in the report on stdout, for the same reason. The exception is `routes --watch`, which keeps running and prints the warnings and the error of a failed render as text.

These problems are not in `warnings`: missing metadata in `about` (see its `data.warnings`), sections missing from `context` (see `data.unavailable`), and problems with the routes cache, which appear only on stderr. `routes` without `--static` can also print the progress line `Running rails routes (this may take a moment)...` to stderr, before the JSON error object if it fails.

## Inferred and uncertain results

Commands report how sure a result is in their own fields. These terms describe what the fields mean:

| Term | Meaning |
|---|---|
| declared | The source states it literally |
| inferred | The source does not state it, but one candidate fits a naming convention |
| ambiguous | Several candidates fit |
| unresolved | The source refers to something that is missing or that only running Ruby can tell |
| unsupported | rails-kit does not model this syntax |

| Place | Field and value | Term |
|---|---|---|
| `context` → `schema` | `inferred: false`, `source: "declared"` | declared |
| | `inferred: true`, `source: "class_name"` or `"parent_model"` | inferred |
| | the same with a non-empty `other_candidates` | ambiguous, `table` is the first candidate |
| `context` → `routes` | `inferred: false` | The controller or action was given exactly |
| | `inferred: true` | inferred from the name of the model |
| `context` → `input` | `model_inferred: true` | inferred |
| | `model_inferred: false` | No unique model, see `unavailable` |
| `context` → `unavailable[]` | `candidates` is present | ambiguous, nothing was chosen |
| | only `reason` | unresolved, or there is nothing to show, such as no schema file |
| `context`, `related` → `categories[]` | `inferred: true` | inferred, `match` names the rule |
| `related` → `categories[]` | `inferred: false` | The model file itself |
| `context --diff`, `--staged` → `evidence[]`, `related[]` | `match: "exact"` | declared, the changed file is the model or the model sets the name of the changed table |
| | `match: "inferred"` | inferred, `reason` says from what, such as a naming rule or a route |
| | `match: "ambiguous"` | ambiguous, several models fit the file or several tables fit the model |
| `schema --references` | `inferred: false` | declared constraint |
| | `inferred: true` | inferred from the column name |
| | empty `from_columns` with an `unsupported_schema` warning | The constraint is declared, its column is unresolved |
| `model` | `table_name` | declared |
| | `table_name_dynamic: true` | unresolved, the model sets a table name that can't be read |
| `model` → `association_details[]` | `options` | declared |
| | `dynamic_options`, `unknown_options` | unresolved |
| `model --inherited` → `unresolved[]` | `reason` | unresolved |
| `model --referenced-by` → `referenced_by[]` | `certainty` | declared, inferred or ambiguous, as named |
| `model --referenced-by` → `unresolved_associations[]` | `certainty: "unresolved"` | unresolved, `reason` says why |
| `doctor --models` → `findings[]` | `severity: "unresolved"` | ambiguous, unresolved or unsupported, see `code` and `message` |
| `routes --shadowed` → `shadowed[]` | `definite: true` | declared, it follows from the paths and constraints in the source |
| | `definite: false` | `reasons` says why: `condition`, `mount`, `constraint` and `partial` are unresolved, `unsupported_option` is unsupported |
| [`warnings`](#warnings) | `unsupported_route`, `unsupported_schema` | unsupported, or understood only partly |
| | `syntax_error`, `unreadable_output` | The input could not be read fully |

The same situation can look different between commands:

- `match` is the naming rule (`exact_name`, `name_segment`) in `related` and in `context` for a target. In `context --diff` and `--staged` it is the certainty, and a naming rule is in `reason`.
- When two tables fit a model, `context` shows the first one with `other_candidates`, `context --diff` and `--staged` use `match: "ambiguous"`, and `doctor --models` does not choose and reports `unresolved_table`.

Only `warnings` affect `--strict`. Inferred, ambiguous and unresolved results do not.

Some uncertainty is not reported:

- `model` has neither `table_name` nor `table_name_dynamic` for an empty table name and for forms it does not recognize, see [`model`](#model). `context` then infers the table from the class name.
- `schema --references` leaves out a column such as `user_id` when tables in several PostgreSQL schemas fit its name and none of them is in the column's own schema.
- `context` for a target does not warn about statements in `schema.rb` that it skipped, so they do not fail its `--strict`.
- `inferred: false` in `schema --references` describes the constraint. When `add_foreign_key` does not name the column, the column follows the Rails default.

New fields follow these rules:

- A chosen result that is either stated or guessed has the boolean `inferred`. Alternatives to it are in `other_candidates`.
- A list whose items can have more than two of the terms above has `certainty` in each item, with the term as its value.
- When nothing was chosen, there is an entry with a `reason` and, if they are known, `candidates`.
- Skipped syntax is in the envelope's `warnings`.
- There is a `location` when the declaration is known.

## Method visibility

Readers that list public instance methods track bare switches (`private`, `protected`, `public`), inline definitions (`private def foo; end`) and named calls (`private :foo, "bar"`). A named call changes the definition in effect at that point. A later definition follows the current visibility switch.

Class methods follow the same rules inside `class << self`, where a named call can also change a method defined with `def self.foo` outside the block. `private_class_method` and `public_class_method` change them from the class body, by name or as `private_class_method def self.foo; end`. A bare `private` in the class body does not affect `def self.foo`. Only `skeleton` shows the visibility of class methods. Readers that list class methods include private ones.

Names can also come from a single literal array (`private %i[foo bar]`, `protected %w[foo bar]`, `public [:foo, "bar"]`) or a splatted literal array among other arguments (`private(*%i[foo bar], :baz)`). Readers keep literal symbols and strings and skip computed names and constants such as `*NAMES`.

## Declaration locations

`concerns`, `controllers`, `mailers`, `jobs`, `services`, `datagrids`, `helpers`, `decorators`, `formers`, `presenters` and `validators` add a `locations` object to their detail mode with `--locations`:

```json
{
  "class_name": "UsersController",
  "rel_path": "app/controllers/users_controller.rb",
  "filters": ["before_action :set_user, only: [:show, :edit]"],
  "layout": "\"users\"",
  "locations": {
    "filters": [ { "path": "app/controllers/users_controller.rb", "start_line": 5, "end_line": 6 } ],
    "layout": { "path": "app/controllers/users_controller.rb", "start_line": 3, "end_line": 3 }
  }
}
```

- The keys are those of the fields that hold declarations. A list has an array of the same length and order. A single value (`layout`, `queue`, `decorate` and `scope`) has one object. A key is absent when its field is, and `locations` is `{}` for a file without entries.
- `path` has the same value as `rel_path`, or `path` in `concerns`. It is relative to the project, except for files in a configured directory outside the project.
- `end_line` is the last line of the declaration, including its block and the text of heredocs. Entries from one call, such as `helper_method :a, :b`, all have the location of the whole call.
- If a single value is set more than once, the location is that of the call whose value is shown.
- Without a name, `--locations` fails with `invalid_argument`, because the list has no declarations.

[`model`](#model) and static [`routes`](#routes) have their own `--locations`, described there.

## Commands and their `data` shapes

### `capabilities`

`rails-kit capabilities --json` works without a Rails project. This abbreviated example shows selected fields of the first command.

```json
{
  "schema_version": 1,
  "command": "capabilities",
  "data": {
    "cli_version": "dev",
    "commands": [
      {
        "path": "about",
        "usage": "rails-kit about [flags]",
        "aliases": [],
        "flags": [
          {"name": "color", "shorthand": "", "type": "string", "default": "auto", "inherited": true},
          {"name": "compact", "shorthand": "", "type": "bool", "default": "false", "inherited": true, "requires": ["json"]},
          {"name": "json", "shorthand": "", "type": "bool", "default": "false", "inherited": true},
          {"name": "root", "shorthand": "r", "type": "string", "default": "", "inherited": true},
          {"name": "runtime", "shorthand": "", "type": "bool", "default": "false", "inherited": false}
        ],
        "output_modes": ["json", "text"],
        "project": "required",
        "args": {"min": 0, "max": 0},
        "exit": {"success": 0, "error": 1, "retained_reports": []},
        "file_effects": [],
        "booted_app_effects": "unknown",
        "rails_boot": {
          "rules": [{"when": {"runtime": true}, "boot": "always"}],
          "fallback": "never"
        }
      }
    ]
  }
}
```

`cli_version` matches `version --json` → `data.version`. The envelope's `schema_version` identifies the JSON contract shared by all data commands.

- `commands` sorts public runnable commands by full path relative to the executable, including nested paths such as `skill install`. Aliases and output modes sort alphabetically. Empty lists are `[]`.
- `flags` sorts by long name and omits hidden flags and Cobra's generated help and version flags. Local flags take precedence over inherited flags. Defaults are the declared strings, independent of the current invocation. An empty shorthand means no short flag.
- Use `output_modes` to decide whether to request JSON. Completion commands emit a `script` and skill commands emit `text`, even though both inherit `--json`. An optional `repeat_flag` names the boolean flag that repeats output (`watch` for routes).
- An optional `args_flag` names the boolean flag without which positional arguments are rejected (`models` for doctor).
- `project` is `required`, `none` or `local_only`. Skill operations use a project only with `--local`. For local installation, an explicit `--root` may point to a non-Rails directory.

For valid invocations, evaluate `rails_boot.rules` in order. Match every flag in `when` against its effective boolean value, using defaults for omitted flags. Use the first matching `boot`, or `fallback` if none match. Rules describe each render, including watch updates.

| Invocation | Rails boot |
| --- | --- |
| `routes --static --check` | `always` |
| Other `routes --static` | `never` |
| `routes --refresh` or `routes --no-cache` | `always` |
| Other `routes` | `on_cache_miss` (missing or stale cache) |
| `about --runtime` | `always` |
| All other commands and modes | `never` |

#### Validating an invocation

Use the long names without leading dashes in all rules. Each flag's `description` is its help text. A boolean is active when its effective value is true. Other flags are active when explicitly supplied, even with an empty value. For example, `--check=false` imposes no requirements, while `--diff=` fails validation.

1. Check the flag type. An array in `accepted_values` lists the allowed choices. A `null` value means there is no additional enumeration. With `per_item: true`, apply the restrictions to each item. For `context --only`, split the comma-separated list and trim whitespace. For `skeleton --exclude`, each occurrence supplies one glob. `non_empty` rejects empty values or lists. An inclusive `minimum` uses the flag's type, so compare durations numerically. The 100ms minimum applies even without `--watch`.
2. For each active flag, check that every flag in `requires` is active and every flag in `conflicts` is inactive. A conflict excludes the pair whichever flag lists it. `distinct_from` requires different values. For example, `locales --missing cs --against en` needs both names and rejects a positional scope.
3. Count positional arguments using the command's inclusive `args.min` and `args.max` (`null` means unbounded). An active flag's `args` replaces these bounds. Apply all active overrides together. For example, `doctor` takes zero names by default and zero or more with `--models`. Both `schema --references` and `gem --why` require a name, but only the former accepts several.
4. Check any `format` restrictions. A `git_commit` must resolve to a commit in the project repository. A `rails_root_relative_glob` must be a valid relative glob without a `..` path segment. Project-dependent checks such as finding a table still happen at execution time.

For example, the following fields describe the constraints on the routes flag `--check`.

```json
{"name": "check", "requires": ["static"], "conflicts": ["watch", "locations"]}
```

#### Exits and file effects

`exit.success` is 0 and `exit.error` is 1. Each entry in `exit.retained_reports` gives a `reason`, an optional enabling `flag` and an error `code`. When the condition occurs, keep the completed report on stdout even though the command exits 1 with `check_failed` on stderr in JSON mode. This covers doctor error findings, route or translation differences with `--check`, hidden routes with `--shadowed`, and incomplete parsing with `--strict`. The latter includes skipped Rails output lines during a route check. Ordinary failures can occur before any report. The optional `exit.continue_on_render_error` names the flag that keeps the command running after a render fails. With `routes --watch`, setup errors still exit and an interrupt stops the loop.

`file_effects` lists possible operations on tool-managed caches and skills. It excludes ordinary project inputs. Evaluate **every** matching entry per render. Match all effective booleans in `when`, if present. An optional `target` matches the effective skill target or `all`. A `condition` further limits the operation. `destination` uses symbolic paths so discovery never needs to inspect a project, home or cache directory.

- The route cache under `<root>/tmp` uses an environment-specific `<digest>`. Normal renders may read it and write on `cache_miss` (including stale data). Refresh writes without reading. Static mode, including checks, and `--no-cache` bypass this cache. Writes can be skipped if sources change or caching fails.
- Prism may read the shared compiled parser under `<user_cache>` during `prism_parse`, write on `prism_cache_miss` or remove the cache tree on `cached_parser_init_failed`. This applies only when the invocation actually parses Ruby.
- Skills use `<home>` by default and `<root>` with `--local`. Install can create directories and write or overwrite the listed files. Uninstall uses `remove_tree` to remove the entire selected skill directory recursively.

When Rails boots, `booted_app_effects: "unknown"` means the application's own side effects are outside this inventory.

### `doctor`

`data` contains the absolute `root`, a boolean `ok` and an ordered `checks` array. Each check has a `key` (configuration path key or `routes`), absolute requested `path` and `status`. A schema fallback adds `selected_path`. Errors include `detail`.

The statuses are `ok`, `optional` (absent default), `warning` (see envelope warnings) and `error`. Only `error` makes `ok` false and produces `check_failed`. Invalid roots and configuration failures produce only an error envelope with `not_a_rails_root` or `parse_error`.

With `--models` there is also a `models` object:

```json
{
  "selected": 3,
  "checked": 2,
  "skipped": 1,
  "unresolved": 0,
  "declarations": 4,
  "findings": [
    {
      "severity": "error",
      "code": "missing_foreign_key",
      "model": "Card",
      "location": { "path": "app/models/card.rb", "start_line": 27, "end_line": 27 },
      "declaration": "belongs_to :owner",
      "table": "cards",
      "column": "owner_id",
      "schema_path": "db/schema.rb",
      "message": "cards has no column owner_id"
    }
  ]
}
```

- `selected` is the number of model files, and the sum of `checked`, `skipped` (concerns, abstract classes and classes that are not Active Record models) and `unresolved` (nothing in the file could be checked). A checked model can still have single declarations that are unresolved
- `declarations` counts those that were compared with the columns of a table, whether or not there was a problem
- `findings` is sorted by model, path, line and code, and is `[]` if there are none. `severity`, `code` and `message` are always present, the other fields when they are known. `column` lists the columns of a composite key separated by commas. `path` and `schema_path` are relative to the Rails root. A `location` can lack `end_line`
- `severity` is `error`, `warning` or `unresolved`, see [`doctor`](commands.md#models-and-the-schema). Only `error` makes `ok` false

| Code | Severity | Meaning |
|---|---|---|
| `missing_foreign_key` | `error`, `warning` | The table has no key column for a `belongs_to` |
| `missing_foreign_type` | `error`, `warning` | The table has no type column for a polymorphic `belongs_to` |
| `missing_enum_column` | `warning` | The table has no column for an `enum` |
| `optional_not_null` | `warning` | A `belongs_to` has `optional: true`, but its key is `NOT NULL` |
| `virtual_attribute` | `unresolved` | There is no such column, but the model, a parent or a concern defines an attribute or a method with the name |
| `unresolved_declaration` | `unresolved` | The name, the options or the place of the declaration can't be evaluated without running Ruby |
| `incomplete_table` | `unresolved` | A column was not found, but the table can have columns that could not be read |
| `unresolved_table` | `unresolved` | The table of the model is unknown, ambiguous or not in the schema |
| `unclassified_model` | `unresolved` | It is not clear whether the class is an Active Record model |
| `not_a_model` | `unresolved` | A file that was named is a module, an abstract class or another class |
| `syntax_error`, `unreadable_file` | `unresolved` | The model file could not be read. Syntax errors are also in the envelope's [`warnings`](#warnings) |
| `schema_unavailable`, `models_unavailable` | `unresolved` | No model was checked because there is no readable schema or models directory. There is one such finding, without a model |

### `about`

```json
{ "application": "MyApp", "root": "/path", "environment": "development", "source": "static", "versions": {...}, "database": {...}, "warnings": [...] }
```

- `application` (string, omitempty), `root` (string), `environment` (string), `source` (string — `"static"` or `"runtime"`)
- `versions`: `{ "rails", "ruby", "rubygems", "rack", "bundler" }` — all strings, all omitempty
- `database`: `{ "adapters": [string], "schema_format": string }` — both omitempty
- `warnings` ([string], omitempty): metadata that could not be read. These are plain strings in `data` and separate from the [`warnings`](#warnings) of the envelope

Not covered by a golden file: `root` is an absolute, machine-dependent path.

### `schema`

Single shape for both list and extract modes — `tables` is always an array:

```json
{ "tables": [ { "name": "users" } ] }
{ "tables": [ { "name": "users", "definition": "create_table \"users\" ...\n" } ] }
```

- `name` (string) — qualified with the PostgreSQL schema (`audit.users`) only when `structure.sql` has the same table name in several schemas. Extract mode reports the name used in list mode, so requesting `public.users` returns `users` when that name is unique.
- `definition` (string, omitempty) — the raw DDL block text (`create_table` plus its indexes and
  foreign keys), not structured columns. Present only when tables were named as arguments;
  absent in list mode.

With `--references`, each table has a list of relationships instead of a definition:

```json
{
  "tables": [
    {
      "name": "users",
      "references": [
        {
          "direction": "incoming",
          "from_table": "comments",
          "from_columns": ["user_id"],
          "to_table": "users",
          "to_columns": ["id"],
          "inferred": false,
          "name": "fk_rails_03de2dc08c",
          "on_delete": "cascade"
        }
      ]
    }
  ]
}
```

- Tables are in the order given. `references` is `[]` if there are none.
- `direction` (string): `outgoing`, `self` or `incoming`, relative to `name`. The relationships are listed in this order, and in each direction declared constraints come before inferred ones.
- `from_columns` and `to_columns` ([string]) belong together by position. A list is `[]` if the columns are unknown.
- `inferred` (boolean): `true` if only the column name suggests the relationship and no constraint is declared.
- `name` and `on_delete` (strings, omitempty): `schema.rb` does not contain names that Rails generates. `on_delete` is `cascade`, `nullify`, `restrict` or `set_default`.

With `--diff`, the shape is different:

```json
{
  "base": { "revision": "main", "commit": "<full commit ID>" },
  "added": [ { "name": "invoices", "columns": [ { "name": "id", "type": "bigint", "null": false } ] } ],
  "dropped": [],
  "changed": [
    {
      "name": "users",
      "added_columns": [],
      "dropped_columns": [ { "name": "nickname", "type": "string", "null": true, "options": { "limit": "50" } } ],
      "changed_columns": [ { "name": "status", "changes": [ { "attribute": "null", "from": "true", "to": "false" } ] } ],
      "changed_options": [ { "attribute": "comment", "from": null, "to": "\"People\"" } ],
      "added_definitions": [ { "kind": "index", "definition": "[\"email\"], name: \"index_users_on_email\"" } ],
      "dropped_definitions": []
    }
  ]
}
```

- Lists are sorted by name and are `[]` when empty. `added` and `dropped` are tables, `changed_options` are options of the table itself.
- A column has `name`, `type` (strings) and `null` (boolean), and if set, `default` (string) and `options` (an object with string values).
- `default`, option values, `from`, `to` and `definition` are source text in the format of the schema file, so a Ruby string keeps its quotes. `from` or `to` is `null` when the attribute is not set.
- `kind` is `index`, `primary_key`, `foreign_key`, `check_constraint`, `unique_constraint`, `exclusion_constraint` or, less often, another word such as `partition` or `join_table`.

Errors with `--references`: `invalid_argument` without a table or together with `--diff`, `not_found` for an unknown or ambiguous table, and `parse_error` if the schema file is missing or cannot be parsed.

Errors with `--diff`: `invalid_argument` if the revision is empty or not a commit, `not_found` for an unknown or ambiguous table or if the revision does not have the schema file in the same format, `parse_error` if either version cannot be parsed or the current file is missing, and `internal` with Git's message for other Git problems.

Skipped statements are listed in the envelope's [`warnings`](#warnings). For the old version, the message ends with `(in the version at main)`, and the line refers to that version of the file.

### `routes`

```json
{ "routes": [ { "prefix": "users", "verb": "GET", "uri_pattern": "/users", "controller_action": "users#index" } ] }
```

Each entry: `prefix`, `verb`, `uri_pattern`, `controller_action` (all strings, no omitempty —
Rails' own `rails routes` output can have blank prefixes/verbs, e.g. for `match ... via: :all`
or mount points).

A filter that matches no routes fails with `not_found`, with or without `--static`. Output from `rails routes` that is not a routes table fails with `parse_error`.

With `--static --locations`, each entry also has a `location`:

```json
{ "prefix": "root", "verb": "GET", "uri_pattern": "/", "controller_action": "home#index", "location": { "path": "config/routes.rb", "start_line": 2, "end_line": 2 } }
```

`path` is relative to the Rails root, with forward slashes. Lines start at 1, and `end_line` is the last line of the declaration. If the declaration has a block, `end_line` is the line where the block opens.

With `--static`, skipped routes and Ruby syntax errors are listed in the envelope's [`warnings`](#warnings), also when the filter matches nothing.

With `--static --check`, which boots Rails, `data` is a comparison instead:

```json
{
  "matching": 15,
  "only_in_rails": [ { "prefix": "new_user_session", "verb": "GET", "uri_pattern": "/users/sign_in", "controller_action": "devise/sessions#new" } ],
  "only_in_static": [],
  "target_differences": [ { "verb": "GET", "uri_pattern": "/reports", "static": "reports#index", "rails": "admin/reports#index" } ],
  "helper_differences": [ { "uri_pattern": "/blog", "static": ["blorgh_engine"], "rails": ["blorgh"] } ],
  "framework_routes": []
}
```

- `matching` (int): routes with the same verb, path and target on both sides.
- `only_in_rails`, `only_in_static`: routes that the other side does not have. Every entry has one verb, so `GET|POST` becomes two entries. Paths have no `(.:format)`, targets no constraints, and mounted objects are shortened to their class, such as `#<Sprockets::Environment>`.
- `target_differences`: routes with the same verb and path but different targets.
- `helper_differences`: helper names per path, for paths that both sides have. A side without a name has `[]`.
- `framework_routes`: routes that Rails and its standard gems add on their own. They do not fail the check.

All lists are sorted by path and are `[]` when empty. If there are differences, a `check_failed` error is also written to stderr. If Rails cannot run, or the route files change during the run, the code is `internal` and there is no report. Output without a readable routes table fails with `parse_error`.

With `--static --shadowed`, `data` lists routes that Rails does not reach because of an earlier one:

```json
{
  "checked": 17,
  "shadowed": [
    {
      "definite": true,
      "verb": "GET",
      "earlier": { "prefix": "user", "verb": "GET", "uri_pattern": "/users/:id", "controller_action": "users#show", "location": { "path": "config/routes.rb", "start_line": 3, "end_line": 3 } },
      "later": { "prefix": "users_new", "verb": "GET", "uri_pattern": "/users/new", "controller_action": "users#new", "location": { "path": "config/routes.rb", "start_line": 8, "end_line": 8 } },
      "reasons": []
    }
  ]
}
```

- `checked` (int): routes that match the filter, or all routes.
- `shadowed`: in the order in which Rails registers the later routes, with one entry per hidden verb. `[]` when nothing is hidden.
- `verb`: the hidden verb, empty for any verb. The routes themselves can have more.
- `definite` (bool): whether the later route is certainly hidden. If so, `reasons` is `[]` and a `check_failed` error is also written to stderr. Otherwise `reasons` has one or more of `condition`, `mount`, `constraint`, `partial` and `unsupported_option`, see [Hidden routes](static-routes.md#hidden-routes).

### `related`

```json
{ "model": "user", "plural": "users", "categories": [ { "label": "Model", "match": "exact_name", "inferred": false, "files": ["app/models/user.rb"] } ] }
```

- `model`, `plural` (strings)
- `categories`: array of `{ "label": string, "match": string, "inferred": bool, "files": [string] }`. `match` is `exact_name` (the conventional file or directory name) or `name_segment` (the name of the model is one part of the file or directory name). `inferred` is `false` only for `Model`, the file that the others are matched to

### `model`

```json
{ "class_name": "User", "parent_class": "ApplicationRecord", "rel_path": "app/models/user.rb", "table_name": "accounts", "concerns": [...], "associations": [...], "association_details": [...], "validations": [...], "scopes": [...], "callbacks": [...], "enums": [...], "delegates": [...] }
```

`class_name` and `rel_path` are always present; every other field is `omitempty` (absent when
the model has none of that kind). Recoverable Ruby syntax errors are reported in the envelope's [`warnings`](#warnings) and on stderr, and the partial data keeps this shape. The same applies to the other commands that read a single Ruby file.

`table_name` is the name set in the model as a plain string. `table_name_dynamic` is `true` when the model sets it in another way, such as `self.table_name = PREFIX + "users"` or its own `def self.table_name`, and `table_name` is then absent. Without either field, no table name was recognized in the model. That is usually because it does not set one, but an empty name (`self.table_name = ""`) and forms such as `self.table_name ||= "users"` or `User.table_name = "users"` are not reported.

`parent_class` is the parent as written, so it can start with `::`. `concerns` has one entry per included module, also for `include A, B`.

`association_details` has one object for each entry in `associations`, in the same order, and is absent when that list is. It is there with and without `--locations`. For

```ruby
belongs_to :account, class_name: "Billing::Account", optional: false, inverse_of: nil, touch: touch_account?, **defaults
```

it is:

```json
{
  "associations": ["belongs_to :account, class_name: Billing::Account, inverse_of: nil"],
  "association_details": [
    {
      "kind": "belongs_to",
      "name": "account",
      "location": { "path": "app/models/order.rb", "start_line": 2, "end_line": 2 },
      "options": { "class_name": "Billing::Account", "inverse_of": null, "optional": false },
      "dynamic_options": ["touch"],
      "unknown_options": true
    }
  ]
}
```

- `kind`: `belongs_to`, `has_one`, `has_many` or `has_and_belongs_to_many`
- `location`: the same as in `locations`, described below
- `options`: the options with a literal value, `{}` if there are none. Only `autosave`, `class_name`, `counter_cache`, `dependent`, `foreign_key`, `inverse_of`, `optional`, `polymorphic`, `primary_key`, `source`, `source_type`, `strict_loading`, `through` and `touch` are reported, other options are left out. A symbol becomes a string, `nil` becomes `null`, and arrays and hashes of literals are kept, such as `["shop_id", "id"]` for a composite key. Rails defaults are not filled in and a class is not inferred from the name, so `class_name` is there only if it is declared
- `dynamic_options` ([string], omitempty): those of the same options that are given with a value that can't be read without running Ruby, such as a method call or a constant, or that has no equivalent in JSON, such as `{ a: 1, "a" => 2 }`, sorted by name. An option in neither list is not in the declaration
- `unknown_options` (`true` or absent): the declaration can have more options than those visible, for example from `**defaults`, `*args` or a computed key. Any option can then be set or overridden, also one in `options`

Associations in nested classes are included, as in `associations`.

With `--locations` there are two more fields:

```json
{
  "class_name": "Order",
  "rel_path": "app/models/order.rb",
  "associations": ["belongs_to :account", "has_many :items, dependent: destroy"],
  "methods": ["total(currency = \"EUR\")"],
  "locations": {
    "associations": [
      { "path": "app/models/order.rb", "start_line": 4, "end_line": 4 },
      { "path": "app/models/order.rb", "start_line": 5, "end_line": 6 }
    ],
    "methods": [ { "path": "app/models/order.rb", "start_line": 11, "end_line": 13 } ]
  }
}
```

- `methods` ([string], omitempty): signatures of [public instance methods](#method-visibility) and all class methods
- `locations`: has the same keys as the lists above, from `concerns` to `delegates`, and `methods`. Each array has the same length and order as the list with that name, and is absent when the list is. Modules from one `include A, B` all have the location of the whole call. For a model without any entries, `locations` is `{}`. `path` has the same value as `rel_path`. `end_line` is the last line of the declaration, including its block and the text of heredocs

With `--inherited` there are two more fields, which are always present and `[]` when empty. All others describe only the model itself, as without the flag:

```json
{
  "class_name": "Admin",
  "parent_class": "User",
  "rel_path": "app/models/admin.rb",
  "concerns": ["Auditable"],
  "inherited": [
    { "kind": "concern", "class_name": "Auditable", "rel_path": "app/models/concerns/auditable.rb", "associations": ["has_many :audit_logs"], "included_by": ["Admin"] },
    { "kind": "parent", "class_name": "User", "parent_class": "Spree::User", "rel_path": "app/models/user.rb", "concerns": ["Sluggable::Model"], "associations": ["has_many :posts, dependent: destroy"] }
  ],
  "unresolved": [
    { "kind": "concern", "name": "Sluggable::Model", "referenced_by": "User", "reason": "not_found" },
    { "kind": "parent", "name": "Spree::User", "referenced_by": "User", "reason": "not_found" }
  ]
}
```

- `inherited`: the parent classes and included concerns found in the project, in the order described for [`model`](commands.md#model). Each entry has the same fields as a model, plus `kind` (`parent` or `concern`) and, for a concern, `included_by` ([string]), the classes and modules that include it. An entry without any of the lists was read and declares nothing
- `unresolved`: what was not followed. `name` is the constant or expression as written, and `referenced_by` is the class or module that uses it. `reason` is `not_found`, `dynamic` (not a constant, or a constant that is assigned a value), `cycle` (the parent is already in the chain) or `unreadable` (the file can't be read)
- With `--locations` as well, each `inherited` entry has its own `methods` and `locations`, and `path` has the same value as `rel_path` of that entry

Syntax errors in every file that was read are in `warnings`, also if the file does not define the expected constant.

With `--referenced-by`, `data` has another shape. All four fields are always present, and the arrays are `[]` when empty:

```json
{
  "class_name": "User",
  "rel_path": "app/models/user.rb",
  "referenced_by": [
    {
      "model": "Owned",
      "certainty": "inferred",
      "included_by": ["Order"],
      "kind": "belongs_to",
      "name": "user",
      "location": { "path": "app/models/concerns/owned.rb", "start_line": 5, "end_line": 5 },
      "options": {}
    }
  ],
  "unresolved_associations": [
    {
      "model": "Note",
      "certainty": "unresolved",
      "reason": "polymorphic",
      "kind": "belongs_to",
      "name": "notable",
      "location": { "path": "app/models/note.rb", "start_line": 2, "end_line": 2 },
      "options": { "polymorphic": true }
    }
  ]
}
```

- `referenced_by`: the associations that point to the model, sorted by path, line and `model`. `unresolved_associations` are those for which the source does not tell, see [`model`](commands.md#model)
- `model`: the class or concern that has the declaration, and `included_by` ([string], only for a concern): the classes for which the entry applies. A concern can have several entries for one declaration if the result differs between classes
- `certainty`: `declared`, `inferred` or `ambiguous` in `referenced_by`, and `unresolved` in `unresolved_associations`
- `reason` (only for `ambiguous` and `unresolved`): `polymorphic`, `computed_name`, `computed_option`, `hidden_options` (such as `**opts`), `class_not_found`, `several_classes`, `several_sources`, `through_not_followed`, `rejected_alias` (a constant such as `Client = User`, which Rails accepts only as `::Client`), `dynamic_constant` (a constant with a value that can't be followed) or `not_included` (a concern that no class includes)
- The other fields are those of `association_details`. `name` is `""` if it is computed

For an alias such as `Client = User`, `class_name` and `rel_path` are those of `User`. A module, or a constant with a value that is not a class in the project, is an `invalid_argument` error.

### `context`

```json
{
  "name": "order",
  "model": { "class_name": "Order", "rel_path": "app/models/order.rb" },
  "schema": { "table": "orders", "source": "class_name", "inferred": true, "other_candidates": [], "definition": "create_table \"orders\" ...\n" },
  "routes": { "controller": "orders", "inferred": true, "routes": [ { "prefix": "orders", "verb": "GET", "uri_pattern": "/orders", "controller_action": "orders#index" } ] },
  "related": { "categories": [ { "label": "Service", "match": "name_segment", "inferred": true, "files": ["app/services/order_export_service.rb"] } ] },
  "unavailable": []
}
```

For controller paths, actions and service paths, the response also includes input metadata. For example, `rails-kit context 'users#update' --json` can return this field inside `data`.

```json
{ "input": { "kind": "action", "target": "users#update", "model_inferred": true } }
```

- `input` is absent for direct model lookups. Its `kind` is `controller`, `action` or `service`. The `target` preserves the original argument. A true `model_inferred` means a model was matched by convention.
- `name` gives the model path below the models directory, such as `admin/order`. Without a unique model it gives the normalized file path or action. Ambiguous matches list the model names in `candidates` of the affected `unavailable` entries.
- `routes.inferred` is false for exact controller and action matches and true for model and service lookups. An action retains all matching verbs and paths. Direct routes can be present without a model.
- `model`: the same shape as the `model` command
- `schema.source`: `declared` (set in the model), `class_name` or `parent_model`; `schema.other_candidates` lists further tables that fit the naming convention
- `related.categories[].match`: `exact_name` or `name_segment`
- `unavailable`: array of `{ "section": string, "reason": string, "candidates": [string] }` for sections that could not be filled. `candidates` has the sorted names of the models that fit, and is present only when there are several

`model`, `schema`, `routes` and `related` are absent when they are not selected with `--only` or are listed in `unavailable`. A partial result is still a success.

The envelope's [`warnings`](#warnings) list problems in the model first, then in the files read to find the table of a parent model, then in the routes files.

#### Git context

`context --diff <revision>` and `context --staged` return a batch in `data`. For example, an empty staged report on an unborn branch looks like this.

```json
{ "mode": "staged", "base": "", "changes": [], "models": [], "routes": [], "unavailable": [] }
```

- `mode` is `diff` or `staged`. The `base` is the full commit ID or an empty string for an unborn branch. The `before` side refers to this base. The `after` side refers to tracked working files for `diff` and stage-zero index entries for `staged`.
- Each item in `changes` has a Git status letter and Rails-root-relative paths. Additions omit `old_path`, deletions omit `new_path` and renames include both.
- Each item in `models` groups a model `path` and sorted `evidence`. Evidence gives the `side`, `path`, optional `line`, `reason` and a `match` of `exact`, `inferred` or `ambiguous`. Tied candidates each retain the evidence. When available, `definitions` lists the side, class and line, and `related` lists file evidence with naming rules.
- `schema` gives the `before` and `after` dump paths and the same `added`, `dropped` and `changed` arrays as `schema --diff`. Identical dump bytes or unavailable comparisons omit this field.
- `routes` contains static route entries with locations, a `side` and a `status` of `added`, `removed` or `controller`. The last indicates an unchanged route for a changed controller.
- `unavailable` lists section and reason pairs, including unresolved lookups. The envelope carries parsing warnings. In Git context `unsupported_schema` also triggers `--strict`.

`--only` can omit `definitions`, `related`, `schema` and `routes`. The change list and model paths with their lookup evidence remain available.

### `fixtures`

List mode:

```json
{ "files": ["users", "orders"] }
```

Detail mode (distinct key — genuinely a different operation, still an object):

```json
{ "file": "users.yml", "entries": { "alice": { "name": "Alice", "email": "__ERB__" } } }
```

`entries` is a map keyed by fixture name; values are the fixture's visible fields (Rails
metadata entries hidden, ERB-derived scalars replaced with `"__ERB__"`).

### `locales`

List mode:

```json
{ "scopes": ["en.views.users", "en.time.formats"] }
```

Detail mode:

```json
{ "scope": "en.views.users", "value": { "title": "Users" } }
```

`value` mirrors whatever the locale tree holds at that scope — an object, a string, or another
nested structure. No fixed schema beyond "valid JSON." `value` is always string-keyed, whatever
the YAML source used.

Comparison mode, with `--missing cs --against en`:

```json
{ "locale": "cs", "against": "en", "missing": ["orders.empty"], "type_mismatches": [], "placeholders": [ { "path": "orders.greeting", "missing": ["name"], "unexpected": ["username"] } ] }
```

`type_mismatches` includes the key path when one locale has a list and the other has a scalar. When both have lists, `placeholders` compares names across each entire list, regardless of length or item order.

Paths leave out the locale. All lists are sorted and are `[]` when empty. With `--check`, problems also produce a `check_failed` error on stderr.

### `gem`

List mode:

```json
{ "gems": [ { "name": "rails", "version": "7.1.3" } ] }
```

Detail mode returns the full gem object directly under `data` (not list-wrapped, since it's
already an object):

```json
{ "name": "rails", "version": "7.1.3", "source": "rubygems", "source_url": "https://rubygems.org/", "dependencies": [ { "name": "activesupport", "constraint": ">= 6.0" } ] }
```

- `name`, `version`, `source` (`"rubygems"|"git"|"path"`), `source_url` — always present
- `revision`, `branch`, `tag`, `ref` (strings, omitempty) — git source metadata
- `dependencies` (array of `{ "name", "constraint" (omitempty) }`, omitempty)

When a name has multiple locked specs, the list still contains one entry per name. List entries and `--why` results add a `variants` array of raw version strings, for example `["1.18.0", "1.18.0-x86_64-linux"]`. Detail results instead include a `variants` array of objects with the version, source fields and dependencies of each spec. The top-level `dependencies` array combines distinct (name, constraint) pairs sorted by name and then constraint. Single specs omit `variants` and retain their original dependency order.

The first variant supplies the scalar `version` and source fields. An identifiable generic Ruby spec comes first, followed by lexical version order with source metadata breaking ties. This display order also determines the versions shown by `about`. It does not select a platform.

With `--why`, `data` explains why the gem is in the lockfile:

```json
{ "name": "rack", "version": "3.0.8", "direct": false, "paths": [ [ { "name": "rails", "constraint": "~> 7.1" }, { "name": "actionpack", "constraint": "= 7.1.3" }, { "name": "rack", "constraint": ">= 2.2.4" } ] ], "other_paths": true }
```

- `name` and `direct` (bool, whether it is a direct dependency) are always present. `version` (string, omitempty) is absent when the lockfile has no version for the name, as with `bundler`.
- `paths` (array of arrays of `{ "name", "constraint" (omitempty) }`) lead from a direct dependency to the gem. Each `constraint` is set by the previous entry, or by the Gemfile for the first. The list has a shortest path from each direct dependency that leads to the gem and at least one path through each gem that requires it, sorted by length and then by name. It is `[]` when no direct dependency requires the gem.
- `other_paths` (bool) says whether there are paths that are not in `paths`.

Paths span all locked platforms and do not establish installability on this machine. Paths are distinct by gem name sequence. When variants specify different constraints for the same dependency, the path shows the first constraint in lexical order. See the parent gem’s detail output for all constraints.

### `concerns`

List mode:

```json
{ "model_concerns": ["searchable"], "controller_concerns": ["authenticatable"] }
```

Detail mode returns the full concern object directly under `data`:

```json
{ "name": "Searchable", "path": "app/models/concerns/searchable.rb", "type": "model", "methods": [...], "class_methods": [...], "has_included_block": true, "has_class_methods_block": false }
```

`methods` and `class_methods` are `omitempty`; `has_included_block` and
`has_class_methods_block` are always present.

`locations` is only there with `--locations`, see [Declaration locations](#declaration-locations).

### `controllers`

List mode:

```json
{ "controllers": ["admin/reports", "application", "users"] }
```

Detail mode returns the full controller object directly under `data`:

```json
{ "class_name": "UsersController", "parent_class": "ApplicationController", "rel_path": "app/controllers/users_controller.rb", "filters": [...], "rescue_from": [...], "helper_methods": [...], "layout": "\"users\"", "respond_to": [...], "strong_params": [...], "actions": [...] }
```

`class_name` and `rel_path` are always present; every other field is `omitempty` (absent when
the controller has none of that kind). Only the controller's own file is parsed -- filters and
other declarations inherited from a superclass are not resolved; `parent_class` names it.

`actions` lists the controller's own [public instance methods](#method-visibility).

`locations` is only there with `--locations`, see [Declaration locations](#declaration-locations).

### `mailers`

List mode:

```json
{ "mailers": ["admin/notification", "application", "user"] }
```

Detail mode returns the full mailer object directly under `data`:

```json
{ "class_name": "UserMailer", "parent_class": "ApplicationMailer", "rel_path": "app/mailers/user_mailer.rb", "concerns": [...], "default": [...], "layout": "\"mailer\"", "attachments": [...], "methods": [...] }
```

- `class_name` and `rel_path` are always present; every other field is `omitempty`.
- `default` entries are `key: value` pairs (e.g. `from: "noreply@example.com"`), one per key, in
  source order; multiple `default` calls append in order.
- `attachments` entries are `attachments["name"]` (regular) or `attachments.inline["name"]`
  (inline), collected from inside action methods regardless of visibility.
- `methods` are [public action methods](#method-visibility).
- Only the mailer's own file is parsed -- defaults and other declarations inherited from a
  superclass are not resolved; `parent_class` names it.
- `locations` is only there with `--locations`, see [Declaration locations](#declaration-locations).

### `jobs`

List mode:

```json
{ "jobs": ["admin/export", "application", "sync_user"] }
```

Detail mode returns the full job object directly under `data`:

```json
{ "class_name": "SyncUserJob", "parent_class": "ApplicationJob", "rel_path": "app/jobs/sync_user_job.rb", "concerns": [...], "queue": ":default", "retry_on": [...], "discard_on": [...], "methods": [...] }
```

- `class_name` and `rel_path` are always present; every other field is `omitempty`.
- `queue` is the rendered queue argument: a symbol as `:name`, a string as `"name"`, an explicit
  nil as `nil`, a bare block (no args) as `(block)`, otherwise the joined source of the expression.
- `retry_on`/`discard_on` entries are `macro Class, key: value, ...` -- the exception class names
  followed by keyword options (`wait`, `attempts`, `wait_jitter`, `queue`, `priority`) in that fixed
  order regardless of source order; a trailing block with no options is noted as ` (block)`.
- `methods` are [public instance methods](#method-visibility), including `perform` when public.
- Only the job's own file is parsed -- queue, retry, and discard declarations inherited from a
  superclass (ApplicationJob, etc.) are not resolved; `parent_class` names it.
- `locations` is only there with `--locations`, see [Declaration locations](#declaration-locations).

### `services`

List mode:

```json
{ "services": ["admin/billing_service", "notification_service", "user_export_service"] }
```

Detail mode returns the full service object directly under `data`:

```json
{ "class_name": "UserExportService", "kind": "class", "rel_path": "app/services/user_export_service.rb", "concerns": [...], "constants": [...], "methods": [...] }
```

- `class_name`, `rel_path`, and `kind` are always present; every other field is `omitempty`.
- `kind` is `"class"` or `"module"`; a module-style service (`module Foo; def self.bar; end; end`)
  has `kind: "module"` and no `parent_class`.
- `constants` entries are `NAME = value` (e.g. `DEFAULT_LIMIT = 100`), with the value's whitespace
  collapsed; class-level constants are part of a service's interface.
- `methods` are [public instance methods](#method-visibility) plus class methods
  (`def self.foo`, or a def inside a `class << self` block), which are collected regardless of
  visibility.
- Services have no universal naming convention, so no suffix is appended or stripped -- the name
  is matched as given. Only the service's own file is parsed -- declarations inherited from a
  superclass are not resolved; `parent_class` names it.
- `locations` is only there with `--locations`, see [Declaration locations](#declaration-locations).

### `datagrids`

List mode:

```json
{ "datagrids": ["admin/report", "custom_grid", "example"] }
```

Detail mode returns the full datagrid object directly under `data`:

```json
{ "class_name": "ExampleDatagrid", "parent_class": "BaseDatagrid", "rel_path": "app/datagrids/example_datagrid.rb", "concerns": [...], "decorate": "ExampleDecorator", "scope": "(block)", "filters": [...], "columns": [...], "macros": [...], "methods": [...] }
```

- `class_name` and `rel_path` are always present; every other field is `omitempty` (absent when
  the datagrid has none of that kind).
- `decorate` is the decorator class from a `decorate { X }` block body, or `"(block)"` when the
  body isn't a single constant; `scope` is `"(block)"` when a `scope do…end` block is present.
- `filters`/`columns` render their arguments in source order with whitespace collapsed; a
  trailing block literal is noted as ` (block)`, while a block-pass (`&:sym`) is folded into the
  argument list.
- `macros` is a catch-all for other class-level calls (e.g. `filter_per_page`, `column_actions`,
  `column_id selection: false`, `tool :clear, ...`).
- `methods` are [public instance methods](#method-visibility) plus class methods
  (`def self.foo`, or a def inside a `class << self` block), which are collected regardless of
  visibility.
- The reader targets the `datagrid` gem DSL but degrades gracefully: a custom grid or a different
  grid library in `app/datagrids/` still resolves (the `_datagrid` suffix is tried first, then the
  name as given) and reports `parent_class`/`concerns`/`methods`/`macros`, but the dedicated
  `filters`/`columns`/`decorate`/`scope` fields stay empty because those calls don't use the
  `datagrid`-gem DSL. Only the datagrid's own file is parsed -- declarations inherited from a
  superclass are not resolved; `parent_class` names it.
- `locations` is only there with `--locations`, see [Declaration locations](#declaration-locations).

### `helpers`

List mode:

```json
{ "helpers": ["admin/reports", "application", "users"] }
```

Detail mode returns the full helper object directly under `data`:

```json
{ "class_name": "UsersHelper", "kind": "module", "rel_path": "app/helpers/users_helper.rb", "concerns": [...], "constants": [...], "methods": [...] }
```

- `class_name`, `rel_path`, and `kind` are always present; every other field is `omitempty`.
- `kind` is `"class"` or `"module"`; helpers are almost always modules, with no `parent_class`.
- `constants` entries are `NAME = value`, with the value's whitespace collapsed.
- `methods` entries are full signatures (`user_badge(user, size = DEFAULT_AVATAR_SIZE)`), not bare
  names -- unlike every other reader. A helper is an API surface consumed from views, so its
  parameters are the useful part; a multi-line parameter list is collapsed onto one line, and a
  no-parameter method (`current_user_name`) has no trailing `()`. Methods are [public instance methods](#method-visibility) plus class methods (`def self.foo`, or a def inside a `class << self` block), which are collected regardless of visibility.
- Helper files follow the `_helper.rb` naming convention without exception, so the suffix is tried
  first and the raw filename falls back. Only the helper's own file is parsed.
- `locations` is only there with `--locations`, see [Declaration locations](#declaration-locations).

### `decorators`

List mode:

```json
{ "decorators": ["admin/report", "concerns/formatting", "user"] }
```

Detail mode returns the full decorator object directly under `data`:

```json
{ "class_name": "UserDecorator", "kind": "class", "parent_class": "ApplicationDecorator", "rel_path": "app/decorators/user_decorator.rb", "concerns": [...], "constants": [...], "macros": [...], "methods": [...] }
```

- `class_name`, `rel_path`, and `kind` are always present; every other field is `omitempty`.
- `kind` is `"class"` or `"module"`; a module-style decorator (e.g. a file under
  `app/decorators/concerns`) has `kind: "module"` and no `parent_class`.
- `constants` entries are `NAME = value`, with the value's whitespace collapsed.
- `macros` is a catch-all for class-level calls (e.g. `delegate_all`, `decorates_association`),
  modeled the way `datagrids` models its own DSL rather than as dedicated fields, since
  `delegate_all` alone appears in nearly every Draper decorator and carries little signal as a
  named field.
- `methods` entries are full signatures (`formatted_created_at(format: :short)`), not bare names
  -- like `helpers`, not the other readers. A multi-line parameter list is collapsed onto one
  line, and a no-parameter method has no trailing `()`. Methods are [public instance methods](#method-visibility) plus class methods (`def self.foo`, or a def inside a `class << self` block), which are collected regardless of visibility.
- The reader targets the Draper gem convention (`delegate_all` on an
  `ApplicationDecorator`/`Draper::Decorator` subclass) but degrades gracefully: a custom decorator
  implementation still resolves (the `_decorator` suffix is tried first, then the name as given)
  and reports `parent_class`/`concerns`/`methods`/`macros`. `app/decorators/concerns` is listed
  like any other decorator file rather than skipped -- nothing owns that directory the way
  `app/controllers/concerns` is owned by the `concerns` command. Only the decorator's own file is
  parsed -- declarations inherited from a superclass are not resolved; `parent_class` names it.
- `locations` is only there with `--locations`, see [Declaration locations](#declaration-locations).

### `formers`

List mode:

```json
{ "formers": ["admin/report", "concerns/validatable", "session", "user"] }
```

Detail mode returns the full former object directly under `data`:

```json
{ "class_name": "UserFormer", "kind": "class", "rel_path": "app/formers/user_former.rb", "concerns": [...], "constants": [...], "attributes": [...], "validations": [...], "macros": [...], "methods": [...] }
```

- `class_name`, `rel_path`, and `kind` are always present; every other field is `omitempty`.
- `kind` is `"class"` or `"module"`; a module-style former (e.g. a file under
  `app/formers/concerns`) has `kind: "module"` and no `parent_class`.
- `constants` entries are `NAME = value`, with the value's whitespace collapsed.
- `attributes` entries are `attr_accessor`/`attr_reader`/`attr_writer` calls rendered whole (e.g.
  `attr_accessor :name, :email`), broken out of the macros catch-all since they're a dominant
  signal in a former.
- `validations` entries are `validate`/`validates`/`validates_*` calls, also broken out of macros
  for the same reason. A `with_options do ... end` block wrapping validations is expanded inline:
  the `with_options` call itself becomes one entry, immediately followed by each nested validation
  call as its own entry -- the nesting is visible in human output as a deeper indent, but flattened
  to a plain list here like every other entries field. A `with_options` block holding no
  validations is reported under `macros` instead, with its normal call rendering.
- `macros` is a catch-all for every other class-level call (e.g. `delegate`, `store_accessor`, and
  any app-specific macro), the same modeling `decorators` and `datagrids` use for their own DSLs.
- `methods` entries are full signatures (`apply(current_user)`), not bare names -- like `helpers`
  and `decorators`. A multi-line parameter list is collapsed onto one line, and a no-parameter
  method has no trailing `()`. Methods are [public instance methods](#method-visibility) plus class methods (`def self.foo`, or a def inside a `class << self` block), which are collected
  regardless of visibility.
- Former files follow two filename conventions across real apps -- `_former.rb` and `_form.rb` --
  plus a handful of bare-named files (mostly under `app/formers/concerns`), so both suffixes are
  tried, in that order, before the name as given. `app/formers/concerns` is listed like any other
  former file rather than skipped -- nothing owns that directory the way `app/controllers/concerns`
  is owned by the `concerns` command. Only the former's own file is parsed -- declarations
  inherited from a superclass are not resolved; `parent_class` names it.
- `locations` is only there with `--locations`, see [Declaration locations](#declaration-locations).

### `presenters`

List mode:

```json
{ "presenters": ["user", "users/work/overall"] }
```

Detail mode returns the full presenter object directly under `data`:

```json
{ "class_name": "UserPresenter", "kind": "class", "parent_class": "BasePresenter", "rel_path": "app/presenters/user_presenter.rb", "concerns": [...], "constants": [...], "attributes": [...], "macros": [...], "methods": [...] }
```

- `class_name`, `rel_path`, and `kind` are always present; every other field is `omitempty`.
- `kind` is `"class"` or `"module"`; a module-style presenter (e.g. a file under
  `app/presenters/concerns`) has `kind: "module"` and no `parent_class`.
- `constants` entries are `NAME = value`, with the value's whitespace collapsed.
- `attributes` entries are `attr_accessor`/`attr_reader`/`attr_writer` calls rendered whole (e.g.
  `attr_reader :user, :view_context, :current_admin`), broken out of the macros catch-all -- a
  presenter's `attr_reader` line says what it wraps, which is the thing you actually want when you
  open one.
- `macros` is a catch-all for every other class-level call (e.g. `delegate`, and any app-specific
  macro), the same modeling `decorators` and `formers` use for their own DSLs.
- `methods` entries are full signatures (`formatted_created_at(format: :short)`), not bare names --
  like `helpers`, `decorators`, and `formers`. A multi-line parameter list is collapsed onto one
  line, and a no-parameter method has no trailing `()`. Methods are [public instance methods](#method-visibility) plus class methods (`def self.foo`, or a def inside a `class << self` block), which are collected regardless of visibility.
- `app/presenters/concerns` is listed like any other presenter file rather than skipped --
  nothing owns that directory the way `app/controllers/concerns` is owned by the `concerns`
  command. Only the presenter's own file is parsed -- declarations inherited from a superclass
  are not resolved; `parent_class` names it.
- `locations` is only there with `--locations`, see [Declaration locations](#declaration-locations).

### `validators`

List mode:

```json
{ "validators": ["admin/access", "concerns/rule_helpers", "email_format", "record_state"] }
```

Detail mode returns the full validator object directly under `data`:

```json
{ "class_name": "EmailFormatValidator", "kind": "class", "parent_class": "ActiveModel::EachValidator", "rel_path": "app/validators/email_format_validator.rb", "concerns": [...], "constants": [...], "macros": [...], "methods": [...] }
```

- `class_name`, `rel_path`, and `kind` are always present; every other field is `omitempty`.
- `kind` is `"class"` or `"module"`; a module-style validator (e.g. a file under
  `app/validators/concerns`) has `kind: "module"` and no `parent_class`.
- `constants` entries are `NAME = value`, with the value's whitespace collapsed -- this is
  usually where a validator's actual rule lives, a format regexp or an allowed-value list.
- There is no dedicated `attributes` field like `presenters`: `attr_accessor`/`attr_reader`/
  `attr_writer` calls fall through to `macros` along with `validates` and everything else, since
  attribute readers are rare in real validators and don't carry the same signal a presenter's do.
- `macros` is a catch-all for every class-level call (e.g. `validates`, `validate`, `delegate`,
  and any app-specific macro), the same modeling `decorators`, `formers`, and `presenters` use for
  their own DSLs.
- `methods` entries are full signatures (`validate_each(record, attribute, value)`), not bare
  names -- like `helpers`, `decorators`, `formers`, and `presenters`. For a validator the
  signature is what tells an `ActiveModel::EachValidator` (`validate_each`) apart from an
  `ActiveModel::Validator` (`validate`) at a glance. A multi-line parameter list is collapsed onto
  one line, and a no-parameter method has no trailing `()`. Methods are [public instance methods](#method-visibility) plus class methods (`def self.foo`, or a def inside a `class << self` block), which are collected regardless of visibility.
- `app/validators/concerns` is listed like any other validator file rather than skipped --
  nothing owns that directory the way `app/controllers/concerns` is owned by the `concerns`
  command. Only the validator's own file is parsed -- declarations inherited from a superclass
  are not resolved; `parent_class` names it.
- Validators are not wired into `related`: validator files are named after the rule they enforce
  (`phone_validator`, `email_format_validator`), not after the model they run against, so there
  is no name-based link worth drawing.
- `locations` is only there with `--locations`, see [Declaration locations](#declaration-locations).

### `skeleton`

Always an array under `files`, regardless of how many inputs resolved — this is the shape this
contract exists to fix (previously a bare object for one file, an array for many):

```json
{ "files": [ { "path": "/abs/path/app/models/user.rb", "rel_path": "app/models/user.rb", "classes": [...], "modules": [...], "constants": [...], "calls": [...], "methods": [...], "parse_errors": [...] } ] }
```

Every field but `path` is `omitempty`. `parse_errors` (strings) is present only when Prism
reported syntax errors for that file; the rest of the summary is best-effort in that case. The
envelope's [`warnings`](#warnings) list the same errors for all files, with their lines. Nothing is written to stderr.

Each `methods` entry carries `singleton: true` when it is a class method -- `def self.foo`, or a
def inside a `class << self` block -- rather than an instance method; the field is omitted for an
instance method. A def, call, or const nested inside an `if`/`unless`/`begin` is not seen -- a
known, deliberate gap, not a bug.

Each method's `visibility` follows the [method visibility rules](#method-visibility). Inline definitions such as `private def foo` appear only in `methods`, with the line range of the `def` and no body. Named calls such as `private :foo` remain in `calls`.

A bare `private` or `protected` does not affect `def self.foo`, which starts public. Inside `class << self`, ordinary definitions follow that block's visibility switches. `private_class_method` and `public_class_method` apply to inline class method definitions or to earlier class methods named in the call, including those defined inside `class << self`.

Inside `class << self`, `skeleton` matches named calls such as `private :build` only to methods defined earlier in the same block. It misses visibility changes to methods defined with `def self.build` outside the block or in an earlier `class << self` block.

### `version`

```json
{ "version": "0.3.0", "commit": "abc1234", "build_date": "2026-07-25T00:00:00Z" }
```

Not covered by a golden file: all three fields are build-time metadata.
