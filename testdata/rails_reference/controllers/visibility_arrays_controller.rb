class VisibilityArraysController < ActionController::Base
  def index; end
  def one; end
  def two; end
  private %i[one two]
end
