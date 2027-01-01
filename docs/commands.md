# Command Reference

Commands that need a Rails project auto-detect the root by walking up from the current directory. Override it with `--root /path/to/app`. Data commands support `--json`. Add `--compact` to print the [JSON on one line](json.md#compact-output).

## JSON output

With `--json`, stdout carries a report with `schema_version`, `command` and `data`. The shape of `data` depends on the command and mode, regardless of result count. Fatal errors leave stdout empty and write an error object to stderr. A completed check that fails keeps the report and writes a separate `check_failed` error to stderr. See the [JSON contract](json.md) for payloads and warning codes.

Use `--strict` with `model`, `context` or `routes --static` to keep partial results and exit 1 on parsing warnings. By default these warnings leave the exit status unchanged. In text mode, stderr lists the warnings followed by the reason for failure. With `--json`, a failed check lists warnings only in the stdout report.

## `capabilities`

```sh
rails-kit capabilities
rails-kit capabilities --json
```

List the installed CLI version, JSON schema version and runnable commands with their output modes. Both forms work outside a Rails project, ignore `--root`, skip configuration and never boot Rails. Neither accepts positional arguments.

Use the [JSON inventory](json.md#capabilities) for usage lines, aliases, flag descriptions, defaults, accepted values, positional counts, flag constraints, project requirements, Rails boot rules, exit behavior and file effects. For example, `routes --static` runs offline while `routes --static --check` boots Rails to compare results. The check requires `--static` and conflicts with both `--watch` and `--locations`. A difference leaves the report on stdout and exits 1. Both static modes bypass the route cache and may populate the shared Prism cache.

To inspect the installed rules for a particular flag without running the command, use `jq`.

```sh
rails-kit capabilities --json | jq '.data.commands[] | select(.path == "routes") | .flags[] | select(.name == "check")'
```

## `doctor`

```sh
rails-kit doctor
rails-kit doctor --root /path/to/app --json
rails-kit doctor --models
rails-kit doctor --models Order Admin::User
```

Check the Rails root, configured directories and lockfile, then inspect the selected schema and static routes, including drawn files. The command reads project files without booting Rails, running Bundler or updating the route cache. It does not scan every Ruby file or validate lockfile contents.

Missing defaults are optional and grouped into one count in text. Use `--json` to see each path. A schema fallback appears beside the requested path. Recoverable parser warnings include source locations and leave the exit status at 0.

A missing explicit path, wrong file type, access failure or fatal parse error makes the command exit 1. Read the report on stdout for all failed checks. An invalid root or unreadable or malformed configuration stops inspection before a report is available.

### Models and the schema

`--models` also compares model declarations with the columns in `schema.rb` or `structure.sql`. Without names it looks at every file in the models directory. Names work as for [`model`](#model), and an unknown or ambiguous one is an error. Names without `--models` are rejected.

```
Models: 41 checked, 12 skipped, 1 unresolved, 58 declarations compared with the schema
[error] missing_foreign_key  app/models/card.rb:27  Card belongs_to :owner
  cards has no column owner_id (db/schema.rb)
[warning] optional_not_null  app/models/ticket.rb:6  Ticket belongs_to :priority
  the association is optional, but tickets.priority_id is NOT NULL (db/schema.rb)
[unresolved] unresolved_table  app/models/visit.rb:1  Visit
  2 declaration(s) not checked: no matching table in the schema (tried visits)
```

It checks that:

- the key of each `belongs_to` exists, from `foreign_key` (also a list) or the name plus `_id`, and for a polymorphic one also the type column. A missing foreign key constraint is not a problem
- the column of each `enum` exists
- the key of a `belongs_to` with `optional: true` can be null

| Severity | Meaning | Exit status |
| --- | --- | --- |
| `error` | A key or type column is missing, and nothing in the project files suggests another table or attribute | 1 |
| `warning` | Likely but not certain: a missing `enum` column, an optional association with a `NOT NULL` key, or a missing column where the table could be another one. That is the case for namespaced classes, single-table inheritance, a table prefix, a table outside the `public` schema, and models that include a module from a gem. The message gives the reason | 0 |
| `unresolved` | Not checked, for example because of a computed option or name, a declaration in a condition or in `with_options`, a table that is not in the schema, another database, a parent class from a gem, a syntax error or a missing schema. It says nothing about whether the declaration is right | 0 |

Concerns, abstract classes and classes that are not Active Record models are skipped. Declarations in concerns, abstract classes, nested classes and ordinary methods are skipped. Those of a parent model are checked only with the parent itself. Declarations added by gems, such as `acts_as_tenant`, are not recognized. If the table is not found because of an irregular plural, add it to [`plurals`](configuration.md).

## `about`

```sh
rails-kit about
rails-kit about --json
rails-kit about --runtime
```

Static inspection reads application, lockfile, Ruby version-manager, literal database adapter, and schema metadata without evaluating ERB, credentials, initializers, or application code. Missing optional metadata produces warnings with a successful partial report. If `Gemfile.lock` has merge conflict markers, a warning says so and no versions are read from it.

`--runtime` runs a bounded `bundle exec rails runner` call to report active Rails, Ruby, RubyGems, Rack, Bundler, environment, and database adapter values. Boot noise is ignored. A boot failure retains the static report and adds a warning.

## `schema`

```sh
rails-kit schema
rails-kit schema users
rails-kit schema users posts
rails-kit schema users --json
rails-kit schema users --references
rails-kit schema --diff main
rails-kit schema users --diff HEAD~5
```

Supports both Ruby schema files and PostgreSQL `structure.sql` output. If the configured format is absent, rails-kit tries the alternate conventional format.

In `schema.rb`, `schema` and `context` recognize literal table names such as `'users'`, `"users"` and `:users`, including calls with parentheses or arguments on multiple lines. A join table uses its literal `table_name:` override or the two names in alphabetical order joined by an underscore. Computed and interpolated table names are skipped because rails-kit does not execute Ruby.

Table details preserve the original Ruby block, followed by external indexes and outgoing foreign keys. Use `--references` to see incoming keys too. Listing and detail can recover definitions from incomplete files. Both `--diff` and `--references` require valid syntax.

In `structure.sql`, a table name that exists in several PostgreSQL schemas is listed with its schema and must be requested that way, such as `rails-kit schema audit.users`. The short name alone fails and names the choices. Names that exist in only one schema are listed short and accepted in either form.

Unlogged tables in `structure.sql` are listed like other tables. Foreign tables are left out, as Rails leaves them out of `schema.rb`.

### Foreign keys from and to a table

`--references` lists the relationships of the named tables in both directions, instead of their definitions.

```text
users
  Outgoing:
    users(company_id) -> companies(id)  on_delete: nullify
  Self-references:
    users(manager_id) -> users(id)
  Incoming:
    comments(user_id) -> users(id)  on_delete: cascade
    posts(reviewer_id) -> users(id)  name: "fk_posts_reviewer"
    logins(user_id) -> users(id)  inferred from the column name, no declared constraint
```

The arrow points from the table that holds the foreign key to the table it references. A relationship between two named tables appears under both. Names that Rails generates, such as `fk_rails_03de2dc08c`, are only in the `--json` output.

- **Declared:** foreign key constraints in the schema file. `(?)` stands for columns that the file does not make clear. `schema.rb` leaves out a column with the default name, so rails-kit looks for it among the columns of the table. If the plural is irregular and it finds none, it prints a warning. Add the word to `plurals` in [`.rails-kit.yml`](configuration.md) then.
- **Inferred:** a column `user_id` without a constraint, if there is a table `users` with an `id` column of a matching type. The name must match in full, so `billing_user_id` does not point to `users`. Nothing is inferred if the table also has a `user_type` column (a polymorphic association), if several PostgreSQL schemas have a matching table and none of them is the schema of the column, or for partitions in `structure.sql`. Irregular plurals must be known here too.
- **What is missing:** associations without a constraint and without such a column name, because models are not read. In `structure.sql`, a partition does not show the constraints of its parent table.
- **Formats:** `schema.rb` of any database, and `structure.sql` from PostgreSQL. A MySQL or SQLite `structure.sql` is an error. Calls to `add_foreign_key` with computed names are skipped with a warning, and `t.foreign_key` and `t.references` are not read. Rails writes neither.

`--references` needs at least one table and cannot be combined with `--diff`.

### Comparing with a Git revision

`--diff` compares the schema file at a branch, tag or other commit with the one in the working tree, including uncommitted edits. Table names limit the comparison to these tables. The old version is read directly from Git, so the checkout and the index are not touched.

```text
Comparing db/schema.rb with main (1a2b3c4)

Changed tables:
  users
    + email    string, null: false
    - nickname string
    ~ status   default: 0 -> 1; null: true -> false
    + index    ["email"], name: "index_users_on_email", unique: true
```

- **Revision:** `main` means the tip of `main`, so changes made there after your branch started also show up, in reverse. For the changes of a branch only, use `--diff "$(git merge-base main HEAD)"`.
- **What is compared:** tables with their options and comments, columns with type, default, nullability and other options, and indexes, keys and constraints. Whitespace, code comments, the schema version and the order of tables, columns and options make no difference. A rename appears as a drop and an add, and a changed index, key or constraint too.
- **What is not compared:** enums, extensions, views and their indexes, functions, triggers, sequences, foreign tables, row-level security, replica identity, tablespaces, and in `structure.sql` comments on anything but tables and columns. If only these change, the result is "No schema changes".
- **Formats:** `schema.rb` of any database, and `structure.sql` from PostgreSQL. A MySQL or SQLite `structure.sql` is an error, and so is a revision that has the other format.

The exit status is 0 with and without differences. In a shallow clone, such as in many CI jobs, older revisions can be missing. Calls in `schema.rb` with computed table names are skipped with a warning.

## `routes`

```sh
rails-kit routes
rails-kit routes users posts
rails-kit routes --refresh
rails-kit routes --no-cache
rails-kit routes --static
rails-kit routes --static --locations
rails-kit routes --static --check
rails-kit routes --static --shadowed
rails-kit routes --static --strict
rails-kit routes --json
rails-kit routes --watch
rails-kit routes --static --watch
rails-kit routes --watch --watch-interval 2s
```

The default command runs `bundle exec rails routes` and caches output separately for each Rails environment in `tmp/routes_cache_v1_<digest>.json`. The first nonempty value of `RAILS_ENV` or `RACK_ENV` selects the environment, defaulting to `development`. Changes to `config/routes.rb`, Ruby files under `config/routes/`, or `Gemfile.lock` invalidate cached routes. Use `--refresh` to regenerate the current environment after changing other app-specific settings. Use `--no-cache` to skip both reads and writes. If inputs change during generation, the command prints the result without updating the cache. The same applies if Rails prints no routes table. Legacy `tmp/routes_cache.txt` and `tmp/routes_dir.flag` files are ignored.

`--static` reads route files without Ruby, Bundler, or a Rails boot (except with `--check`). It is fast but approximate and cannot be combined with `--refresh` or `--no-cache`. See [Static Routes](static-routes.md) for supported DSL forms and limitations.

`--locations` adds a last column with the file and line that declares each route, such as `config/routes/admin.rb:1`. It requires `--static`, because `rails routes` does not print source lines in its table. See [Locations](static-routes.md#locations).

`--strict` requires `--static` and cannot run with `--watch`. Warnings count even outside the route filter. With `--check`, the comparison still runs and skipped lines from Rails also count.

`--check` compares the static result with Rails and exits with status 1 if verbs, paths, targets or helper names differ. It requires `--static`, but unlike the rest of `--static` it needs an app that can boot, because it runs `bundle exec rails routes`. It ignores the cache and cannot be combined with `--locations` or `--watch`. Patterns limit the report. See [Comparing with Rails](static-routes.md#comparing-with-rails).

`--shadowed` lists routes that Rails never reaches because an earlier route matches the same requests, such as `GET /users/new` after `GET /users/:id`, with both locations. It requires `--static`, does not boot Rails, and exits with status 1 if a route is certainly hidden. Cases that depend on conditions, constraints or mounted apps are listed as possibly hidden and do not fail. It cannot be combined with `--check`, `--watch` or `--locations`. See [Hidden routes](static-routes.md#hidden-routes).

`--watch` keeps rails-kit running and reprints whenever `config/routes.rb` or any `.rb` file under `config/routes/` changes, checking their contents every `--watch-interval` (default `1s`, minimum `100ms`). It composes with `--static`, patterns, and `--json`. With `--json --compact` and piped output, each render is one line. On a TTY the screen clears before each reprint; otherwise output is appended with a timestamped header, so it stays pipe-safe. A render error (e.g. a syntax error while editing routes) is reported on stderr but does not stop watching. Exit with Ctrl-C.

## `related`

```sh
rails-kit related user
rails-kit related order_item
rails-kit related app/models/user.rb
rails-kit related app/views/admin/users/show.html.erb
rails-kit related user --json
```

Accepts model names (plural names such as `users` fall back to the singular model, as in `model`) and supported Rails file paths, resolves the owning model, and searches configured model, controller, view, helper, decorator, presenter, job, mailer, former, service, datagrid, test, spec, and fixture roots. Results remain within the requested namespace.

## `fixtures`

```sh
rails-kit fixtures
rails-kit fixtures users
rails-kit fixtures user --json
```

Rails metadata entries are hidden. Scalar ERB-derived values are represented as `__ERB__`; structural ERB that could change the fixture layout fails clearly instead of producing misleading records.

## `locales`

```sh
rails-kit locales
rails-kit locales en.views.users
rails-kit locales en.activerecord.models --json
rails-kit locales --missing cs --against en
rails-kit locales --missing cs --against en --check
```

With no scope, lists navigable nested map scopes. With a scope, returns the subtree or leaf value. Composite values use a YAML-like multiline format in human output.

Non-string YAML keys (numbers, booleans, `null`, dates) are addressed by their text form, so `locales en.status.404` works.

A scope always starts with the locale, while keys in code are written without it (`t("views.users.title")`), so look that one up as `en.views.users.title`. A scope given without the prefix fails with a hint naming the prefixed scopes that exist (`did you mean 'en.views.users.title'?`), or the available locales if none do.

### Missing translations

`--missing cs --against en` checks `cs` against the reference `en` and reports three kinds of problems, sorted by key:

- **Missing:** `en` has a translation and `cs` has none, or only `null`. An empty string counts as translated.
- **Different structure:** one locale has a value where the other has nested keys, or one has a list where the other has a scalar such as a string.
- **Different placeholders:** the names in `%{name}` or `%<name>.2f` differ. Order, repetition and number format don't matter, and an escaped `%%{name}` is text. Translations that link to another key, such as `:other.key`, are not compared.

Each list counts as one translation. The command compares placeholder names across the whole list and ignores list length and item order.

Keys that exist only in `cs` are not reported. Swap the locales to find them.

Languages use different plural forms, so for a translation with plural forms (`one`, `few`, `other` and so on) only `other` is required. A form may leave out `%{count}`, as in `one: "One item"`. The command does not check whether a language has all the forms it needs.

The exit status is 0 even if problems are found. With `--check` it is 1, which suits CI:

```yaml
- run: rails-kit locales --missing cs --against en --check
```

Only YAML files in the configured locales directory are compared. Translations from gems such as `rails-i18n`, `.rb` locale files and fallbacks are not considered, so a key that only a gem translates is reported as missing if the project defines it in `en`.

## `model`

```sh
rails-kit model user
rails-kit model order_item
rails-kit model app/models/user.rb
rails-kit model user --locations
rails-kit model user --inherited
rails-kit model user --inherited --strict
rails-kit model user --referenced-by
rails-kit model user --json
```

Summarizes the class, parent, custom table name, concerns, associations, validations, scopes, callbacks, enums, and delegates. Parsing is static, AST-backed by Prism, and intentionally compact. Recoverable Ruby syntax errors leave recovered fields on stdout. With `--strict`, syntax warnings also cause exit 1, including warnings from parent classes and concerns read with `--inherited` and from all files read with `--referenced-by`.

When no model has the exact name given, a plural name (a table name such as `users` or `order_items`, or `Admin::Dashboards`) falls back to the singular model, using the built-in rules and the `plurals` in [`.rails-kit.yml`](configuration.md) first and then the default rules of Rails. A model whose own name is plural still resolves to itself, and `.rb` paths are never rewritten.

Concerns has one entry per included module, so `include A, B` gives two. The framework modules `ActiveModel`, `ActiveRecord`, `ActiveSupport`, `Devise`, `Comparable` and `Enumerable` are left out. An argument that is not a constant is shown as its source, such as `Registry.lookup(:a, :b)`.

The parent is shown as written, for example `User` or `::User`, and only if it is a constant. If the file has several classes, the parent, the table name and the methods are those of the class whose name fits the path. If none fits, they are those of the first class or module. Associations and other macros in nested classes are listed too, even when several declarations share a line.

A macro counts when called directly or on `self` as a statement, including in a condition's branches or a `with_options` block. Both sides of `&&`, `||`, `and` and `or` count. A trailing `rescue` or a chained call such as `has_many(:items).tap { ... }` keeps the declaration visible. Calls used as arguments or assigned to variables are skipped, except for the table name in `TABLE = self.table_name = "orders"`.

Validations show the validators that are switched on. Those given as a literal `false` or `nil`, such as `uniqueness: false`, are left out. `validate :a, :b` gives one entry for each callback.

Calls inside methods (including `define_method`), lambdas, procs, callbacks, validation blocks, scopes and association extensions are skipped too. A new class body or an evaluation block targeting the model, such as `base.class_eval do` in an inclusion hook, starts a new class context.

The text shows only some options of an association. `--json` also has [`association_details`](json.md#model) with the kind, name, lines and options of each one, including `foreign_key`, `primary_key`, `source_type`, `counter_cache`, `touch`, `autosave` and `strict_loading`, and values such as `optional: false`. Ruby is not run, so for `belongs_to :account, touch: touch_account?` it lists `touch` in `dynamic_options` instead of a value.

`--locations` adds the line numbers of each entry and a Methods section:

```text
Order < ApplicationRecord (app/models/order.rb)
========================================

Associations:
  belongs_to :account (line 4)
  has_many :items, dependent: destroy (lines 5-6)

Methods:
  total(currency = "EUR") (lines 11-13)
```

The lines cover the whole declaration, including a block and the text of heredocs. The table name and the parent class have no line. Methods are the public instance methods and all class methods of the model itself, without those of nested classes. For private methods, such as most callback targets, use [`skeleton`](#skeleton).

`--inherited` also follows the parent classes and included concerns that are in the project. The model is shown as without the flag, then comes one block for each of them, and then a list of what was not followed:

```text
Admin < User (app/models/admin.rb)
========================================

Concerns:
  Auditable

Associations:
  has_many :permissions

Auditable, included by Admin (app/models/concerns/auditable.rb)
========================================

Associations:
  has_many :audit_logs

User < ApplicationRecord (app/models/user.rb)
========================================

Concerns:
  Sluggable::Model

Associations:
  has_many :posts, dependent: destroy

ApplicationRecord < ActiveRecord::Base (app/models/application_record.rb)
========================================

  (no declarations)

Not followed:
  Sluggable::Model, included by User: not found in the project
```

- **Order:** the model, its concerns, its parent, the parent's concerns, and so on. This is an order for reading. Rails runs the callbacks of a parent before those of the model.
- **Repeated concerns** have one block that names every class or module including them. It is placed at the topmost class, where Rails applies the concern.
- **Declarations are not merged.** If the model and its parent both declare `has_many :posts`, both are shown, and `skip_callback` and similar calls are not evaluated. A `self.table_name` is shown in the block that sets it.
- **What counts:** for a parent, its class body. For a concern, `included do` and evaluation blocks such as `base.class_eval` in `def self.included`, and other modules included directly in a module with `extend ActiveSupport::Concern`. Methods, nested classes, `prepend` and `extend` are not followed. `(no declarations)` means that the file was read and has no entries of the kinds that `model` shows.
- **The model's own file:** a parent or module defined there has no block, because its declarations are already listed with the model. Its own parent and includes are followed.
- **Not followed:** constants that are not in the project, such as a parent from a gem, or that are defined dynamically, such as `Struct.new(:a)`. This is not an error, and the exit status is 0. Constants of Rails itself, such as `ActiveRecord::Base`, are not listed.

Constants are looked up like in Ruby, so `class Admin::Order < Base` uses `::Base`, while `module Admin; class Order < Base` tries `Admin::Base` first. The file is found by the Rails naming conventions in `models_path`, `model_concerns_path` and all `app/*` and `app/*/concerns` directories, and it must define exactly that constant. With a custom inflection (`OAuth` in `oauth.rb`) or a collapsed directory, it is found only in the directory of the file that uses it and in those above it. So `class Order < Base` in `oauth/order.rb` finds `OAuth::Base` in `oauth/base.rb`, but `OAuth::Base` is not found from elsewhere. Classes in `lib`, engines and packs are reported as not found. So are constants that `A::B` takes from a parent of `A`.

`--inherited` and `--locations` can be combined. The lines then refer to the file in the title of the block.

`--referenced-by` lists the associations that point to the model instead of the summary. It can't be combined with `--inherited` or `--locations`:

```text
User (app/models/user.rb)
========================================

Referenced by:
  Comment: belongs_to :user (app/models/comment.rb:3), inferred
  Owned, included by Order, Invoice: belongs_to :user (app/models/concerns/owned.rb:5), inferred
  Post: belongs_to :author, class_name: User (app/models/post.rb:2)

Not resolved:
  Note: belongs_to :notable, polymorphic: true (app/models/note.rb:2): any model can be the target
```

- **Declared:** an entry without a note names the class with `class_name` or `source_type`, and no hidden options can override it. `class_name: "User", **opts` is `ambiguous`, while in `**opts, class_name: "User"` the class is certain.
- **`inferred`:** the class follows from the name of the association, from the source of a `through` association, or, for a polymorphic `belongs_to`, from a matching `as:` association on the model, a parent or a concern.
- **`ambiguous`:** the model is one of several possible targets. The text after it says why, such as options from `**opts` or an enclosing `with_options` that can change the target.
- **Not resolved:** associations that can point to the model, but the source does not tell: polymorphic ones without a matching `as:`, computed names and options, names for which no class was found, and `through` associations that can't be followed. They can appear for every model. A `class_name` that names another class, or one that is not in the project, is left out.
- **Namespaces:** names are looked up like in Rails, so `belongs_to :user` in `Admin::Order` is `Admin::User` if that exists, and otherwise `User`. In `Admin::User` itself, it is the top-level `User` if there is one. A `through` association takes only the class name from its source and looks it up from its own class.
- **Plurals:** `has_many` and `has_and_belongs_to_many` try the same singular forms as the model name on the command line, including `plurals` in [`.rails-kit.yml`](configuration.md). Other inflections of the project are not known.
- **Declared more than once:** all declarations are listed, but `through` and `as:` use the one that counts in Rails, which is the last to run, also when it comes from a concern.
- **Concerns** have one entry that names the classes for which it applies. An association of a parent class is listed once, at that parent. One that points to `User` is not listed for a subclass such as `Admin`.
- **Aliases:** after `Client = User`, only `class_name: "::Client"` works in Rails. Other uses of the alias are listed as not resolved. `rails-kit model client --referenced-by` shows the result for `User`.

All files in `models_path` and `model_concerns_path` are read, which takes longer than the other forms of `model` in a large project. Not found are associations declared in engines, gems and packs, inside methods, in `Other.class_eval`, and on a block variable, except for those of `with_options` and `included`. The model must be a class. For a module, or a constant with a value that is not a class in the project, the command fails. If nothing is found, it prints `none found` and the exit status is 0.

## `context`

```sh
rails-kit context user
rails-kit context Admin::Order
rails-kit context app/controllers/admin/users_controller.rb
rails-kit context 'users#update' --only routes
rails-kit context app/services/users/create.rb
rails-kit context user --only schema,routes
rails-kit context user --json
rails-kit context user --only model,schema --strict
```

Combines `model`, the model's table from `schema`, its routes from `routes --static`, and `related` in one call. It reads files only: Rails is not booted and the routes cache is neither read nor written. Names work as in `model`. `--only` limits the output to some of `model`, `schema`, `routes` and `related`.

A controller file selects all routes for that controller. An action such as `admin/users#update` selects every verb and path for that exact target. The target must appear in static routes or as a public method in the controller file. A service such as `users/create.rb` suggests the resource `users` and keeps all routes for the inferred model. The lookup follows naming conventions and does not trace Ruby calls.

Controller and service paths can be absolute or relative to the project root and respect configured directories and plurals. A model in the matching namespace takes precedence. A unique basename can also match. If several models tie, dependent sections list the alternatives and direct route matches remain available. The related files section excludes the input file.

For model lookups, the following rules apply.

- **Table:** `self.table_name` is used if the model sets it to a plain string. If it is set in another way, no table is shown instead of a guess. Otherwise the conventional name is looked up in the schema, for `Admin::Order` first `admin_orders` and then `orders`. If both exist, the first is shown and the other is named, because `table_name_prefix` is not evaluated. A model without its own table uses the table of its parent model (single-table inheritance). The parent is looked up as in [`model --inherited`](#model), up to `ApplicationRecord`. If it is not in the project and no table was found, the output names it.
- **Routes:** routes of the controller with the model's plural name in the same namespace, so `Order` shows `orders` but not `admin/orders`. The limits of [Static Routes](static-routes.md) apply.
- **Related files:** as in `related`. Formers and services are matched by a part of their name and marked as partial matches.

An unknown model is an error. Missing optional sections such as an unavailable schema, inferred matches and omitted sections alone leave the exit status at 0. With `--strict`, syntax errors in the model, its parents or route files and unsupported routes cause exit 1. For a model lookup, `--only schema` skips routes and still reads the model. For an action lookup, the command may read routes to validate the target even when the routes section is omitted. Warnings from that validation stay out of the report and do not trigger `--strict`.

### Git changes

```bash
rails-kit context --diff main
rails-kit context --staged --only schema,routes --json
```

Choose one Git mode and omit the positional target. Both modes use tracked files under the Rails root and read each side's own `.rails-kit.yml`. An empty set of relevant changes succeeds.

- `--diff <revision>` compares the commit directly with tracked working files, including staged and unstaged edits. It does not compute a merge base.
- `--staged` compares HEAD with the index. On a branch without a commit the base is empty. Later working edits to staged files, configuration, supporting models or drawn routes stay out of this report.

The report keeps old paths for deletions and both paths for renames Git detects. It groups evidence by model path and shows all equally ranked candidates. Related services, views and tests come from file names and directory conventions. These matches say nothing about which Ruby methods call one another.

The schema section compares tracked dumps of the same format, including tables without matching models. Missing dumps and format switches appear under unavailable sections. Migrations supply file evidence only. Static route changes compare verb, URI, target and helper, counting duplicate declarations and ignoring line movement. Unchanged routes for a changed controller also appear, even if no model matches.

`--only` keeps the change list and basic model lookup evidence. It limits class details, schema comparison, route parsing and related files to the requested sections. With `--strict`, parsing warnings in selected sections keep the report and cause exit 1.

Git context uses private temporary directories for tracked parser inputs and removes them on exit. It leaves the checkout and index untouched. Use root-relative configuration paths. Links and submodules are skipped. Resolve unmerged entries first and retry if the index changes during collection.

## `skeleton`

```sh
rails-kit skeleton user
rails-kit skeleton app/services/user_export_service.rb
rails-kit skeleton user app/jobs/sync_user_job.rb
rails-kit skeleton 'app/jobs/*.rb' --json
rails-kit skeleton app/services
rails-kit skeleton app --exclude 'app/generated/**'
```

Produces AST-backed Ruby structure without evaluating code or loading Rails. Inputs can be model names (plural names such as `users` fall back to the singular model, as in `model`), files, recursive directories, or quoted globs, where a `**` segment matches any number of directories (`'app/**/*.rb'`). Multiple inputs are validated and processed in one in-process batch; duplicate files are inspected once.

Repeat `--exclude` with Rails-root-relative glob patterns to prune directory discovery. Exclusions do not affect explicitly named files, models, or standalone glob matches. Batches are limited to 500 unique files.

The Prism parser is embedded in the rails-kit binary through pure-Go WASM, so no Ruby installation
is required. The compiled parser is cached in the user cache directory (`~/Library/Caches/rails-kit/wazero` on macOS, `~/.cache/rails-kit/wazero` on Linux, about 1.6 MB), so only the first Prism-backed command after installing or upgrading pays the ~100 ms compile. Deleting that directory is always safe; it is rebuilt on the next run, and rails-kit runs uncached if it can't be written.

## `gem`

```sh
rails-kit gem
rails-kit gem rails
rails-kit gem nokogiri --json
rails-kit gem nokogiri --why
```

Parses `Gemfile.lock` without Ruby or Bundler. Detailed output includes version, source type and URL, git metadata, and dependencies.

When a gem has several locked variants, the list and the `--why` heading show every version, including platform suffixes, as in `nokogiri (1.18.0, 1.18.0-x86_64-linux)`. Detail output groups source information and dependencies under each version. For example, only the Ruby variant may require `mini_portile2`.

A lockfile with merge conflict markers is an error, with and without a gem name, because gems could be missing or have the version of the other branch.

`--why` shows which direct dependencies bring a gem into the lockfile, and through which gems:

```text
$ rails-kit gem activesupport --why
activesupport (7.1.3)
  direct dependency: no
  paths:
    my_gem -> activesupport (>= 6.0)
    rails (~> 7.1) -> activesupport (= 7.1.3)
    rails (~> 7.1) -> actioncable (= 7.1.3) -> activesupport (= 7.1.3)
    rails (~> 7.1) -> actionpack (= 7.1.3) -> activesupport (= 7.1.3)
  more paths exist; shown is a shortest one for each direct dependency and each gem that requires activesupport
```

Each path starts at a direct dependency and ends at the requested gem. The constraint in parentheses is set by the previous gem in the path, or by the Gemfile for the first. If the gem is itself a direct dependency, the first path is just the gem.

A gem can have hundreds of paths, so not all are listed. The list has a shortest path from every direct dependency that leads to the gem, and at least one path through every gem that requires it directly. The last line appears only when more paths exist.

What to know when reading the result:

- Direct dependencies are the entries under `DEPENDENCIES` in the lockfile. If the Gemfile uses `gemspec`, the project's own gem and its development dependencies are listed there, and the lockfile doesn't say that they came from the gemspec.
- The lockfile has no Gemfile groups, `require: false` or platform conditions, so they are not shown. `--why` follows dependencies across all platforms. A path can combine steps from different variants and does not establish that the gem can be installed on this machine.
- Bundler plugins and names without a locked version, such as `bundler`, can be explained too.
- It explains what is locked, not why Bundler chose a particular version.

## `concerns`

```sh
rails-kit concerns
rails-kit concerns searchable
rails-kit concerns model/searchable
rails-kit concerns controller/authenticatable --json
rails-kit concerns model/searchable --locations
```

Inspects model and controller concerns, including methods, class methods, and `included` or `class_methods` blocks. Qualify the type when the same name exists in both directories.

`--locations` adds the line numbers of each method. The other readers below have the flag too, for each entry:

```text
UsersController < ApplicationController (app/controllers/users_controller.rb)
========================================

Layout:
  "users" (line 3)

Filters:
  before_action :set_user, only: [:show, :edit] (lines 5-6)
```

The lines cover the whole declaration, including a block and the text of heredocs. Entries from one call, such as `helper_method :a, :b`, all have the lines of that call. The flag needs a name, because the list has no declarations. With `--json`, see [Declaration locations](json.md#declaration-locations).

## `controllers`

```sh
rails-kit controllers
rails-kit controllers users
rails-kit controllers admin/reports
rails-kit controllers Admin::ReportsController --json
rails-kit controllers users --locations
```

Summarizes a controller's filters (`before_action`/`after_action`/`around_action` and their
`skip_*` variants, with `only:`/`except:`/`if:`/`unless:`), `rescue_from` handlers, helper
methods, `layout`, class-level `respond_to`, strong params (`params.require(...).permit(...)`),
and public action methods. Parsing is static, AST-backed by Prism, single-file only: a
controller's own declarations are shown, not ones inherited from `ApplicationController` or any
other superclass -- `parent_class` says where to look next. Recoverable Ruby syntax errors
produce line-specific warnings on stderr while successfully recovered fields remain on stdout,
including in JSON mode.

`--locations` adds the line numbers of each entry, see [`concerns`](#concerns).

## `mailers`

```sh
rails-kit mailers
rails-kit mailers user
rails-kit mailers admin/notification
rails-kit mailers Admin::NotificationMailer --json
rails-kit mailers user --locations
```

Summarizes a mailer's `default` headers, `layout`, included concerns, attachments (regular and
inline, collected from inside action methods regardless of visibility), and public action
methods. Parsing is static, AST-backed by Prism, single-file only: a mailer's own declarations
are shown, not ones inherited from `ApplicationMailer` or any other superclass -- `parent_class`
says where to look next. Recoverable Ruby syntax errors produce line-specific warnings on stderr
while successfully recovered fields remain on stdout, including in JSON mode.

`--locations` adds the line numbers of each entry, see [`concerns`](#concerns).

## `jobs`

```sh
rails-kit jobs
rails-kit jobs sync_user
rails-kit jobs admin/export
rails-kit jobs Admin::ExportJob --json
rails-kit jobs sync_user --locations
```

Summarizes an ActiveJob's `queue_as`, `retry_on`/`discard_on` handlers (exception classes plus
`wait`/`attempts`/`wait_jitter`/`queue`/`priority` options, in a fixed order), included concerns,
and public methods -- `perform` is a public method like any other and surfaces in the methods
list, not a dedicated section. Parsing is static, AST-backed by Prism, single-file only: a job's
own declarations are shown, not ones inherited from `ApplicationJob` or any other superclass --
`parent_class` says where to look next. Recoverable Ruby syntax errors produce line-specific
warnings on stderr while successfully recovered fields remain on stdout, including in JSON mode.

`--locations` adds the line numbers of each entry, see [`concerns`](#concerns).

## `services`

```sh
rails-kit services
rails-kit services user_export_service
rails-kit services admin/billing_service
rails-kit services Admin::BillingService --json
rails-kit services user_export_service --locations
```

Summarizes a service's parent class (if any), included concerns, class-level constants, and
methods. Services have no universal naming convention (no `_controller`/`_job` suffix) and no
conventional macros, so this reader is thinner than the others: it strips no suffix from file
names and matches the name as given. Both public instance methods (`def call`) and class methods
(`def self.call` -- the common `Service.call` pattern -- or a def inside a `class << self` block)
are collected; a service defined as a module (`module Foo; def self.bar; end; end`) is reported
with `kind: "module"` and no `parent_class`. Parsing is static, AST-backed by Prism, single-file
only: a service's own declarations are shown, not ones inherited from a superclass --
`parent_class` says where to look next. Recoverable Ruby syntax errors produce line-specific
warnings on stderr while successfully recovered fields remain on stdout, including in JSON mode.

`--locations` adds the line numbers of each entry, see [`concerns`](#concerns).

## `datagrids`

```sh
rails-kit datagrids
rails-kit datagrids example
rails-kit datagrids admin/report
rails-kit datagrids Admin::ReportDatagrid --json
rails-kit datagrids example --locations
```

Summarizes a datagrid's parent class, included concerns, decorator (`decorate { X }`), scope
(`scope do…end`, noted as `(block)`), `filter` calls, `column` calls, other class-level DSL
calls (surfaces as macros), and methods (public instance methods plus class methods -- `def
self.x`, or a def inside a `class << self` block). The reader targets the `datagrid` gem DSL
(`filter`/`column`/`scope`/`decorate` on a `BaseDatagrid` subclass, files named `*_datagrid.rb`)
but degrades gracefully: a custom grid implementation or a different grid library in
`app/datagrids/` still resolves (the `_datagrid` suffix is tried first, then the name as given)
and reports a useful summary -- parent class, concerns, methods, and the class-level calls it
does make -- just without the datagrid-gem-specific `filters`/`columns`/`decorate`/`scope`
structure. Filter and column entries render their arguments in source order with whitespace
collapsed; a trailing block literal is noted as ` (block)`, while a block-pass (`&:sym`) is
folded into the argument list. Parsing is static, AST-backed by Prism, single-file only: a
datagrid's own declarations are shown, not ones inherited from a superclass -- `parent_class`
says where to look next. Recoverable Ruby syntax errors produce line-specific warnings on
stderr while successfully recovered fields remain on stdout, including in JSON mode.

`--locations` adds the line numbers of each entry, see [`concerns`](#concerns).

## `helpers`

```sh
rails-kit helpers
rails-kit helpers users
rails-kit helpers admin/reports
rails-kit helpers Admin::ReportsHelper --json
rails-kit helpers users --locations
```

Summarizes a view helper's included concerns, class-level constants, and methods. Unlike the
other readers, `methods` entries are full signatures (`user_badge(user, size =
DEFAULT_AVATAR_SIZE)`), not bare names -- a helper is an API surface consumed from views, so its
parameters are the useful part; a multi-line parameter list is collapsed onto one line, and a
no-parameter method has no trailing `()`. Both public instance methods and class methods (`def
self.x`, or a def inside a `class << self` block) are collected. Helper files follow the
`_helper.rb` naming convention without exception, so the suffix is tried first and the raw
filename falls back. Parsing is static, AST-backed by Prism, single-file only. Recoverable Ruby
syntax errors produce line-specific warnings on stderr while successfully recovered fields
remain on stdout, including in JSON mode.

`--locations` adds the line numbers of each entry, see [`concerns`](#concerns).

## `decorators`

```sh
rails-kit decorators
rails-kit decorators user
rails-kit decorators admin/report
rails-kit decorators Admin::ReportDecorator --json
rails-kit decorators user --locations
```

Summarizes a decorator's parent class, included concerns, class-level constants, other
class-level DSL calls (surfaced as macros), and methods. Like `helpers`, each method renders as
its full signature, not a bare name -- a decorator's parameters are the useful part. The reader
targets the Draper gem convention (`delegate_all` on an `ApplicationDecorator`/
`Draper::Decorator` subclass) but degrades gracefully: a custom decorator implementation still
resolves (the `_decorator` suffix is tried first, then the name as given) and reports a useful
summary -- parent class, concerns, methods, and the class-level calls it does make -- just
without the Draper-specific accent. `app/decorators/concerns` is listed like any other decorator
file rather than skipped, since nothing owns that directory the way `app/controllers/concerns` is
owned by the `concerns` command. Parsing is static, AST-backed by Prism, single-file only: a
decorator's own declarations are shown, not ones inherited from a superclass -- `parent_class`
says where to look next. Recoverable Ruby syntax errors produce line-specific warnings on stderr
while successfully recovered fields remain on stdout, including in JSON mode.

`--locations` adds the line numbers of each entry, see [`concerns`](#concerns).

## `formers`

```sh
rails-kit formers
rails-kit formers user
rails-kit formers admin/report
rails-kit formers Admin::ReportFormer --json
rails-kit formers user --locations
```

Summarizes a form object's included concerns, class-level constants, attributes, validations,
other class-level DSL calls (surfaced as macros), and methods. Attributes (`attr_accessor`/
`attr_reader`/`attr_writer`) and validations (`validate`/`validates`/`validates_*`) get their own
sections rather than being folded into the macros catch-all, since they're the dominant signal in
a former. A `with_options do ... end` block wrapping validations is expanded inline: the
`with_options` call becomes a group header under `validations`, followed by each nested
validation, indented one level deeper. A `with_options` block holding no validations is treated
like any other class-level call and reported as a macro instead. Like `helpers` and `decorators`,
each method renders as its full signature, not a bare name. Former files follow two filename
conventions across real apps -- `_former.rb` and `_form.rb` -- plus a handful of bare-named files
(mostly under `app/formers/concerns`), so both suffixes are tried before the name as given.
`app/formers/concerns` is listed like any other former file rather than skipped, since nothing
owns that directory the way `app/controllers/concerns` is owned by the `concerns` command.
Parsing is static, AST-backed by Prism, single-file only: a former's own declarations are shown,
not ones inherited from a superclass -- `parent_class` says where to look next. Recoverable Ruby
syntax errors produce line-specific warnings on stderr while successfully recovered fields remain
on stdout, including in JSON mode.

`--locations` adds the line numbers of each entry, see [`concerns`](#concerns).

## `presenters`

```sh
rails-kit presenters
rails-kit presenters user
rails-kit presenters users/work/overall
rails-kit presenters Users::Work::OverallPresenter --json
rails-kit presenters user --locations
```

Summarizes a presenter's parent class, included concerns, class-level constants, attributes,
other class-level DSL calls (surfaced as macros), and methods. Attributes (`attr_accessor`/
`attr_reader`/`attr_writer`) get their own section rather than being folded into the macros
catch-all -- a presenter's `attr_reader` line says what it wraps, which is the thing you actually
want when you open one. `delegate` and anything else fall through to macros. Like `helpers`,
`decorators`, and `formers`, each method renders as its full signature, not a bare name.
`app/presenters/concerns` is listed like any other presenter file rather than skipped, since
nothing owns that directory the way `app/controllers/concerns` is owned by the `concerns` command.
Parsing is static, AST-backed by Prism, single-file only: a presenter's own declarations are
shown, not ones inherited from a superclass -- `parent_class` says where to look next. Recoverable
Ruby syntax errors produce line-specific warnings on stderr while successfully recovered fields
remain on stdout, including in JSON mode.

`--locations` adds the line numbers of each entry, see [`concerns`](#concerns).

## `validators`

```sh
rails-kit validators
rails-kit validators email_format
rails-kit validators admin/access
rails-kit validators Admin::AccessValidator --json
rails-kit validators email_format --locations
```

Summarizes a validator's parent class, included concerns, class-level constants, other
class-level DSL calls (surfaced as macros), and methods. Three shapes exist in the wild,
distinguished by the header line alone: an `ActiveModel::EachValidator` subclass overriding
`validate_each`, an `ActiveModel::Validator` subclass overriding `validate`, and a plain class (or
module) that includes `ActiveModel::Validations` and drives itself with `validates`. Like
`helpers`, `decorators`, `formers`, and `presenters`, each method renders as its full signature --
for a validator that signature is what tells an `EachValidator` apart from a `Validator` at a
glance, not boilerplate to hide. There is no separate Attributes section like `presenters`: an
`attr_reader`/`attr_accessor`/`attr_writer` line falls through to macros along with `validates`
and everything else, since attribute readers are rare in real validators and don't carry the same
signal a presenter's do. Constants get their own section, and that's usually where the actual
rule lives -- a format regexp or an allowed-value list. `app/validators/concerns` is listed like
any other validator file rather than skipped, since nothing owns that directory the way
`app/controllers/concerns` is owned by the `concerns` command. Validators are not wired into
`related`: validator files are named after the rule they enforce (`phone_validator`,
`email_format_validator`), not after the model they run against, so there is no name-based link
worth drawing. Parsing is static, AST-backed by Prism, single-file only: a validator's own
declarations are shown, not ones inherited from a superclass -- `parent_class` says where to look
next. Recoverable Ruby syntax errors produce line-specific warnings on stderr while successfully
recovered fields remain on stdout, including in JSON mode.

`--locations` adds the line numbers of each entry, see [`concerns`](#concerns).

## `completion`

```sh
rails-kit completion bash > /etc/bash_completion.d/rails-kit
rails-kit completion zsh > "${fpath[1]}/_rails-kit"
rails-kit completion fish > ~/.config/fish/completions/rails-kit.fish
```

Completions are dynamic. `model`, `related`, and `skeleton` complete model names;
`schema` completes table names; `locales` completes dotted scopes one level at a
time; `concerns`, `fixtures`, `gem`, `controllers`, `mailers`, `jobs`, `services`,
`datagrids`, `helpers`, `decorators`, `formers`, `presenters`, and `validators` complete their
respective names — all read from the current Rails project. `routes` and other
flag-only commands are unaffected.
