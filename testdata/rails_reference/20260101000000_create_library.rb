class CreateLibrary < ActiveRecord::Migration[8.1]
  def change
    create_table :authors do |t|
      t.string :name, null: false
    end

    create_table :books do |t|
      t.integer :writer_id, null: false
      t.string :title, null: false
      t.string :status, null: false, default: "draft"
      t.text :summary
      t.index [:writer_id, :title], name: "books_by_writer_and_title"
      t.foreign_key :authors, column: :writer_id
    end
  end
end
