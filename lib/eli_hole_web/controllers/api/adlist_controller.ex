defmodule EliHoleWeb.API.AdlistController do
  @moduledoc "REST CRUD for adlists (`/api/v1/adlists`)."
  use EliHoleWeb, :controller

  import EliHoleWeb.API.Helpers

  alias EliHole.DNS.Adlists

  @writable ~w(address enabled comment)

  plug :require_not_slave when action in [:create, :update, :delete]

  def index(conn, params) do
    json(conn, %{data: Enum.map(Adlists.list_filtered(params), &adlist_json/1)})
  end

  def show(conn, %{"id" => id}) do
    with_adlist(conn, id, &json(conn, adlist_json(&1)))
  end

  def create(conn, params) do
    case Adlists.create(Map.take(params, @writable)) do
      {:ok, adlist} -> conn |> put_status(201) |> json(adlist_json(adlist))
      {:error, changeset} -> changeset_error(conn, changeset)
    end
  end

  def update(conn, %{"id" => id} = params) do
    with_adlist(conn, id, fn adlist ->
      case Adlists.update(adlist, Map.take(params, @writable)) do
        {:ok, updated} -> json(conn, adlist_json(updated))
        {:error, changeset} -> changeset_error(conn, changeset)
      end
    end)
  end

  def delete(conn, %{"id" => id}) do
    with_adlist(conn, id, fn adlist ->
      {:ok, _} = Adlists.delete(adlist)
      send_resp(conn, 204, "")
    end)
  end

  defp with_adlist(conn, id, fun) do
    with {:ok, id} <- parse_id(id),
         %{} = adlist <- Adlists.get(id) do
      fun.(adlist)
    else
      _ -> not_found(conn)
    end
  end
end
