class Writer < ActiveRecord::Base
  self.table_name = "authors"

  has_many :books
end
