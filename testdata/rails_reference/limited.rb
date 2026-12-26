Rails.application.routes.draw do
  actions = [:index]
  resources :books, only: actions
end
