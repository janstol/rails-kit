module Library
  class Item < ActiveRecord::Base
    self.inheritance_column = "category"
    belongs_to :writer, foreign_key: :author_code, primary_key: :code
  end
end
