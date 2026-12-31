class SingletonTable < ActiveRecord::Base
  class << self
    def table_name
      "legacy_rows"
    end
  end
end
