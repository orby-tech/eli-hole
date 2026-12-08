defmodule EliHoleWeb.APITestHelpers do
  @moduledoc "Helpers for `/api/v1` controller tests: temporary app env + authed requests."
  import ExUnit.Callbacks, only: [on_exit: 1]
  import Plug.Conn
  import Phoenix.ConnTest

  @endpoint EliHoleWeb.Endpoint

  @doc "Set `:eli_hole` app env for the test, restoring the previous value on exit."
  def put_temp_env(key, value) do
    prev = Application.fetch_env(:eli_hole, key)

    if is_nil(value),
      do: Application.delete_env(:eli_hole, key),
      else: Application.put_env(:eli_hole, key, value)

    on_exit(fn ->
      case prev do
        {:ok, v} -> Application.put_env(:eli_hole, key, v)
        :error -> Application.delete_env(:eli_hole, key)
      end
    end)
  end

  def api(conn, method, path, body \\ nil, key \\ "test-api-key") do
    conn =
      conn
      |> put_req_header("authorization", "Bearer #{key}")
      |> put_req_header("accept", "application/json")

    case body do
      nil ->
        dispatch(conn, @endpoint, method, path, nil)

      body ->
        conn
        |> put_req_header("content-type", "application/json")
        |> dispatch(@endpoint, method, path, Jason.encode!(body))
    end
  end
end
