defmodule EliHoleWeb.Plugs.MCPAuth do
  @moduledoc """
  Authenticates MCP requests via `Authorization: Bearer <MCP_API_KEY>`.

  Requests carrying an `Origin` header must come from this host (MCP
  Streamable HTTP: guard against DNS rebinding); CLI clients send none.

  Separate from the cluster key on purpose: every slave holds
  `CLUSTER_API_KEY`, while the MCP endpoint can add/remove nodes and edit
  the replicated config. With no `MCP_API_KEY` configured the endpoint is off.
  """
  import Plug.Conn

  def init(opts), do: opts

  def call(conn, _opts) do
    case Application.get_env(:eli_hole, :mcp_api_key) do
      key when is_binary(key) and key != "" ->
        cond do
          not allowed_origin?(conn) -> reject(conn, 403, "origin not allowed")
          valid_token?(conn, key) -> conn
          true -> reject(conn, 401, "unauthorized")
        end

      _ ->
        reject(conn, 503, "mcp not configured")
    end
  end

  defp allowed_origin?(conn) do
    case get_req_header(conn, "origin") do
      [] -> true
      [origin | _] -> URI.parse(origin).host == conn.host
    end
  end

  defp valid_token?(conn, expected) do
    case get_req_header(conn, "authorization") do
      ["Bearer " <> token | _] -> Plug.Crypto.secure_compare(String.trim(token), expected)
      _ -> false
    end
  end

  defp reject(conn, status, message) do
    conn
    |> put_status(status)
    |> Phoenix.Controller.json(%{error: message})
    |> halt()
  end
end
