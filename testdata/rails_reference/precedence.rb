Rails.application.routes.draw do
  get "/books/featured", to: "books#featured"
  resources :books, only: :show do
    get :recent, on: :collection
  end
  get "/books/archive", to: "books#archive"
  get "/lookup/:id", to: "books#number", constraints: { id: /\d+/ }
  get "/lookup/:slug", to: "books#slug"
  get "/pages/*path", to: "pages#fallback"
  get "/pages/about", to: "pages#about"
end
