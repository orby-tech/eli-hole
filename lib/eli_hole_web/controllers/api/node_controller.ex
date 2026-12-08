defmodule EliHoleWeb.API.NodeController do
  @moduledoc """
  REST CRUD for cluster nodes registered on the master (`/api/v1/nodes`).

  Master-only: a slave or standalone instance answers 409 for every action.
  `api_key` (the key the master sends as `x-cluster-key` when pushing config
  to that slave, i.e. the slave's `CLUSTER_API_KEY`) is write-only and never
  returned.

  Creating a node whose name is already registered — typically a slave that
  registered itself on startup — is a 409 carrying the existing `id`, so the
  caller can import/adopt it instead of silently taking it over. Deleting a
  node only removes the master's registration (same as the button in
  `/admin/cluster`); a running slave registers itself again on its next start.
  """
  use EliHoleWeb, :controller

  import EliHoleWeb.API.Helpers

  alias EliHole.DNS.Cluster

  plug :require_master

  def index(conn, params) do
    json(conn, %{data: Enum.map(Cluster.list_nodes_filtered(params), &node_json/1)})
  end

  def show(conn, %{"id" => id}) do
    with_node(conn, id, &json(conn, node_json(&1)))
  end

  def create(conn, params) do
    attrs = writable(params)

    case existing_by_name(attrs["name"]) do
      %{} = node ->
        already_registered(conn, node)

      nil ->
        case Cluster.create_node(attrs) do
          {:ok, node} ->
            push_async(node)
            conn |> put_status(201) |> json(node_json(node))

          {:error, changeset} ->
            # A slave may have self-registered between the lookup and the insert.
            case name_taken?(changeset) && existing_by_name(attrs["name"]) do
              %{} = node -> already_registered(conn, node)
              _ -> changeset_error(conn, changeset)
            end
        end
    end
  end

  defp already_registered(conn, node) do
    conn
    |> put_status(409)
    |> json(%{
      error:
        "node #{inspect(node.name)} is already registered (id #{node.id}) — " <>
          "import it instead of creating it",
      id: node.id
    })
  end

  defp name_taken?(changeset) do
    Enum.any?(changeset.errors, fn {field, {_msg, opts}} ->
      field == :name and opts[:constraint] == :unique
    end)
  end

  def update(conn, %{"id" => id} = params) do
    with_node(conn, id, fn node ->
      case Cluster.update_node(node, writable(params)) do
        {:ok, updated} ->
          if updated.url != node.url or updated.api_key != node.api_key, do: push_async(updated)
          json(conn, node_json(updated))

        {:error, changeset} ->
          changeset_error(conn, changeset)
      end
    end)
  end

  def delete(conn, %{"id" => id}) do
    with_node(conn, id, fn node ->
      {:ok, _} = Cluster.delete_node(node)
      send_resp(conn, 204, "")
    end)
  end

  defp writable(params), do: Map.take(params, ~w(name url api_key))

  defp existing_by_name(name) when is_binary(name), do: Cluster.get_node_by_name(name)
  defp existing_by_name(_), do: nil

  # Same as adding a node in /admin/cluster: push the current config right
  # away (marks the node online/offline) without blocking the API call.
  defp push_async(node) do
    Task.Supervisor.start_child(EliHole.TaskSupervisor, fn ->
      Cluster.push_config_to_node(node)
    end)
  end

  defp with_node(conn, id, fun) do
    with {:ok, id} <- parse_id(id),
         %{} = node <- Cluster.get_node(id) do
      fun.(node)
    else
      _ -> not_found(conn)
    end
  end
end
