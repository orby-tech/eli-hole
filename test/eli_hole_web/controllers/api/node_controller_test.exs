defmodule EliHoleWeb.API.NodeControllerTest do
  use EliHoleWeb.ConnCase, async: false

  import EliHoleWeb.APITestHelpers

  alias EliHole.DNS.Cluster

  @path "/api/v1/nodes"

  setup do
    put_temp_env(:api_key, "test-api-key")
    put_temp_env(:cluster_role, :master)
    :ok
  end

  # Ephemeral HTTP "slave" that reports config pushes to the test process.
  defp start_fake_slave do
    test_pid = self()

    plug = fn conn, _ ->
      send(
        test_pid,
        {:pushed, conn.request_path, Plug.Conn.get_req_header(conn, "x-cluster-key")}
      )

      Plug.Conn.send_resp(conn, 200, ~s({"status":"ok"}))
    end

    pid = start_supervised!({Bandit, plug: plug, port: 0, ip: :loopback, startup_log: false})
    {:ok, {_ip, port}} = ThousandIsland.listener_info(pid)
    "http://127.0.0.1:#{port}"
  end

  # The API pushes config in a background task; wait for it so it neither
  # outlives the sandbox owner nor races the assertions.
  defp await_pushes do
    for pid <- Task.Supervisor.children(EliHole.TaskSupervisor) do
      ref = Process.monitor(pid)
      assert_receive {:DOWN, ^ref, :process, ^pid, _}, 5_000
    end

    :ok
  end

  test "CRUD round-trip; api_key is write-only; create and key change push config",
       %{conn: conn} do
    url = start_fake_slave()

    created =
      conn
      |> api(:post, @path, %{name: "slave-a", url: url, api_key: "k1", status: "online"})
      |> json_response(201)

    assert %{"id" => id, "name" => "slave-a", "url" => ^url, "status" => "pending"} = created
    refute Map.has_key?(created, "api_key")
    assert_receive {:pushed, "/api/cluster/config", ["k1"]}, 5_000
    await_pushes()

    assert Cluster.get_node(id).api_key == "k1"
    assert Cluster.get_node(id).status == "online"

    shown = conn |> api(:get, "#{@path}/#{id}") |> json_response(200)
    assert %{"id" => ^id, "name" => "slave-a", "status" => "online"} = shown
    refute Map.has_key?(shown, "api_key")

    assert %{"data" => [%{"id" => ^id}]} =
             conn |> api(:get, "#{@path}?name=slave-a") |> json_response(200)

    assert %{"data" => []} = conn |> api(:get, "#{@path}?name=nope") |> json_response(200)

    # Rename only: no push.
    renamed = conn |> api(:patch, "#{@path}/#{id}", %{name: "slave-b"}) |> json_response(200)
    assert %{"name" => "slave-b", "url" => ^url} = renamed
    refute_receive {:pushed, _, _}, 100

    # New key: pushed with the new key.
    conn |> api(:patch, "#{@path}/#{id}", %{api_key: "k2"}) |> json_response(200)
    assert_receive {:pushed, "/api/cluster/config", ["k2"]}, 5_000
    await_pushes()
    assert Cluster.get_node(id).api_key == "k2"

    assert conn |> api(:delete, "#{@path}/#{id}") |> response(204)
    assert Cluster.get_node(id) == nil
    assert conn |> api(:get, "#{@path}/#{id}") |> json_response(404)
    assert conn |> api(:delete, "#{@path}/#{id}") |> json_response(404)
  end

  test "creating an already registered name is 409 with the existing id", %{conn: conn} do
    # A slave that registered itself on startup.
    {:ok, node} = Cluster.register_or_update("auto", "http://auto.test:4000", "k")

    assert %{"id" => id, "error" => msg} =
             conn
             |> api(:post, @path, %{name: "auto", url: "http://other.test:4000", api_key: "x"})
             |> json_response(409)

    assert id == node.id
    assert msg =~ "already registered"
    assert Cluster.get_node(node.id).url == "http://auto.test:4000"
  end

  test "validation errors are 422", %{conn: conn} do
    assert %{"errors" => %{"name" => _, "url" => _, "api_key" => _}} =
             conn |> api(:post, @path, %{}) |> json_response(422)

    assert %{"errors" => %{"url" => ["must be an HTTP(S) URL"]}} =
             conn
             |> api(:post, @path, %{name: "n", url: "ftp://x", api_key: "k"})
             |> json_response(422)

    assert %{"errors" => %{"api_key" => _}} =
             conn
             |> api(:post, @path, %{name: "n", url: "http://n.test", api_key: "  "})
             |> json_response(422)

    assert %{"errors" => %{"name" => _}} =
             conn
             |> api(:post, @path, %{name: 123, url: "http://n.test", api_key: "k"})
             |> json_response(422)

    {:ok, a} = Cluster.create_node(%{name: "a", url: "http://a.test", api_key: "k"})
    {:ok, _} = Cluster.create_node(%{name: "b", url: "http://b.test", api_key: "k"})

    assert %{"errors" => %{"name" => ["has already been taken"]}} =
             conn |> api(:patch, "#{@path}/#{a.id}", %{name: "b"}) |> json_response(422)

    assert %{"errors" => %{"url" => ["has already been taken"]}} =
             conn
             |> api(:patch, "#{@path}/#{a.id}", %{url: "http://b.test"})
             |> json_response(422)

    assert %{"errors" => %{"api_key" => _}} =
             conn |> api(:patch, "#{@path}/#{a.id}", %{api_key: nil}) |> json_response(422)
  end

  test "unknown or malformed id is 404", %{conn: conn} do
    assert conn |> api(:get, "#{@path}/999999") |> json_response(404)
    assert conn |> api(:get, "#{@path}/abc") |> json_response(404)
    assert conn |> api(:patch, "#{@path}/0", %{name: "x"}) |> json_response(404)
  end

  test "a slave refuses every action with 409 and the master URL", %{conn: conn} do
    put_temp_env(:cluster_role, :slave)
    put_temp_env(:cluster_master_url, "http://master.test:4000")

    assert %{"master_url" => "http://master.test:4000", "error" => msg} =
             conn |> api(:get, @path) |> json_response(409)

    assert msg =~ "slave"

    assert conn
           |> api(:post, @path, %{name: "n", url: "http://n.test", api_key: "k"})
           |> json_response(409)

    assert conn |> api(:get, "#{@path}/1") |> json_response(409)
    assert conn |> api(:patch, "#{@path}/1", %{name: "x"}) |> json_response(409)
    assert conn |> api(:delete, "#{@path}/1") |> json_response(409)
    assert Cluster.list_nodes() == []
  end

  test "a standalone instance refuses with 409", %{conn: conn} do
    put_temp_env(:cluster_role, :standalone)

    assert %{"error" => msg} = conn |> api(:get, @path) |> json_response(409)
    assert msg =~ "INSTANCE_ROLE=master"
  end

  test "requires the API key", %{conn: conn} do
    assert conn |> api(:get, @path, nil, "wrong") |> json_response(401)
  end
end
