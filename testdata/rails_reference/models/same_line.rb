class SameLine < ActiveRecord::Base
  self.table_name = "books"
  belongs_to :writer; has_many :notes
end
