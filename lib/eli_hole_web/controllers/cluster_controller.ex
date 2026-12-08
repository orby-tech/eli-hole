defmodule EliHoleWeb.ClusterController do
  use EliHoleWeb, :controller

  alias EliHole.DNS.{Cluster, ClusterManager, Gravity}

  require Logger

  # Master-only endpoints: a slave refuses them with 409 + the master's URL, so
  # a misdirected caller (another slave, a script) knows where to go instead.
  plug :refuse_on_slave when action in [:register, :receive_stats]

  def register(conn, %{"name" => name, "url" => url, "api_key" => api_key}) do
    case Cluster.register_or_update(name, url, api_key) do
      {:ok, _node} ->
        config = Cluster.export_config()
        json(conn, %{status: "ok", config: config})

      {:error, changeset} ->
        conn
        |> put_status(422)
        |> json(%{error: format_errors(changeset)})
    end
  end

  def register(conn, _params) do
    conn
    |> put_status(400)
    |> json(%{error: "missing required fields: name, url, api_key"})
  end

  def receive_stats(conn, %{"node_name" => node_name, "stats" => stats}) do
    ClusterManager.receive_stats(node_name, stats)
    json(conn, %{status: "ok"})
  end

  def receive_stats(conn, _params) do
    conn
    |> put_status(400)
    |> json(%{error: "missing required fields: node_name, stats"})
  end

  def receive_config(conn, params) do
    if Cluster.slave?() do
      config =
        Map.take(params, [
          "adlists",
          "blocklist_entries",
          "whitelist_entries",
          "local_dns",
          "upstreams",
          "cache_ttl"
        ])

      case Cluster.import_config(config) do
        :ok ->
          Gravity.update_now()
          Logger.info("Config received from master, gravity sync triggered")
          json(conn, %{status: "ok"})

        {:error, reason} ->
          Logger.error("Config import from master failed: #{inspect(reason)}")

          conn
          |> put_status(500)
          |> json(%{error: "config import failed"})
      end
    else
      conn
      |> put_status(403)
      |> json(%{error: "this node is not a slave"})
    end
  end

  def get_config(conn, _params) do
    config = Cluster.export_config()
    json(conn, config)
  end

  defp refuse_on_slave(conn, _opts) do
    if Cluster.slave?() do
      conn
      |> put_status(409)
      |> json(%{error: Cluster.slave_write_error(), master_url: Cluster.master_url()})
      |> halt()
    else
      conn
    end
  end

  defp format_errors(%Ecto.Changeset{} = changeset) do
    Ecto.Changeset.traverse_errors(changeset, fn {msg, opts} ->
      Regex.replace(~r"%{(\w+)}", msg, fn _, key ->
        opts |> Keyword.get(String.to_existing_atom(key), key) |> to_string()
      end)
    end)
  end

  defp format_errors(other), do: inspect(other)
end
