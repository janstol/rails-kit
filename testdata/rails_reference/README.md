# Rails parser references

The Go tests read the checked-in files directly. Run them from the repository root with `mise exec -- go test ./internal/routes ./internal/schema -run RailsReference -count=1`. They need no Ruby installation, app database or network.

## Regenerate

The reference run used Ruby 3.4.7, Bundler 4.1.0, Rails components (railties, Action Pack and Active Record) 8.1.4.1, sqlite3 gem 2.9.5 and SQLite 3.53.2 on Apple silicon macOS. The lockfile also includes x86_64 Linux. Only regeneration requires gems.

From the repository root, install the pinned tools and run the generator in the fixture directory.

```sh
mise install ruby@3.4.7
cd testdata/rails_reference
mise exec ruby@3.4.7 -- gem install bundler -v 4.1.0 --no-document
BUNDLE_FROZEN=true mise exec ruby@3.4.7 -- bundle _4.1.0_ install
BUNDLE_FROZEN=true mise exec ruby@3.4.7 -- bundle _4.1.0_ exec ruby generate.rb
```

The script sets the test environment and UTC, discards `DATABASE_URL`, and uses a temporary Rails application root and a fresh in-memory SQLite connection. It copies back only four files.

| Input | Output | Source |
| --- | --- | --- |
| `routes.rb` | `routes.txt` | Rails route inspector with its plain console sheet formatter |
| `limited.rb` | `limited.txt` | Same formatter after redrawing the routes |
| `20260101000000_create_library.rb` | `schema.rb` | Active Record schema dumper |
| Same migration | `schema.json` | Active Record connection metadata, excluding migration bookkeeping |

Review the diff, repeat the generator command and confirm the second run leaves identical bytes. Run the focused tests again. For a version upgrade, review the lockfile, generated changes and any new parser differences together.

## What the tests compare

The supported case has seven verb/path endpoints, counting GET and POST separately for search. The tests check counts before deduplication, then compare normalized paths, verbs, targets and helper names. The [static route comparison limits](../../docs/static-routes.md#comparing-with-rails) apply, including route order, constraints, defaults and format options.

In `limited.rb`, Rails evaluates a local variable passed to `only:` and emits just the index route. The static parser warns and expands all eight endpoints. The hand-reviewed `limited.expected` records the warning and seven extra verb, path, target and helper combinations. The generator never writes it. If this behavior changes, inspect the difference and move the case to strict comparison when support is complete.

The schema comparison checks table and column names, types, nullability, literal string defaults, named indexes in column order and single-column foreign keys as triples of source column, target table and target column. SQLite reports an implicit primary key as `integer`. For these two tables only, the test expects the parser's implicit `id` to be `bigint` because the Ruby dump omits it. The explicit `writer_id` must remain `integer`.
