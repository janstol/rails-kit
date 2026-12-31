# Configuration

rails-kit works with conventional Rails paths without configuration. Add an optional `.rails-kit.yml` at the Rails root for non-standard layouts.

Use `rails-kit doctor` to verify these settings. A nonempty path in the file is required even if it matches the conventional default. Omit a key or set it to an empty string to keep the default optional. A usable alternate schema (`schema.rb` or `structure.sql` in the same directory) satisfies an explicit schema path when the requested file is missing.

```yaml
schema_path: db/schema.rb
fixtures_path: test/fixtures
locales_path: config/locales
models_path: app/models
controllers_path: app/controllers
views_path: app/views
decorators_path: app/decorators
jobs_path: app/jobs
mailers_path: app/mailers
formers_path: app/formers
presenters_path: app/presenters
validators_path: app/validators
services_path: app/services
helpers_path: app/helpers
datagrids_path: app/datagrids
test_models_path: test/models
test_controllers_path: test/controllers
test_system_path: test/system
test_helpers_path: test/helpers
test_jobs_path: test/jobs
test_mailers_path: test/mailers
test_services_path: test/services
spec_models_path: spec/models
spec_controllers_path: spec/controllers
spec_fixtures_path: spec/fixtures
spec_requests_path: spec/requests
spec_system_path: spec/system
spec_helpers_path: spec/helpers
spec_jobs_path: spec/jobs
spec_mailers_path: spec/mailers
spec_services_path: spec/services
gemfile_lock_path: Gemfile.lock
model_concerns_path: app/models/concerns
controller_concerns_path: app/controllers/concerns

plurals:
  curriculum: curricula
  syllabus: syllabi
```

All fields are optional. Relative paths resolve from the Rails root; absolute paths are supported. For SQL-format projects, set `schema_path: db/structure.sql`, although rails-kit also tries the alternate conventional schema format when the configured file is absent.

Additional `plurals` are merged with the built-in pluralization rules. An entry also applies to the last word of a compound name: `cactus: cacti` covers `green_cactus`. An entry for the whole name, such as `green_cactus: green_cactuses`, wins.

A word with the same singular and plural applies to compound names only if it ends in `s`, `ta` or `ia`, such as `canvas: canvas`. Others, such as `staff: staff`, cover only the word itself, because Rails uses `company_staffs`. If your app uses another name, add the whole name.

Unknown keys are rejected so configuration typos fail clearly instead of silently using defaults.
