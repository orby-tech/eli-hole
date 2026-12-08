defmodule EliHoleWeb.Plugs.BearerAuth do
  @moduledoc """
  `Authorization: Bearer <key>` auth for machine endpoints (MCP, REST API).

  Options:

    * `:keys` — app-env keys under `:eli_hole`, tried in order; the first one
      set to a non-empty string is the expected token (e.g. the REST API uses
      `[:api_key, :mcp_api_key]`: `API_KEY`, falling back to `MCP_API_KEY`).
    * `:label` — used in the 503 message when no key is configured: the
      endpoint is off until a key is set.

  Requests carrying an `Origin` header must come from this host (guard against
  DNS rebinding); CLI clients send none. Tokens are compared in constant time.
  """
  import Plug.Conn

  def init(opts) do
    %{keys: Keyword.fetch!(opts, :keys), label: Keyword.fetch!(opts, :label)}
  end

  def call(conn, %{keys: keys, label: label}) do
    case configured_key(keys) do
      nil ->
        reject(conn, 503, "#{label} not configured")

      key ->
        cond do
          not allowed_origin?(conn) -> reject(conn, 403, "origin not allowed")
          valid_token?(conn, key) -> conn
          true -> reject(conn, 401, "unauthorized")
        end
    end
  end

  defp configured_key(keys) do
    Enum.find_value(keys, fn k ->
      case Application.get_env(:eli_hole, k) do
        key when is_binary(key) and key != "" -> key
        _ -> nil
      end
    end)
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
