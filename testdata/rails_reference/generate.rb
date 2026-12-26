ENV["RAILS_ENV"] = "test"
ENV["TZ"] = "UTC"
ENV.delete("DATABASE_URL")

require "rails"
require "action_dispatch/routing/inspector"
require "active_record"
require "tmpdir"
require "json"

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

    FileUtils.cp(%w[routes.txt limited.txt schema.rb schema.json], __dir__)
  end
end
