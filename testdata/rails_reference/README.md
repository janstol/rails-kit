# Rails parser references

The Go tests read the checked-in files directly. Run them from the repository root with `mise exec -- go test ./internal/... -run RailsReference -count=1`. They need no Ruby installation, app database or network.

## Regenerate

The reference run used Ruby 3.4.7, Bundler 4.1.0, Rails components (railties, Action Pack, Active Support and Active Record) 8.1.4.1, I18n 1.15.2, sqlite3 gem 2.9.5 and SQLite 3.53.2 on Apple silicon macOS. The lockfile also includes x86_64 Linux. Only regeneration requires gems.

From the repository root, install the pinned tools and run the generator in the fixture directory.

```sh
mise install ruby@3.4.7
cd testdata/rails_reference
mise exec ruby@3.4.7 -- gem install bundler -v 4.1.0 --no-document
BUNDLE_FROZEN=true mise exec ruby@3.4.7 -- bundle _4.1.0_ install
BUNDLE_FROZEN=true mise exec ruby@3.4.7 -- bundle _4.1.0_ exec ruby generate.rb
```

The script sets the test environment and UTC, discards `DATABASE_URL`, and uses a temporary Rails application root and a fresh in-memory SQLite connection. It copies back only the twelve outputs listed below.

| Input | Output | Source |
| --- | --- | --- |
| `routes.rb` | `routes.txt` | Rails route inspector with its plain console sheet formatter |
| `limited.rb` | `limited.txt` | Same formatter after redrawing the routes |
| `precedence.rb` | `precedence.txt` | Inspector in registration order |
| Same routes and sample paths in `generate.rb` | `precedence.json` | `recognize_path` for GET requests |
| `controllers/*_controller.rb` | `controllers.json` | Sorted Action Controller `action_methods` |
| `20260101000000_create_library.rb` | `schema.rb` | Active Record schema dumper |
| Same migration | `schema.json` | Active Record connection metadata, excluding migration bookkeeping |
| Nouns in `generate.rb` | `inflections.json` | Active Support English inflector |
| `variants.lock` | `specs.json` | Bundler lockfile parser |
| `locales/01_base.yml`, then `locales/02_override.yml` | `translations.json` | I18n simple backend |
| `locales/03_plurals.yml` | `plurals.json` | I18n values or exception classes for counts 0, 1 and 5 |
| `models/**/*.rb` and the migration above | `models.json` | Active Record reflection |

Review the diff, repeat the generator command and confirm the second run leaves identical bytes. Run the focused tests again. For a version upgrade, review the lockfile, generated changes and any new parser differences together.

## What the tests compare

The supported case has eight verb/path endpoints, counting GET and POST separately for search. One has a direct constraint, whose text is checked separately. The tests check counts before deduplication, then compare normalized paths, verbs, targets and helper names. The [static route comparison limits](../../docs/static-routes.md#comparing-with-rails) apply, including route order, constraints, defaults and format options.

In `limited.rb`, Rails evaluates a local variable passed to `only:` and emits just the index route. The static parser warns and expands all eight endpoints. The hand-reviewed `limited.expected` records the warning and seven extra verb, path, target and helper combinations. The generator never writes it. If this behavior changes, inspect the difference and move the case to strict comparison when support is complete.

The precedence test checks the same endpoints and records one order difference. Rails registers the collection route before the resource's show route, while static output reverses those two entries. Use Rails order for shadowing. Rails recognizes `/books/featured` and `/books/recent` as literal actions, but `/books/archive` reaches `show`. A numeric constraint selects the first lookup route for digits, and a catch-all hides the later literal page. The JSON snapshot records the winning actions and parameters.

The controller test checks named visibility changes with symbol and string arguments, including restoring a private method to public. It also checks that `private %i[one two]` removes both methods from the action list.

The schema comparison checks table and column names, types, nullability, literal string defaults, named indexes in column order and single-column foreign keys as triples of source column, target table and target column. SQLite reports an implicit primary key as `integer`. For these two tables only, the test expects the parser's implicit `id` to be `bigint` because the Ruby dump omits it. The explicit `writer_id` must remain `integer`.

The inflection test pluralizes each lowercase noun and singularizes the reference plural independently. It also checks that pluralizing the reference plural again changes nothing. It covers regular `post`, irregular `person` and uncountable `equipment` with default English rules, and compound names such as `visited_person`. `user_information` shows that Rails treats uncountable words as regular at the end of a compound name. Custom project rules are outside this comparison.

Bundler parses the separate sample lockfile without resolving, installing or filtering for the host. Each spec retains its platform suffix when present. An unconstrained requirement (`>= 0`) becomes the empty constraint used by the Go parser. The test checks each spec and the deduplicated dependency union. Only the Linux variant depends on `native`.

The isolated I18n backend loads YAML in filename order with fallback disabled. The later title overrides the earlier one while the greeting retains its literal `%{name}` token and the actions retain their list order. A missing key compares by presence alone.

For plural groups the simple backend uses `one` at 1 and `other` at 0 and 5 in both fixture locales. The tests check selected values and the text versus list mismatch at `formats.other`. Czech `titles` has only `other`, which satisfies the static comparison but raises `I18n::InvalidPluralizationData` at 1. This fixture uses no locale-specific plural rules.

The model tests compare class, superclass, base class, table names and association details including inherited associations and custom keys. The test sorts associations by name and compares only explicitly declared foreign and primary keys. The test checks both associations on the same line in `SameLine`. Rails evaluates the singleton override to `legacy_rows`, which the parser marks dynamic. The table test supplies `items` without a competing `library_items` table. Both `Library::Item` and its STI child `Library::Magazine` resolve to `items` despite the custom inheritance column.

Review Ruby inputs before regeneration because the script executes them. Each recorded difference is an assertion. Update it when parser behavior changes.

## Scheduled check

[Rails reference](../../.github/workflows/rails-reference.yml) runs monthly and on manual dispatch. The runner sets `RAILS_VERSION="~> 8.1.0"`, updates the bundle locally and checks the latest Rails 8.1 patch. The migration targets 8.1. The checked-in bundle stays pinned to 8.1.4.1. The job publishes the generated diff in its summary, excluding the temporary lockfile, and runs the offline tests against the regenerated files. A diff alone calls for fixture review. A failed comparison also calls for investigating parser behavior. The workflow never commits and does not run on pushes or pull requests. Run it manually once to verify Linux output before relying on the schedule.
