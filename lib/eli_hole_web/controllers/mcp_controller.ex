defmodule EliHoleWeb.MCPController do
  @moduledoc """
  Model Context Protocol endpoint (Streamable HTTP transport, JSON responses
  only — no SSE stream) exposing `EliHole.MCP.Tools` for cluster management.

  Stateless: no session id is issued, every POST is a self-contained JSON-RPC
  message (or batch).
  """
  use EliHoleWeb, :controller

  alias EliHole.MCP.Tools

  @supported_versions ~w(2025-06-18 2025-03-26 2024-11-05)
  @latest_version "2025-06-18"

  def handle(conn, _params) do
    case conn.body_params do
      %{"_json" => batch} when is_list(batch) and batch != [] ->
        batch |> Enum.map(&dispatch/1) |> Enum.reject(&is_nil/1) |> respond(conn)

      %{"jsonrpc" => _} = message ->
        message |> dispatch() |> respond(conn)

      _ ->
        conn
        |> put_status(400)
        |> json(error_response(nil, -32_600, "invalid JSON-RPC request"))
    end
  end

  # No server-initiated SSE stream (GET) and no sessions to terminate (DELETE).
  # Separate actions so the GET route doesn't share a state-changing action.
  def no_sse_stream(conn, _params), do: method_not_allowed(conn)
  def no_session(conn, _params), do: method_not_allowed(conn)

  defp method_not_allowed(conn) do
    conn
    |> put_resp_header("allow", "POST")
    |> put_status(405)
    |> json(%{error: "method not allowed"})
  end

  defp respond(nil, conn), do: send_resp(conn, 202, "")
  defp respond([], conn), do: send_resp(conn, 202, "")
  defp respond(body, conn), do: json(conn, body)

  defp dispatch(msg) when not is_map(msg),
    do: error_response(nil, -32_600, "invalid JSON-RPC request")

  # Notifications (no id) and client responses get no response.
  defp dispatch(%{"method" => m} = msg) when is_binary(m) and not is_map_key(msg, "id"), do: nil
  defp dispatch(%{"result" => _} = msg) when not is_map_key(msg, "method"), do: nil
  defp dispatch(%{"error" => _} = msg) when not is_map_key(msg, "method"), do: nil

  defp dispatch(%{"id" => id, "method" => method} = msg) when is_binary(method) do
    case msg["params"] do
      params when is_map(params) or is_nil(params) ->
        case handle_method(method, params || %{}) do
          {:ok, result} -> %{jsonrpc: "2.0", id: id, result: result}
          {:error, code, message} -> error_response(id, code, message)
        end

      _ ->
        error_response(id, -32_602, "params must be an object")
    end
  end

  defp dispatch(msg), do: error_response(msg["id"], -32_600, "invalid JSON-RPC request")

  defp handle_method("initialize", params) do
    requested = params["protocolVersion"]
    version = if requested in @supported_versions, do: requested, else: @latest_version

    {:ok,
     %{
       protocolVersion: version,
       capabilities: %{tools: %{listChanged: false}},
       serverInfo: %{name: "eli-hole", version: app_version()},
       instructions:
         "EliHole DNS sinkhole cluster management. Call cluster_status first. " <>
           "Node and push tools work only on the master; blocklist/whitelist edits on the master replicate to all slaves."
     }}
  end

  defp handle_method("ping", _params), do: {:ok, %{}}

  defp handle_method("tools/list", _params), do: {:ok, %{tools: Tools.list()}}

  defp handle_method("tools/call", %{"name" => name} = params) when is_binary(name) do
    args = if is_map(params["arguments"]), do: params["arguments"], else: %{}

    case Tools.call(name, args) do
      {:ok, data} ->
        {:ok,
         %{content: [%{type: "text", text: Jason.encode!(data, pretty: true)}], isError: false}}

      {:error, message} ->
        {:ok, %{content: [%{type: "text", text: message}], isError: true}}
    end
  end

  defp handle_method("tools/call", _params), do: {:error, -32_602, "missing tool name"}

  defp handle_method(method, _params), do: {:error, -32_601, "method not found: #{method}"}

  defp error_response(id, code, message) do
    %{jsonrpc: "2.0", id: id, error: %{code: code, message: message}}
  end

  defp app_version, do: :eli_hole |> Application.spec(:vsn) |> to_string()
end
