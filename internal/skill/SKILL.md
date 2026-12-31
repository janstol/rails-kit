---
name: rails-kit
description: Use rails-kit CLI to explore Rails codebase -- project metadata, schema, routes, models, controllers, mailers, jobs, services, datagrids, helpers, decorators, formers, presenters, validators, concerns, skeletons, fixtures, locales, and related files. Use before reading large files.
allowed-tools: Bash(rails-kit *)
model: haiku
---

`rails-kit` is a compiled Go binary for inspecting a Rails codebase without reading large files. Most commands parse project files directly without loading Rails. `about` is static by default and can opt into runtime inspection. The default `routes` mode boots Rails through Bundler, while `routes --static` provides a fast, pure-Go approximation (only its `--check` option boots Rails). The `skeleton` command uses an embedded in-process Prism parser (pure-Go WASM) without loading the Rails application or requiring Ruby to be installed. The binary is installed globally and should be invoked as `rails-kit`, not `bin/rails-kit`. It auto-detects the Rails root by walking up from the current directory. Use these commands before reaching for `cat`, `grep`, or `Read` on schema/routes/locales/fixtures or large Ruby files.

**Not-found errors:** a lookup by name that matches nothing ends with `did you mean 'x'?` when close names exist (a typo, the name in another namespace, or a locale scope without its `en.` prefix). Rerun with the suggested name; the hint means the exact name didn't match, not that the thing is missing from the project.

**`--json` flag:** All data commands (`doctor`, `about`, `schema`, `routes`, `related`, `model`, `context`, `skeleton`, `fixtures`, `locales`, `gem`, `concerns`, `controllers`, `mailers`, `jobs`, `services`, `datagrids`, `helpers`, `decorators`, `formers`, `presenters`, `validators`) accept `--json` for machine-readable output, useful for piping or structured processing. When you only read the output, use plain text, which is usually the shortest. When you need JSON, use `--json --compact`, which prints the same JSON on one line. Every invocation wraps its payload in an envelope: `{ "schema_version": 1, "command": "...", "data": {...} }` on success, or `{ "schema_version": 1, "command": "...", "error": { "code": "...", "message": "..." } }` on stderr with exit code 1 on failure. `data` is always a JSON object — arrays live under a named key — and its shape depends only on list-vs-detail mode, never on result count. When the result may be incomplete, the envelope also has `warnings: [{ code, message, location?: { path, start_line } }]` with the code `syntax_error`, `unsupported_route`, `unsupported_schema` or `unreadable_output` (skipped lines from `rails routes`, without a location); read those places in the source file before relying on something being absent. `data` shapes by command:
- `doctor` → `{ root, ok, checks: [{ key, status, path, selected_path?, detail? }], models? }` — `models` only with `--models`: `{ selected, checked, skipped, unresolved, declarations, findings: [{ severity, code, model?, location?, declaration?, table?, column?, schema_path?, message }] }`
- `about` → `{ application?, root, environment, source, versions, database, warnings? }`
- `schema` → `{ tables: [{ name, definition? }] }` — `definition` (raw DDL text) is present only when tables were named as arguments. With `--references`: `{ tables: [{ name, references: [{ direction, from_table, from_columns, to_table, to_columns, inferred, name?, on_delete? }] }] }`. With `--diff`: `{ base: { revision, commit }, added: [{ name, columns }], dropped: [{ name, columns }], changed: [{ name, added_columns, dropped_columns, changed_columns: [{ name, changes: [{ attribute, from, to }] }], changed_options, added_definitions: [{ kind, definition }], dropped_definitions }] }`
- `routes` → `{ routes: [{ prefix, verb, uri_pattern, controller_action, location? }] }` — `location: { path, start_line, end_line }` only with `--static --locations`; with `--static --check` → `{ matching, only_in_rails: [route], only_in_static: [route], target_differences: [{ verb, uri_pattern, static, rails }], helper_differences: [{ uri_pattern, static: [], rails: [] }], framework_routes: [route] }`; with `--static --shadowed` → `{ checked, shadowed: [{ definite, verb, earlier: route, later: route, reasons: [] }] }`, both routes with `location`
- `related` → `{ model, plural, categories: [{ label, match, inferred, files }] }` — `inferred` is false only for the model file itself, the others are matched by name
- `model` → `{ class_name, parent_class?, rel_path, table_name?, table_name_dynamic?, concerns, associations, association_details, validations, scopes, callbacks, enums, delegates, methods?, locations?, inherited?, unresolved? }`; with `--referenced-by` instead `{ class_name, rel_path, referenced_by: [...], unresolved_associations: [...] }`, whose entries are `{ model, certainty, reason?, included_by?, kind, name, location, options, dynamic_options?, unknown_options? }` — `table_name_dynamic: true` means the model sets a table name that can't be read without running Ruby; `association_details` matches `associations` by index and holds `{ kind, name, location, options, dynamic_options?, unknown_options? }`: `options` has literal values such as `foreign_key` or `optional: false`, `dynamic_options` names those given with a computed value, and `unknown_options: true` means that `**opts` or similar can add or override any; `methods` and `locations` only with `--locations`; each array in `locations` matches the list of the same name by index and holds `{ path, start_line, end_line }`; `inherited` and `unresolved` only with `--inherited`: `inherited` entries have the fields of a model plus `kind` (`parent` or `concern`) and `included_by?`, `unresolved` entries are `{ kind, name, referenced_by, reason }`
- `context` → `{ name, input?: { kind, target, model_inferred }, model?, schema?: { table, source, inferred, other_candidates, definition }, routes?: { controller, inferred, routes }, related?: { categories: [{ label, match, inferred, files }] }, unavailable: [{ section, reason, candidates? }] }`
- `skeleton` → `{ files: [{ path, rel_path, classes, modules, constants, calls, methods, parse_errors? }] }` — always an array, even for one file
- `fixtures` (no args) → `{ files: [...] }`; with name → `{ file, entries }`
- `locales` (no args) → `{ scopes: [...] }`; with scope → `{ scope, value }`; with `--missing`/`--against` → `{ locale, against, missing, type_mismatches, placeholders: [{ path, missing, unexpected }] }`
- `gem` (no args) → `{ gems: [{ name, version }] }`; with name → `{ name, version, source, source_url, revision?, branch?, tag?, ref?, dependencies? }`; with name and `--why` → `{ name, version?, direct, paths: [[{ name, constraint? }]], other_paths }`
- `concerns` (no args) → `{ model_concerns, controller_concerns }`; with name → `{ name, path, type, methods, class_methods, has_included_block, has_class_methods_block, locations? }`
- `controllers` (no args) → `{ controllers: [...] }`; with name → `{ class_name, parent_class?, rel_path, filters?, rescue_from?, helper_methods?, layout?, respond_to?, strong_params?, actions?, locations? }`
- `mailers` (no args) → `{ mailers: [...] }`; with name → `{ class_name, parent_class?, rel_path, concerns?, default?, layout?, attachments?, methods?, locations? }`
- `jobs` (no args) → `{ jobs: [...] }`; with name → `{ class_name, parent_class?, rel_path, concerns?, queue?, retry_on?, discard_on?, methods?, locations? }`
- `services` (no args) → `{ services: [...] }`; with name → `{ class_name, kind, parent_class?, rel_path, concerns?, constants?, methods?, locations? }`
- `datagrids` (no args) → `{ datagrids: [...] }`; with name → `{ class_name, parent_class?, rel_path, concerns?, decorate?, scope?, filters?, columns?, macros?, methods?, locations? }`
- `helpers` (no args) → `{ helpers: [...] }`; with name → `{ class_name, kind, parent_class?, rel_path, concerns?, constants?, methods?, locations? }` -- `methods` entries are full signatures (`user_avatar(user)`), not bare names
- `decorators` (no args) → `{ decorators: [...] }`; with name → `{ class_name, kind, parent_class?, rel_path, concerns?, constants?, macros?, methods?, locations? }` -- `methods` entries are full signatures like `helpers`
- `formers` (no args) → `{ formers: [...] }`; with name → `{ class_name, kind, parent_class?, rel_path, concerns?, constants?, attributes?, validations?, macros?, methods?, locations? }` -- `methods` entries are full signatures like `helpers`/`decorators`; a `with_options` block wrapping validations is flattened into `validations` as consecutive entries
- `presenters` (no args) → `{ presenters: [...] }`; with name → `{ class_name, kind, parent_class?, rel_path, concerns?, constants?, attributes?, macros?, methods?, locations? }` -- `methods` entries are full signatures like `helpers`/`decorators`/`formers`
- `validators` (no args) → `{ validators: [...] }`; with name → `{ class_name, kind, parent_class?, rel_path, concerns?, constants?, macros?, methods?, locations? }` -- `methods` entries are full signatures like `helpers`/`decorators`/`formers`/`presenters`; no separate `attributes` field, `attr_reader`/`attr_accessor`/`attr_writer` fall through to `macros`

`concerns`, `controllers`, `mailers`, `jobs`, `services`, `datagrids`, `helpers`, `decorators`, `formers`, `presenters` and `validators` accept `--locations` with a name. Each entry then ends with its lines, such as `before_action :set_user (lines 5-6)`, so you can read just that part of the file. In JSON, `locations` has the same keys as the fields with declarations: arrays match the lists by index and hold `{ path, start_line, end_line }`, and `layout`, `queue`, `decorate` and `scope` have one such object.

Full contract, error codes, and stability policy: `docs/json.md` in the rails-kit repo.

## When to use these tools

| Need | Tool |
|------|------|
| Diagnose project paths and parser warnings offline | `rails-kit doctor` |
| Find `belongs_to` keys and `enum` columns that the schema doesn't have | `rails-kit doctor --models [model...]` |
| Summarize Rails, Ruby, dependency, environment, and database metadata | `rails-kit about` |
| Check what tables exist or inspect a table's columns | `rails-kit schema` |
| Find which tables reference a table, and which it references | `rails-kit schema users --references` |
| See which tables and columns changed on a branch or since a commit | `rails-kit schema --diff main` |
| Find a route URL or identify its routed controller action | `rails-kit routes` |
| Find all files related to a model before starting work | `rails-kit related` |
| Inspect test fixtures for a model | `rails-kit fixtures` |
| Look up a locale key or browse translation scopes | `rails-kit locales` |
| Find missing translations or differing placeholders between two locales | `rails-kit locales --missing cs --against en` |
| Explore a model, controller, action or service in one call | `rails-kit context` |
| Understand a model's associations, scopes, validations | `rails-kit model` |
| Find the associations of other models that point to a model | `rails-kit model user --referenced-by` |
| Audit every caller of an association/method before changing it (e.g. making belongs_to optional) | see "Auditing callers" (rg recipe + rails-kit related) |
| Inspect a large Ruby service/job/mailer/PORO without reading method bodies | `rails-kit skeleton` |
| Check gem versions or find where a gem comes from | `rails-kit gem` |
| Find out why a gem is in the lockfile and which direct dependencies bring it in | `rails-kit gem nokogiri --why` |
| List or inspect model/controller concerns | `rails-kit concerns` |
| Inspect a controller's filters, rescue_from, helpers, layout, strong params, actions | `rails-kit controllers` |
| Inspect a mailer's defaults, layout, attachments, and action methods | `rails-kit mailers` |
| Inspect an ActiveJob's queue, retry_on/discard_on handlers, concerns, and methods | `rails-kit jobs` |
| Inspect a service's parent class, concerns, constants, and methods | `rails-kit services` |
| Inspect a datagrid's filters, columns, scope, decorator, and methods | `rails-kit datagrids` |
| Inspect a view helper's methods and their signatures | `rails-kit helpers` |
| Inspect a decorator's parent class, concerns, macros, and method signatures | `rails-kit decorators` |
| Inspect a form object's attributes, validations, macros, and method signatures | `rails-kit formers` |
| Inspect a presenter's parent class, concerns, attributes, macros, and method signatures | `rails-kit presenters` |
| Inspect a validator's parent class, concerns, constants, macros, and method signatures | `rails-kit validators` |

---

## rails-kit doctor

Run `rails-kit doctor` to diagnose configured paths, schema fallback and static route or schema warnings without booting Rails. Missing defaults and recoverable warnings are nonblocking. Use `rails-kit doctor --json` to see each check. On `check_failed` the report stays on stdout and the command exits 1. Invalid roots or configuration prevent a report.

Run `rails-kit doctor --models` after changing associations, enums or migrations, or `rails-kit doctor --models Order` for one model. It compares `belongs_to` keys and `enum` columns with the schema. Only `error` findings fail the command. A `warning` needs a look at the model, and `unresolved` means that nothing was checked, not that the declaration is right.

## rails-kit about

Summarize project metadata without booting Rails:

```bash
rails-kit about
rails-kit about --json
rails-kit about --runtime
```

The default static mode does not evaluate ERB or application code and returns a partial report with warnings when optional metadata is unavailable. Use `--runtime` only when active values are required; it boots Rails through a bounded `bundle exec rails runner` call and gracefully retains the static report if booting fails.

---

## rails-kit schema

Extract table definitions from `db/schema.rb` or `db/structure.sql`. Both formats are supported and auto-detected. Projects using `config.active_record.schema_format = :sql` have `structure.sql` (PostgreSQL DDL) instead of `schema.rb` — rails-kit handles both transparently.

```bash
rails-kit schema                    # list all table names
rails-kit schema users              # show users table columns, indexes, foreign keys
rails-kit schema users orders       # show multiple tables
rails-kit schema audit.users        # qualify a table name that exists in several PostgreSQL schemas
rails-kit schema users --references # foreign keys from and to users, with columns
rails-kit schema --diff main        # tables, columns, indexes, keys and constraints changed since a Git revision
rails-kit schema users --diff HEAD~5
```

`--references` marks relationships as inferred if only a column name such as `user_id` suggests them and no constraint is declared. Associations with other column names are not found, so check the models too.

`--diff` compares the revision with the working tree, including uncommitted edits, without touching the checkout. `main` is the tip of `main`; for the changes of a branch only, pass `"$(git merge-base main HEAD)"`. Enums, views, functions, triggers and sequences are not compared. For `structure.sql`, only PostgreSQL is supported.

Use this before reading a model file when you need to know column names and types.

---

## rails-kit routes

The default command runs `bundle exec rails routes` and caches output separately for each Rails environment in `tmp/routes_cache_v1_<digest>.json`. The first nonempty value of `RAILS_ENV` or `RACK_ENV` selects the environment, defaulting to `development`. Changes to `config/routes.rb`, Ruby files under `config/routes/`, or `Gemfile.lock` invalidate cached routes. Use `--refresh` to regenerate the current environment after changing other app-specific settings. Use `--no-cache` to skip both reads and writes. Use `--static` for fast offline parsing without booting Rails.

```bash
rails-kit routes                    # all routes
rails-kit routes users              # routes matching "users"
rails-kit routes products orders    # routes matching either term
rails-kit routes --static           # parse config/routes.rb directly, no Rails boot
rails-kit routes users --static --locations   # also show the file and line that declares each route
rails-kit routes --static --check   # compare with Rails (boots Rails), exit 1 on differences
rails-kit routes --static --shadowed   # routes never reached because of an earlier one, exit 1 if certain
```

Use this to find path helpers, verify controller actions exist, or check what HTTP methods are available. Use `--static --locations` before editing a route, since it can be declared in a drawn file or a concern.

`--static --check` lists the routes, targets and helper names that differ between the static result and Rails. Use it once to see whether `--static` can be trusted in this app. It is the only `--static` mode that boots Rails and runs `bundle exec rails routes`, so it fails if the app cannot boot. Routes that Rails adds itself, such as Active Storage, are not differences. Route order, constraints, defaults and routes inside engines are not compared.

`--static --shadowed` lists routes that an earlier route hides, such as `GET /users/new` after `GET /users/:id`, with both locations. Use it after adding a route or when a request reaches the wrong action. It compares routes in the order in which Rails registers them. Do not judge this from the order of the table, which lists a resource's own routes before those in its block, although Rails registers them after. `Possibly hidden` entries name what is uncertain: `condition`, `mount`, `constraint`, `partial` (only some optional forms of the path) or `unsupported_option`.

Without `--check`, `--static` skips `bundle exec rails routes` entirely and parses `config/routes.rb` in pure Go. Use it when Rails won't boot, or when a fast approximate answer beats a slow exact one. It understands `resources`/`resource`, standard or parenthesized `namespace` blocks with a symbol or string name and literal `path:`/`as:`/`module:`/`controller:` options, single-line static scopes with positional or `path:`/`module:`/`as:`/`controller:` context, single-line static `controller` blocks, `root` with `as:`, `via:`, redirects or `controller:`/`action:`, recursively drawn files under `config/routes`, static block-defined route concerns, single-declaration inline namespace/member/collection blocks, single-line or comma-continued verb routes and `match` routes with static `via:` methods, literal string redirects with an optional numeric `status:`, and static constant or constant-qualified zero-argument receiver mounts using hash-rocket or `at:` syntax, including nesting, `member`/`collection` blocks, inferred or explicit controller actions and helper names, resource `path`/`controller`/`as`/`param`/`concerns`/`module` options, `resources`/`resource` blocks with `do` or braces, and scalar, array, `%i[...]`, or `%w[...]` action filters. As in Rails, a verb route without `as:` is named after its path and not its action (`post "/login", to: "sessions#create"` is `login`), and a helper name appears only on the first route that has it, so a blank prefix does not mean that the path has no helper. Uncountable resources have `_index` in the collection name (`resources :news` gives `news_index` and `news`). Singular names follow the `plurals` in `.rails-kit.yml` and then the default inflections of Rails. Multiple `match` methods use Rails inspector-style verbs such as `GET|POST`; `via: :all` has an empty verb. Mount entries also have an empty verb and represent only the mount point; receiver mounts have no inferred helper, internal routes are not expanded, and a custom runtime `engine_name` may differ from the statically inferred helper. Conditions are not evaluated: routes of all `if`/`unless`/`case` branches are listed, although Rails has only those of one branch. Postfix-conditional mounts are included with warnings because their runtime conditions are not evaluated. Literal redirect endpoints use Rails inspector-style text such as `redirect(301, /new)`. Inline regex constraints on path parameters, in `constraints:` or directly as `id: /[0-9]+/`, also on `root`, use Rails inspector-style endpoint suffixes such as `{id: /[0-9]+/}`. Constant or computed values such as `id: UUID_REGEX` only produce a warning. Drawn files and concerns inherit their surrounding scope; invalid or cyclic expansions produce source-specific warnings. Custom runtime `draw_paths`, callable or parameterized concerns, concern option propagation, multiline or dynamic scopes or controller blocks, executable, nested, or multi-statement inline namespace/member/collection blocks, multiline mount declarations, dynamic `match` declarations, receiver calls with arguments, dynamic, callable, block, or option-hash redirects, and request-level, object, block, resource-level, or non-comma-continued multiline constraints are not modeled. The parser does not expand gem-drawn routes. Unsupported constraints retain their approximate routes and produce warnings. So do other or dynamic options of `resources`; with `shallow: true` or `path_names:`, the paths shown can be wrong.

---

## rails-kit related

List all files related to a model: model, controller, views, helper, decorator, presenter, job, mailer, former, service, datagrid, tests (model, controller, system, helper, job, mailer, service), specs (model, controller, request, system, helper, job, mailer, service), fixtures.

```bash
rails-kit related user
rails-kit related users                # plural (table) names fall back to the singular model
rails-kit related order
rails-kit related app/models/user.rb   # accepts file paths too
rails-kit related app/views/users/show.html.erb
rails-kit related app/services/user_export_service.rb
```

Run this first when starting work on a model to get a complete map of relevant files. Supported path inputs include model, controller, view, helper, decorator, presenter, job, mailer, former, service, datagrid, test (model, controller, system, helper, job, mailer, service), spec (model, controller, request, system, helper, job, mailer, service), and fixture paths; each path is resolved back to its owning model first. Matches stay in the exact namespace you asked for, so `rails-kit related user` will not include `admin/users_controller.rb`, `app/views/admin/users/...`, or `app/services/admin/...`.

---

## rails-kit fixtures

Compact summary of fixture entries.

```bash
rails-kit fixtures                  # list available fixture files
rails-kit fixtures users            # show all users fixtures (name: ..., email: ...)
rails-kit fixtures user             # singular form works too
```

Use this to find fixture names for tests or check what test data exists.

Note: ERB-derived scalar values, including multiline block scalars and list items, are replaced with `__ERB__`; Rails metadata entries like `_fixture` are hidden from the summary; and fixture files that rely on structural ERB fail with a clear error instead of a best-effort summary.

---

## rails-kit locales

Extract locale keys by scope from `config/locales/*.yml`. Deep-merges all locale files.

```bash
rails-kit locales                          # list all depth-2 scopes (en.views, en.time, ...)
rails-kit locales en.views.users           # show all keys under en.views.users
rails-kit locales en.activerecord.models   # show model name translations
rails-kit locales en.activerecord.attributes.user  # show User attribute labels
rails-kit locales en.time.formats          # show time format strings
rails-kit locales --missing cs --against en          # keys cs lacks and placeholders that differ
rails-kit locales --missing cs --against en --check  # same, but exit 1 if anything is found
```

A scope always starts with the locale. Keys in code are written without it (`t("views.users.title")`), so prepend it when looking one up: `rails-kit locales en.views.users.title`. Without the prefix the lookup fails with `'views' is not a locale ... did you mean 'en.views.users.title'?`; that means the prefix is missing, not the key, so rerun with the suggested scope.

Keys are sorted alphabetically (differs from YAML insertion order). Arrays and nested composite values are shown in YAML-like multiline output. Non-string YAML keys (numbers, booleans, `null`, dates) are addressed by their text form, so `locales en.status.404` works.

**Typical workflow when adding I18n keys:**
1. `rails-kit locales` -- see what scopes exist
2. `rails-kit locales en.views.users` -- check existing keys in the target scope
3. Add the new key in the correct place
4. `rails-kit locales --missing cs --against en` -- check that the other locale has it too, with the same placeholders

`--missing` reads only YAML files in the project. Translations that come from gems such as `rails-i18n` are not seen, so check before adding a key that a gem may already translate. It also does not check whether a language has all the plural forms it needs.

---

## rails-kit gem

Inspect gems from `Gemfile.lock` — versions and source information.

```bash
rails-kit gem                   # list all gems with versions
rails-kit gem rails             # show rails gem details (source, URL, dependencies)
rails-kit gem nokogiri          # show nokogiri details
rails-kit gem nokogiri --why    # show which direct dependencies bring nokogiri in
```

Use this to quickly check what version of a gem is locked, where it comes from (rubygems, git, or local path), and what its declared dependencies are. If the lockfile has merge conflict markers, the command fails with `parse_error`, and `about` leaves out the versions from it with a warning.

`--why` lists paths from direct dependencies to the gem, with the version constraint that each gem sets on the next. Use it before removing or upgrading a gem. It shows a shortest path from each direct dependency that leads to the gem and at least one path through each gem that requires it. If it says that more paths exist (`other_paths` in JSON), those are other routes through the same direct dependencies and requiring gems. It reads only the lockfile, so it can't tell Gemfile groups or `require: false`.

---

## rails-kit skeleton

Compact Ruby AST skeleton via Prism. It shows class/module nesting, superclass names, constants, includes, Rails macros, generic DSL calls, method signatures, and line numbers while omitting method bodies and comments.

```bash
rails-kit skeleton user
rails-kit skeleton users             # plural (table) names fall back to the singular model
rails-kit skeleton app/services/user_export_service.rb
rails-kit skeleton app/jobs/sync_user_job.rb
rails-kit skeleton user app/services/user_export_service.rb
rails-kit skeleton 'app/jobs/*.rb' --json
rails-kit skeleton app/services
rails-kit skeleton app --exclude 'app/generated/**' --exclude '**/*_generated.rb'
```

Use this before reading large non-model Ruby files such as services, jobs, mailers, decorators, POROs, and `lib/` files. `rails-kit model` is still the smaller Rails-specific summary for Active Record models.

Accepts multiple model names, Ruby paths, directories, and quoted glob patterns (a `**` segment matches any number of directories), processing all resolved files in one in-process batch. Directories are recursive; repeatable Rails-root-relative `--exclude` patterns support `**` and apply to directory discovery. Unmatched globs, empty directories, invalid inputs, and batches over 500 unique files fail before output. The Prism parser is embedded in the rails-kit binary through pure-Go WASM, so no Ruby installation is required. The default `routes` mode still requires Ruby, Bundler, and a bootable Rails application.

---

## rails-kit model

Compact structural summary of a model file -- associations, validations, scopes, callbacks, concerns, enums, and delegates. Parsing is static, AST-backed by Prism, no Rails boot.

```bash
rails-kit model user
rails-kit model users                # plural (table) names fall back to the singular model
rails-kit model order
rails-kit model product
rails-kit model app/models/user.rb   # file path also accepted
rails-kit model user --locations     # add line numbers and list methods
rails-kit model user --inherited     # add parent classes and included concerns
rails-kit model user --referenced-by # list associations of other models that point to this one
```

With `--locations`, each entry ends with its lines, such as `has_many :orders, dependent: destroy (lines 5-6)`, so you can read just that part of the file. It also lists public instance methods and all class methods with their signatures. Use `rails-kit skeleton` for private methods.

With `--inherited`, the model is followed by one block for each parent class and included concern in the project, with the declarations it adds and its file. Use it when an association, scope or callback is not in the model file itself. `(no declarations)` means that the source was read and has none. Entries under `Not followed`, such as a parent from a gem, were not read, so nothing is known about them. Declarations are not merged, and Rails runs a parent's callbacks before the model's own.

With `--referenced-by`, the output is a list of associations that point to the model, such as `Post: belongs_to :author, class_name: User (app/models/post.rb:2)`, instead of the summary. No note means that the class is declared, `inferred` that it follows from Rails conventions, and `ambiguous` that there are other possible targets. Entries under `Not resolved`, such as polymorphic ones, can point to the model or not, so check those that matter. Associations from gems, engines and methods are not found. It can't be combined with `--inherited` or `--locations`.

**Example output:**
```
User < ApplicationRecord (app/models/user.rb)
========================================

Concerns:
  Searchable
  Auditable

Associations:
  belongs_to :account
  belongs_to :role
  has_many :orders, dependent: destroy
  has_many :products, through: orders

Validations:
  validates :first_name, presence
  validates :email, format
  validate :email_not_banned (custom)

Scopes:
  active
  admins
  by_name(param)

Callbacks:
  before_validation :normalize_email
  after_save :sync_external_profile

Enums:
  role
  status

Delegates:
  delegate :name, to: :account
```

**Limitations:**
- Dynamically generated associations (e.g. via `concern` macros) are not shown
- Validations inside `with_options` blocks are captured but without the shared options context
- Lambda bodies are not shown for scopes, only the name and whether it takes args
- Does not list callers of associations/methods; see Auditing callers. `--referenced-by` lists only association declarations

---

## Auditing callers of an association or method

rails-kit does not trace callers, and no static tool can do it reliably in Ruby: without types, nothing can tell `order.account` from `invoice.account`, so method references are a guess. Use `rg` and expect to check the results by hand.

1. Run `rails-kit model user` to see the association and any `delegate ... to: :account`, then `rails-kit related user` for the files most likely to use it. `rails-kit model account --referenced-by` lists the associations of all models that point to the same class, also under other names.
2. Search from the Rails root (adjust the folders to the project). `rg` searches templates (`.erb`, `.haml`, `.jbuilder`) by default, so don't filter to `*.rb`:

```bash
rg -n '\.account\b' app lib test                                       # direct calls
rg -n '&:account\b' app lib test                                       # symbol procs: map(&:account)
rg -n '(includes|preload|eager_load|joins|left_joins)\(.*:account\b' app lib test  # eager loading, joins
rg -n '\baccount:' app lib test                                        # hash forms: includes(account: ...), where(account: x)
rg -n '(send|public_send|try)\(:account\b' app lib test                # dynamic calls
rg -n '\baccount_id\b' app lib test                                    # the foreign key
rg -n 'delegate .*to: :account\b' app lib                              # delegates, in this and other models
rg -n '\.account&\.' app lib test                                      # safe navigation already in place
```

3. A `delegate ... to: :account` without `allow_nil: true` raises `Module::DelegationError` when the association is nil. Also search for the methods it defines (`account_name` with `prefix: true`, or the bare names).
4. Callers using `&.` or `try` already handle nil; everything else needs a look.
5. Narrow the hits by receiver name (`user.account`, `@user.account`), but short names like `u`, `x` or block params need reading by hand. Never call the audit complete based on receiver names alone.
6. Same-named associations on other models (e.g. `Invoice#account`) show up in the results. Run `rails-kit model invoice` to confirm them, so they can be ruled out.

---

## rails-kit context

Start with a model name, a controller or service file, or a quoted `controller#action` target. The command combines the model summary, table definition, static routes and related files without booting Rails.

```bash
rails-kit context order
rails-kit context Admin::Order
rails-kit context app/controllers/admin/users_controller.rb
rails-kit context 'users#update' --only routes
rails-kit context app/services/users/create.rb
rails-kit context order --only schema,routes   # sections: model, schema, routes, related
```

A controller file selects all routes for that controller. An action selects every matching verb and path and must appear in static routes or as a public method in that controller. A service file suggests a model from its name or enclosing resource. For example, `users/create.rb` suggests `User` and keeps all its conventional routes.

Check inferred matches before relying on them. If models tie, the affected sections list the alternatives and direct routes remain available. In JSON, `input` appears only for controller, action and service lookups. Its `model_inferred` flag indicates a unique model match.

Unavailable sections alone leave the exit status at 0. Use `--strict` to exit 1 on parsing warnings while keeping the report. Warnings from routes read only to validate an action are excluded.


---

## rails-kit concerns

List or inspect Rails concerns from `app/models/concerns/` and `app/controllers/concerns/`.

```bash
rails-kit concerns                      # list all concerns grouped by type
rails-kit concerns searchable           # show Searchable concern details
rails-kit concerns model/searchable     # qualify type to disambiguate
rails-kit concerns controller/authenticatable
rails-kit concerns model/searchable --locations
```

Use this to understand what reusable modules are available in the project before adding new behaviour to a model or controller.

---

## rails-kit controllers

Summarizes a controller's filters (`before_action`/`after_action`/`around_action` and their `skip_*` variants, with `only:`/`except:`/`if:`/`unless:`), `rescue_from` handlers, helper methods, `layout`, class-level `respond_to`, strong params (`params.require(...).permit(...)`), and public action methods.

```bash
rails-kit controllers
rails-kit controllers users
rails-kit controllers admin/reports
rails-kit controllers Admin::ReportsController --json
rails-kit controllers users --locations
```

Parsing is static, AST-backed by Prism, single-file only: a controller's own declarations are shown, not ones inherited from `ApplicationController` or any other superclass -- `parent_class` says where to look next.

---

## rails-kit mailers

Summarizes a mailer's `default` headers, `layout`, included concerns, attachments (regular and inline, collected from inside action methods regardless of visibility), and public action methods.

```bash
rails-kit mailers
rails-kit mailers user
rails-kit mailers admin/notification
rails-kit mailers Admin::NotificationMailer --json
rails-kit mailers user --locations
```

Parsing is static, AST-backed by Prism, single-file only: a mailer's own declarations are shown, not ones inherited from `ApplicationMailer` or any other superclass -- `parent_class` says where to look next.

---

## rails-kit jobs

Summarizes an ActiveJob's `queue_as`, `retry_on`/`discard_on` handlers (exception classes plus `wait`/`attempts`/`wait_jitter`/`queue`/`priority` options, in a fixed order), included concerns, and public methods -- `perform` is a public method like any other and surfaces in the methods list, not a dedicated section.

```bash
rails-kit jobs
rails-kit jobs sync_user
rails-kit jobs admin/export
rails-kit jobs Admin::ExportJob --json
rails-kit jobs sync_user --locations
```

Parsing is static, AST-backed by Prism, single-file only: a job's own declarations are shown, not ones inherited from `ApplicationJob` or any other superclass -- `parent_class` says where to look next.

---

## rails-kit services

Summarizes a service's parent class (if any), included concerns, class-level constants, and methods. Services have no universal naming convention (no `_controller`/`_job` suffix) and no conventional macros, so this reader is thinner than the others: it strips no suffix from file names and matches the name as given. Both public instance methods (`def call`) and singleton class methods (`def self.call` -- the common `Service.call` pattern) are collected; a service defined as a module is reported with `kind: "module"` and no `parent_class`.

```bash
rails-kit services
rails-kit services user_export_service
rails-kit services admin/billing_service
rails-kit services Admin::BillingService --json
rails-kit services user_export_service --locations
```

Parsing is static, AST-backed by Prism, single-file only: a service's own declarations are shown, not ones inherited from a superclass -- `parent_class` says where to look next.

---

## rails-kit datagrids

Summarizes a datagrid's parent class, included concerns, decorator (`decorate { X }`), scope (`scope do…end`, noted as `(block)`), `filter` calls, `column` calls, other class-level DSL calls (surfaces as macros), and methods (public instance methods plus singleton `def self.x` class methods). The reader targets the `datagrid` gem DSL (`filter`/`column`/`scope`/`decorate` on a `BaseDatagrid` subclass, files named `*_datagrid.rb`) but degrades gracefully: a custom grid implementation or a different grid library in `app/datagrids/` still resolves (the `_datagrid` suffix is tried first, then the name as given) and reports a useful summary -- parent class, concerns, methods, and the class-level calls it does make -- just without the datagrid-gem-specific `filters`/`columns`/`decorate`/`scope` structure.

```bash
rails-kit datagrids
rails-kit datagrids example
rails-kit datagrids admin/report
rails-kit datagrids Admin::ReportDatagrid --json
rails-kit datagrids example --locations
```

Parsing is static, AST-backed by Prism, single-file only: a datagrid's own declarations are shown, not ones inherited from a superclass -- `parent_class` says where to look next.

---

## rails-kit helpers

Summarizes a view helper's included concerns, class-level constants, and methods. Unlike the other readers, `methods` renders each entry as its full parameter signature (`user_badge(user, size = DEFAULT_AVATAR_SIZE)`), not just the method name -- a helper is an API surface consumed from views, so its parameters are the useful part. Both public instance methods and singleton class methods (`def self.x`) are collected. Helper files follow the `_helper.rb` naming convention without exception, so the suffix is tried first and the raw filename falls back.

```bash
rails-kit helpers
rails-kit helpers users
rails-kit helpers admin/reports
rails-kit helpers Admin::ReportsHelper --json
rails-kit helpers users --locations
```

Parsing is static, AST-backed by Prism, single-file only.

---

## rails-kit decorators

Summarizes a decorator's parent class, included concerns, class-level constants, other class-level DSL calls (surfaced as macros), and methods. Like `helpers`, each method renders as its full parameter signature, not just the name -- a decorator's parameters are the useful part. The reader targets the Draper gem convention (`delegate_all` on an `ApplicationDecorator`/`Draper::Decorator` subclass) but degrades gracefully: a custom decorator implementation still resolves (the `_decorator` suffix is tried first, then the name as given) and reports a useful summary -- parent class, concerns, methods, and the class-level calls it does make -- just without the Draper-specific accent. `app/decorators/concerns` is listed like any other decorator file rather than skipped.

```bash
rails-kit decorators
rails-kit decorators user
rails-kit decorators admin/report
rails-kit decorators Admin::ReportDecorator --json
rails-kit decorators user --locations
```

Parsing is static, AST-backed by Prism, single-file only: a decorator's own declarations are shown, not ones inherited from a superclass -- `parent_class` says where to look next.

---

## rails-kit formers

Summarizes a form object's included concerns, class-level constants, attributes, validations, other class-level DSL calls (surfaced as macros), and methods. Attributes (`attr_accessor`/`attr_reader`/`attr_writer`) and validations (`validate`/`validates`/`validates_*`) get their own sections rather than being folded into macros, since they're the dominant signal in a former. A `with_options do ... end` block wrapping validations is expanded inline under `Validations`: the `with_options` call becomes a group header, followed by each nested validation indented one level deeper. A `with_options` block holding no validations is reported under `Macros` instead. Like `helpers` and `decorators`, each method renders as its full parameter signature, not just the name. Former files follow two filename conventions across real apps -- `_former.rb` and `_form.rb` -- plus a handful of bare-named files (mostly under `app/formers/concerns`), so both suffixes are tried, in that order, before the name as given. `app/formers/concerns` is listed like any other former file rather than skipped.

```bash
rails-kit formers
rails-kit formers user
rails-kit formers admin/report
rails-kit formers Admin::ReportFormer --json
rails-kit formers user --locations
```

Parsing is static, AST-backed by Prism, single-file only: a former's own declarations are shown, not ones inherited from a superclass -- `parent_class` says where to look next.

---

## rails-kit presenters

Summarizes a presenter's parent class, included concerns, class-level constants, attributes, other class-level DSL calls (surfaced as macros), and methods. Attributes (`attr_accessor`/`attr_reader`/`attr_writer`) get their own section rather than being folded into macros -- a presenter's `attr_reader` line says what it wraps, which is the thing you actually want when you open one. `delegate` and anything else fall through to `Macros`. Like `helpers`, `decorators`, and `formers`, each method renders as its full parameter signature, not just the name. `app/presenters/concerns` is listed like any other presenter file rather than skipped.

```bash
rails-kit presenters
rails-kit presenters user
rails-kit presenters users/work/overall
rails-kit presenters Users::Work::OverallPresenter --json
rails-kit presenters user --locations
```

Parsing is static, AST-backed by Prism, single-file only: a presenter's own declarations are shown, not ones inherited from a superclass -- `parent_class` says where to look next.

---

## rails-kit validators

Summarizes a validator's parent class, included concerns, class-level constants, other class-level DSL calls (surfaced as macros), and methods. Three shapes exist in the wild, distinguished by the header line alone: an `ActiveModel::EachValidator` subclass overriding `validate_each`, an `ActiveModel::Validator` subclass overriding `validate`, and a plain class (or module) that includes `ActiveModel::Validations` and drives itself with `validates`. Like `helpers`, `decorators`, `formers`, and `presenters`, each method renders as its full parameter signature, not just the name -- for a validator that signature is what tells an `EachValidator` apart from a `Validator` at a glance. There is no separate Attributes section like `presenters`: `attr_reader`/`attr_accessor`/`attr_writer` fall through to `Macros` along with `validates` and everything else, since attribute readers are rare in real validators. Constants get their own section, and that's usually where the actual rule lives -- a format regexp or an allowed-value list. `app/validators/concerns` is listed like any other validator file rather than skipped. Validators are not wired into `related`: validator files are named after the rule they enforce (`phone_validator`, `email_format_validator`), not after the model they run against.

```bash
rails-kit validators
rails-kit validators email_format
rails-kit validators admin/access
rails-kit validators Admin::AccessValidator --json
rails-kit validators email_format --locations
```

Parsing is static, AST-backed by Prism, single-file only: a validator's own declarations are shown, not ones inherited from a superclass -- `parent_class` says where to look next.
