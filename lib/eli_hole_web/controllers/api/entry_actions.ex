defmodule EliHoleWeb.API.EntryActions do
  @moduledoc """
  CRUD actions shared by the blocklist and whitelist REST controllers.

  `context` is `EliHole.DNS.Blocklist` or `EliHole.DNS.Whitelist`; both expose
  `list_filtered/1`, `get_entry/1`, `create_entry/1`, `update_entry/2` and
  `delete_entry/1`. Writes go through the context, so the ETS cache reloads
  and the change is replicated to slaves like any UI edit.
  """
  import Plug.Conn
  import Phoenix.Controller, only: [json: 2]
  import EliHoleWeb.API.Helpers

  @create_fields ~w(domain type enabled comment source)
  @update_fields ~w(domain type enabled comment)

  # Client-chosen provenance tag. No colon on purpose: "gravity:<id>" marks
  # adlist entries, which are hidden, read-only and not replicated.
  @source_format ~r/\A[a-z0-9_.-]{1,32}\z/

  def index(conn, context, params) do
    json(conn, %{data: Enum.map(context.list_filtered(params), &entry_json/1)})
  end

  def show(conn, context, id) do
    with_entry(conn, context, id, &json(conn, entry_json(&1)))
  end

  def create(conn, context, params) do
    attrs = params |> Map.take(@create_fields) |> Map.put_new("source", "api")

    if valid_source?(attrs["source"]) do
      case context.create_entry(attrs) do
        {:ok, entry} -> conn |> put_status(201) |> json(entry_json(entry))
        {:error, changeset} -> changeset_error(conn, changeset)
      end
    else
      conn
      |> put_status(422)
      |> json(%{errors: %{source: ["must match [a-z0-9_.-]{1,32}"]}})
    end
  end

  defp valid_source?(source) when is_binary(source), do: Regex.match?(@source_format, source)
  defp valid_source?(_), do: false

  def update(conn, context, id, params) do
    with_entry(conn, context, id, fn entry ->
      with :ok <- refuse_gravity(conn, entry),
           {:ok, updated} <- context.update_entry(entry, Map.take(params, @update_fields)) do
        json(conn, entry_json(updated))
      else
        %Plug.Conn{} = conn -> conn
        {:error, changeset} -> changeset_error(conn, changeset)
      end
    end)
  end

  def delete(conn, context, id) do
    with_entry(conn, context, id, fn entry ->
      with :ok <- refuse_gravity(conn, entry),
           {:ok, _} <- context.delete_entry(entry) do
        send_resp(conn, 204, "")
      else
        %Plug.Conn{} = conn -> conn
        {:error, changeset} -> changeset_error(conn, changeset)
      end
    end)
  end

  # Gravity entries are owned by their adlist and come back on the next update.
  defp refuse_gravity(conn, %{source: "gravity:" <> _}) do
    error(conn, 409, "entry comes from an adlist (gravity) and is read-only")
  end

  defp refuse_gravity(_conn, _entry), do: :ok

  defp with_entry(conn, context, id, fun) do
    with {:ok, id} <- parse_id(id),
         %{} = entry <- context.get_entry(id) do
      fun.(entry)
    else
      _ -> not_found(conn)
    end
  end
end
