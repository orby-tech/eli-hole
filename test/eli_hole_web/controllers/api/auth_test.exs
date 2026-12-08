defmodule EliHoleWeb.API.AuthTest do
  use EliHoleWeb.ConnCase, async: false

  import EliHoleWeb.APITestHelpers

  setup do
    put_temp_env(:api_key, "test-api-key")
    put_temp_env(:mcp_api_key, "test-mcp-key")
    :ok
  end

  test "accepts API_KEY", %{conn: conn} do
    assert %{"data" => _} = conn |> api(:get, "/api/v1/adlists") |> json_response(200)
  end

  test "rejects a wrong token", %{conn: conn} do
    conn = api(conn, :get, "/api/v1/adlists", nil, "nope")
    assert json_response(conn, 401) == %{"error" => "unauthorized"}
  end

  test "rejects a missing token", %{conn: conn} do
    assert conn |> get("/api/v1/adlists") |> json_response(401)
  end

  test "MCP key is not accepted while API_KEY is set", %{conn: conn} do
    assert conn |> api(:get, "/api/v1/adlists", nil, "test-mcp-key") |> json_response(401)
  end

  test "falls back to MCP_API_KEY when API_KEY is unset", %{conn: conn} do
    put_temp_env(:api_key, nil)
    conn = api(conn, :get, "/api/v1/adlists", nil, "test-mcp-key")
    assert %{"data" => _} = json_response(conn, 200)
  end

  test "is off when no key is configured", %{conn: conn} do
    put_temp_env(:api_key, nil)
    put_temp_env(:mcp_api_key, "")
    conn = api(conn, :get, "/api/v1/adlists")
    assert json_response(conn, 503) == %{"error" => "api not configured"}
  end

  test "rejects a foreign Origin", %{conn: conn} do
    conn =
      conn
      |> put_req_header("origin", "http://evil.example")
      |> api(:get, "/api/v1/adlists")

    assert json_response(conn, 403) == %{"error" => "origin not allowed"}
  end
end
