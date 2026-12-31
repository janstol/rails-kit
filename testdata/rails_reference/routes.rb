Rails.application.routes.draw do
  get "/health", to: "status#show", as: :health
  match "/search", to: "search#index", via: [:get, :post]
  get "/issues/:number", to: "issues#show", number: /\d+/
  namespace :admin do
    resources :authors, only: [:index, :show] do
      resources :books, only: [:index, :create]
    end
  end
end
