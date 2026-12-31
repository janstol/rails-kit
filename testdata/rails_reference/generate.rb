ENV["RAILS_ENV"] = "test"
ENV["TZ"] = "UTC"
ENV.delete("DATABASE_URL")

require "rails"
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

def translations
  previous = I18n.backend
  previous_paths = I18n.load_path
  I18n.backend = I18n::Backend::Simple.new
  I18n.load_path = Dir[File.join(__dir__, "locales/*.yml")].sort
  %w[actions greeting missing title].to_h do |leaf|
    key = "library.books.#{leaf}"
    value = I18n.translate!(key, locale: :en, fallback: false)
    ["en.#{key}", { found: true, value: value }]
  rescue I18n::MissingTranslationData
    ["en.#{key}", { found: false }]
  end
ensure
  I18n.load_path = previous_paths
  I18n.backend = previous
end

def models
  %w[writer book].each { |name| load File.join(__dir__, "models/#{name}.rb") }
  [Book, Writer].map do |model|
    associations = model.reflect_on_all_associations.map { |a| [a.macro.to_s, a.name.to_s] }.sort
    { class: model.name, superclass: model.superclass.name, table: model.table_name, associations: associations }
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

    %w[routes limited].each do |name|
      load File.join(__dir__, "#{name}.rb")
      inspector = ActionDispatch::Routing::RoutesInspector.new(Rails.application.routes.routes)
      table = inspector.format(ActionDispatch::Routing::ConsoleFormatter::Sheet.new)
      File.write("#{name}.txt", table.rstrip + "\n")
    end

    ActiveRecord::Base.establish_connection(adapter: "sqlite3", database: ":memory:")
    FileUtils.cp(File.join(__dir__, "20260101000000_create_library.rb"), ".")
    ActiveRecord::MigrationContext.new(".").migrate
    File.open("schema.rb", "w") { |io| ActiveRecord::SchemaDumper.dump(ActiveRecord::Base.connection_pool, io) }
    ActiveRecord::Base.with_connection do |db|
      File.write("schema.json", JSON.pretty_generate(metadata(db)) + "\n")
    end

    File.write("inflections.json", JSON.pretty_generate(inflections) + "\n")
    File.write("specs.json", JSON.pretty_generate(specs) + "\n")
    File.write("translations.json", JSON.pretty_generate(translations) + "\n")
    File.write("models.json", JSON.pretty_generate(models) + "\n")
    FileUtils.cp(%w[routes.txt limited.txt schema.rb schema.json inflections.json specs.json translations.json models.json], __dir__)
  end
end
