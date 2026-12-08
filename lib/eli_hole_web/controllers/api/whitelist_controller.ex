defmodule EliHoleWeb.API.WhitelistController do
  @moduledoc "REST CRUD for whitelist entries (`/api/v1/whitelist`)."
  use EliHoleWeb, :controller

  import EliHoleWeb.API.Helpers, only: [require_not_slave: 2]

  alias EliHole.DNS.Whitelist
  alias EliHoleWeb.API.EntryActions

  plug :require_not_slave when action in [:create, :update, :delete]

  def index(conn, params), do: EntryActions.index(conn, Whitelist, params)
  def show(conn, %{"id" => id}), do: EntryActions.show(conn, Whitelist, id)
  def create(conn, params), do: EntryActions.create(conn, Whitelist, params)
  def update(conn, %{"id" => id} = params), do: EntryActions.update(conn, Whitelist, id, params)
  def delete(conn, %{"id" => id}), do: EntryActions.delete(conn, Whitelist, id)
end
