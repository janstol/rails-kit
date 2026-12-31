ENV["RAILS_ENV"] = "test"
ENV["TZ"] = "UTC"
ENV.delete("DATABASE_URL")

require "rails"
require "action_controller"
require "action_dispatch/routing/inspector"
require "active_record"
require "tmpdir"
require "json"
require "i18n"

def inflections
  %w[
    equipment person post
    visited_person user_child field_man user_woman search_index risk_matrix risk_analysis daily_quiz user_datum tv_series user_information user_equipment
  ].map do |word|
    plural = ActiveSupport::Inflector.pluralize(word)
    { word: word, plural: plural, singular: ActiveSupport::Inflector.singularize(plural) }
  end
end

def specs
  lock = Bundler::LockfileParser.new(File.read(File.join(__dir__, "variants.lock")))
  lock.specs.sort_by(&:full_name).map do |spec|
    dependencies = spec.dependencies.sort_by(&:name).map do |dep|
      { name: dep.name, constraint: dep.requirement.none? ? "" : dep.requirement.to_s }
    end
    { name: spec.name, version: spec.full_name.delete_prefix("#{spec.name}-"), dependencies: dependencies }
  end
end

def with_fixture_locales
  previous = I18n.backend
  previous_paths = I18n.load_path
  I18n.backend = I18n::Backend::Simple.new
  I18n.load_path = Dir[File.join(__dir__, "locales/*.yml")].sort
  yield
ensure
  I18n.load_path = previous_paths
  I18n.backend = previous
end

def translations
  %w[actions greeting missing title].to_h do |leaf|
    key = "library.books.#{leaf}"
    value = I18n.translate!(key, locale: :en, fallback: false)
    ["en.#{key}", { found: true, value: value }]
  rescue I18n::MissingTranslationData
    ["en.#{key}", { found: false }]
  end
end

def plurals
  %i[en cs].product(%w[copies formats titles], [0, 1, 5]).map do |locale, key, count|
    lookup = { locale: locale, key: key, count: count }
    lookup.merge(value: I18n.translate!(key, locale: locale, count: count, fallback: false))
  rescue I18n::InvalidPluralizationData => error
    lookup.merge(error: error.class.name)
  end
end

def fixture_classes(directory)
  Dir.chdir(File.join(__dir__, directory)) do
    Dir["**/*.rb"].sort.map do |file|
      load File.expand_path(file)
      file.delete_suffix(".rb").camelize.constantize
    end
  end
end

def controllers
  fixture_classes("controllers").to_h { |controller| [controller.name, controller.action_methods.to_a.sort] }
end

def models
  fixture_classes("models").map do |model|
    associations = model.reflect_on_all_associations.sort_by(&:name).map do |a|
      { kind: a.macro, name: a.name, foreign_key: a.options[:foreign_key], primary_key: a.options[:primary_key] }
    end
    { class: model.name, superclass: model.superclass.name, base_class: model.base_class.name, table: model.table_name, associations: associations }
  end
end

def precedence
  %w[/books/featured /books/recent /books/archive /lookup/42 /lookup/example /pages/about].to_h do |path|
    [path, Rails.application.routes.recognize_path(path).stringify_keys]
  end
end

def metadata(db)
  (db.tables - %w[ar_internal_metadata schema_migrations]).sort.to_h do |name|
    columns = db.columns(name).sort_by(&:name).to_h do |c|
      [c.name, { type: c.type, null: c.null, default: c.default }]
    end
    indexes = db.indexes(name).sort_by(&:name).to_h { |i| [i.name, i.columns] }
    keys = db.foreign_keys(name).map { |k| [k.column, k.to_table, k.primary_key] }.sort
    [name, { columns: columns, indexes: indexes, foreign_keys: keys }]
  end
end

Dir.mktmpdir do |root|
  Dir.chdir(root) do
    class ReferenceApp < Rails::Application
      config.root = Dir.pwd
    end

    class BooksController < ActionController::Base; end
    class PagesController < ActionController::Base; end

    %w[routes limited precedence].each do |name|
      load File.join(__dir__, "#{name}.rb")
      inspector = ActionDispatch::Routing::RoutesInspector.new(Rails.application.routes.routes)
      table = inspector.format(ActionDispatch::Routing::ConsoleFormatter::Sheet.new)
      File.write("#{name}.txt", table.rstrip + "\n")
    end

    File.write("precedence.json", JSON.pretty_generate(precedence) + "\n")
    File.write("controllers.json", JSON.pretty_generate(controllers) + "\n")

    ActiveRecord::Base.establish_connection(adapter: "sqlite3", database: ":memory:")
    FileUtils.cp(File.join(__dir__, "20260101000000_create_library.rb"), ".")
    ActiveRecord::MigrationContext.new(".").migrate
    File.open("schema.rb", "w") { |io| ActiveRecord::SchemaDumper.dump(ActiveRecord::Base.connection_pool, io) }
    ActiveRecord::Base.with_connection do |db|
      File.write("schema.json", JSON.pretty_generate(metadata(db)) + "\n")
    end

    File.write("inflections.json", JSON.pretty_generate(inflections) + "\n")
    File.write("specs.json", JSON.pretty_generate(specs) + "\n")
    with_fixture_locales do
      File.write("translations.json", JSON.pretty_generate(translations) + "\n")
      File.write("plurals.json", JSON.pretty_generate(plurals) + "\n")
    end
    File.write("models.json", JSON.pretty_generate(models) + "\n")
    FileUtils.cp(%w[routes.txt limited.txt precedence.txt precedence.json controllers.json plurals.json schema.rb schema.json inflections.json specs.json translations.json models.json], __dir__)
  end
end
