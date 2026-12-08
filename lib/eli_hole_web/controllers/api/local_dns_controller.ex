defmodule EliHoleWeb.API.LocalDNSController do
  @moduledoc """
  REST CRUD for local DNS records (`/api/v1/local-dns`).

  The API field `type` maps to the schema's `record_type` (A | AAAA | CNAME).
  Writes go through `EliHole.DNS.LocalDNS` (ETS reload + PubSub → cluster push).
  """
  use EliHoleWeb, :controller

  import EliHoleWeb.API.Helpers

  alias EliHole.DNS.LocalDNS

  plug :require_not_slave when action in [:create, :update, :delete]

  def index(conn, params) do
    json(conn, %{data: Enum.map(LocalDNS.list_filtered(params), &local_record_json/1)})
  end

  def show(conn, %{"id" => id}) do
    with_record(conn, id, &json(conn, local_record_json(&1)))
  end

  def create(conn, params) do
    case LocalDNS.create_record(writable(params)) do
      {:ok, record} -> conn |> put_status(201) |> json(local_record_json(record))
      {:error, changeset} -> record_error(conn, changeset)
    end
  end

  def update(conn, %{"id" => id} = params) do
    with_record(conn, id, fn record ->
      case LocalDNS.update_record(record, writable(params)) do
        {:ok, updated} -> json(conn, local_record_json(updated))
        {:error, changeset} -> record_error(conn, changeset)
      end
    end)
  end

  def delete(conn, %{"id" => id}) do
    with_record(conn, id, fn record ->
      {:ok, _} = LocalDNS.delete_record(record)
      send_resp(conn, 204, "")
    end)
  end

  defp writable(params) do
    attrs = Map.take(params, ~w(domain target enabled comment))

    case Map.fetch(params, "type") do
      {:ok, type} -> Map.put(attrs, "record_type", type)
      :error -> attrs
    end
  end

  # Report schema field `record_type` under the API name `type`.
  defp record_error(conn, changeset) do
    errors = changeset_errors(changeset)

    errors =
      case Map.pop(errors, :record_type) do
        {nil, errors} -> errors
        {msgs, errors} -> Map.put(errors, :type, msgs)
      end

    validation_error(conn, errors)
  end

  defp with_record(conn, id, fun) do
    with {:ok, id} <- parse_id(id),
         %{} = record <- LocalDNS.get_record(id) do
      fun.(record)
    else
      _ -> not_found(conn)
    end
  end
end
