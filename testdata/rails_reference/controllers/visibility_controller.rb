class VisibilityController < ActionController::Base
  def index; end
  def hidden; end
  def guarded; end
  private :hidden
  protected "guarded"

  private

  def restored; end
  public :restored
end
