defmodule EliHoleWeb.API.Helpers do
  @moduledoc """
  Shared plumbing for the `/api/v1` REST controllers: slave write guard,
  id parsing, error responses and JSON shapes.
  """
  import Plug.Conn
  import Phoenix.Controller, only: [json: 2]

  alias EliHole.DNS.Cluster

  @doc """
  Plug: refuse config writes on a slave — the master's next push would
  overwrite them, so they must be made on the master.
  """
  def require_not_slave(conn, _opts) do
    if Cluster.slave?() do
      conn
      |> error(409, "this instance is a slave: its config is managed by the master")
      |> halt()
    else
      conn
    end
  end

  @doc "Parse a path id; anything but a positive integer is treated as not found."
  def parse_id(id) when is_binary(id) do
    case Integer.parse(id) do
      {n, ""} when n > 0 -> {:ok, n}
      _ -> :error
    end
  end

  def error(conn, status, message) do
    conn
    |> put_status(status)
    |> json(%{error: message})
  end

  def not_found(conn), do: error(conn, 404, "not found")

  def changeset_error(conn, %Ecto.Changeset{} = changeset) do
    validation_error(conn, changeset_errors(changeset))
  end

  @doc "422 with `{errors: %{field => [msg]}}`."
  def validation_error(conn, errors) when is_map(errors) do
    conn
    |> put_status(422)
    |> json(%{errors: errors})
  end

  @doc "Changeset errors as `%{field => [message]}` with interpolated options."
  def changeset_errors(%Ecto.Changeset{} = changeset) do
    Ecto.Changeset.traverse_errors(changeset, fn {msg, opts} ->
      Enum.reduce(opts, msg, fn {key, value}, acc ->
        String.replace(acc, "%{#{key}}", to_string(stringify(value)))
      end)
    end)
  end

  defp stringify(v) when is_binary(v) or is_number(v) or is_atom(v), do: v
  defp stringify(v), do: inspect(v)

  def adlist_json(adlist) do
    Map.take(adlist, [
      :id,
      :address,
      :enabled,
      :comment,
      :domain_count,
      :last_updated_at,
      :inserted_at,
      :updated_at
    ])
  end

  def entry_json(entry) do
    Map.take(entry, [
      :id,
      :domain,
      :type,
      :enabled,
      :comment,
      :source,
      :inserted_at,
      :updated_at
    ])
  end

  @doc "Local DNS record JSON; the schema's `record_type` is exposed as `type`."
  def local_record_json(record) do
    %{
      id: record.id,
      domain: record.domain,
      type: record.record_type,
      target: record.target,
      enabled: record.enabled,
      comment: record.comment,
      inserted_at: record.inserted_at,
      updated_at: record.updated_at
    }
  end
end
