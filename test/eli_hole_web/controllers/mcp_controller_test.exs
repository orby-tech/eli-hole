defmodule EliHoleWeb.MCPControllerTest do
  use EliHoleWeb.ConnCase, async: false

  @key "test-mcp-key"

  setup do
    prev = Application.fetch_env(:eli_hole, :mcp_api_key)
    Application.put_env(:eli_hole, :mcp_api_key, @key)

    on_exit(fn ->
      case prev do
        {:ok, v} -> Application.put_env(:eli_hole, :mcp_api_key, v)
        :error -> Application.delete_env(:eli_hole, :mcp_api_key)
      end
    end)

    :ok
  end

  defp rpc(conn, body, key \\ @key) do
    conn
    |> put_req_header("authorization", "Bearer #{key}")
    |> put_req_header("content-type", "application/json")
    |> put_req_header("accept", "application/json, text/event-stream")
    |> post("/mcp", Jason.encode!(body))
  end

  describe "auth" do
    test "rejects a wrong token", %{conn: conn} do
      conn = rpc(conn, %{jsonrpc: "2.0", id: 1, method: "ping"}, "nope")
      assert json_response(conn, 401) == %{"error" => "unauthorized"}
    end

    test "rejects a missing token", %{conn: conn} do
      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/mcp", Jason.encode!(%{jsonrpc: "2.0", id: 1, method: "ping"}))

      assert json_response(conn, 401)
    end

    test "is disabled without MCP_API_KEY", %{conn: conn} do
      Application.delete_env(:eli_hole, :mcp_api_key)
      conn = rpc(conn, %{jsonrpc: "2.0", id: 1, method: "ping"})
      assert json_response(conn, 503) == %{"error" => "mcp not configured"}
    end
  end

  describe "JSON-RPC" do
    test "initialize negotiates protocol version", %{conn: conn} do
      conn =
        rpc(conn, %{
          jsonrpc: "2.0",
          id: 1,
          method: "initialize",
          params: %{protocolVersion: "2025-03-26", capabilities: %{}, clientInfo: %{name: "t"}}
        })

      assert %{"id" => 1, "result" => result} = json_response(conn, 200)
      assert result["protocolVersion"] == "2025-03-26"
      assert result["capabilities"]["tools"]
      assert result["serverInfo"]["name"] == "eli-hole"
    end

    test "unknown protocol version falls back to latest", %{conn: conn} do
      conn =
        rpc(conn, %{
          jsonrpc: "2.0",
          id: 1,
          method: "initialize",
          params: %{protocolVersion: "1999"}
        })

      assert json_response(conn, 200)["result"]["protocolVersion"] == "2025-06-18"
    end

    test "notifications get 202 with empty body", %{conn: conn} do
      conn = rpc(conn, %{jsonrpc: "2.0", method: "notifications/initialized"})
      assert response(conn, 202) == ""
    end

    test "tools/list returns the catalogue", %{conn: conn} do
      conn = rpc(conn, %{jsonrpc: "2.0", id: 2, method: "tools/list"})
      names = json_response(conn, 200)["result"]["tools"] |> Enum.map(& &1["name"])
      assert "cluster_status" in names
      assert "push_config" in names
      assert "block_domain" in names
    end

    test "tools/call returns text content", %{conn: conn} do
      conn =
        rpc(conn, %{
          jsonrpc: "2.0",
          id: 3,
          method: "tools/call",
          params: %{name: "cluster_status", arguments: %{}}
        })

      assert %{"content" => [%{"type" => "text", "text" => text}], "isError" => false} =
               json_response(conn, 200)["result"]

      assert %{"role" => "standalone"} = Jason.decode!(text)
    end

    test "tool errors are reported with isError", %{conn: conn} do
      conn =
        rpc(conn, %{jsonrpc: "2.0", id: 4, method: "tools/call", params: %{name: "list_nodes"}})

      assert %{"isError" => true, "content" => [%{"text" => text}]} =
               json_response(conn, 200)["result"]

      assert text =~ "not a cluster master"
    end

    test "unknown method is -32601", %{conn: conn} do
      conn = rpc(conn, %{jsonrpc: "2.0", id: 5, method: "nope"})
      assert json_response(conn, 200)["error"]["code"] == -32_601
    end

    test "batch requests skip notifications", %{conn: conn} do
      conn =
        rpc(conn, [
          %{jsonrpc: "2.0", id: 1, method: "ping"},
          %{jsonrpc: "2.0", method: "notifications/initialized"},
          %{jsonrpc: "2.0", id: 2, method: "ping"}
        ])

      assert [%{"id" => 1, "result" => %{}}, %{"id" => 2}] = json_response(conn, 200)
    end

    test "malformed messages are -32600/-32602, never 500", %{conn: conn} do
      assert [%{"error" => %{"code" => -32_600}}, %{"error" => %{"code" => -32_600}}] =
               conn |> rpc([1, %{jsonrpc: "2.0", id: 9, method: 5}]) |> json_response(200)

      assert %{"error" => %{"code" => -32_602}} =
               build_conn()
               |> rpc(%{jsonrpc: "2.0", id: 1, method: "initialize", params: [1]})
               |> json_response(200)

      assert %{"error" => %{"code" => -32_602}} =
               build_conn()
               |> rpc(%{jsonrpc: "2.0", id: 1, method: "tools/call", params: %{}})
               |> json_response(200)

      assert build_conn() |> rpc(%{foo: 1}) |> json_response(400)
    end

    test "batch of notifications/responses is 202", %{conn: conn} do
      conn =
        rpc(conn, [
          %{jsonrpc: "2.0", method: "notifications/initialized"},
          %{jsonrpc: "2.0", id: 7, result: %{}}
        ])

      assert response(conn, 202) == ""
    end

    test "foreign Origin is rejected, same-host Origin allowed", %{conn: conn} do
      assert conn
             |> put_req_header("origin", "http://evil.example")
             |> rpc(%{jsonrpc: "2.0", id: 1, method: "ping"})
             |> json_response(403)

      assert build_conn()
             |> put_req_header("origin", "http://www.example.com")
             |> rpc(%{jsonrpc: "2.0", id: 1, method: "ping"})
             |> json_response(200)
    end

    test "token without Bearer prefix is rejected", %{conn: conn} do
      conn =
        conn
        |> put_req_header("authorization", @key)
        |> put_req_header("content-type", "application/json")
        |> post("/mcp", Jason.encode!(%{jsonrpc: "2.0", id: 1, method: "ping"}))

      assert json_response(conn, 401)
    end

    test "DELETE is 405", %{conn: conn} do
      conn = conn |> put_req_header("authorization", "Bearer #{@key}") |> delete("/mcp")
      assert json_response(conn, 405)
    end

    test "GET is 405", %{conn: conn} do
      conn = conn |> put_req_header("authorization", "Bearer #{@key}") |> get("/mcp")
      assert json_response(conn, 405)
    end
  end
end
