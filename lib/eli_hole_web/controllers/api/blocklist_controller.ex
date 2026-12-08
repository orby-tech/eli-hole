defmodule EliHoleWeb.API.BlocklistController do
  @moduledoc "REST CRUD for blocklist entries (`/api/v1/blocklist`)."
  use EliHoleWeb, :controller

  import EliHoleWeb.API.Helpers, only: [require_not_slave: 2]

  alias EliHole.DNS.Blocklist
  alias EliHoleWeb.API.EntryActions

  plug :require_not_slave when action in [:create, :update, :delete]

  def index(conn, params), do: EntryActions.index(conn, Blocklist, params)
  def show(conn, %{"id" => id}), do: EntryActions.show(conn, Blocklist, id)
  def create(conn, params), do: EntryActions.create(conn, Blocklist, params)
  def update(conn, %{"id" => id} = params), do: EntryActions.update(conn, Blocklist, id, params)
  def delete(conn, %{"id" => id}), do: EntryActions.delete(conn, Blocklist, id)
end
