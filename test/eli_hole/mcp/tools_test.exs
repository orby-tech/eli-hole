defmodule EliHole.MCP.ToolsTest do
  use EliHole.DataCase, async: false

  alias EliHole.DNS.{Blocklist, Cluster, ClusterManager, Whitelist}
  alias EliHole.MCP.Tools

  defp with_role(role) do
    prev = Application.fetch_env(:eli_hole, :cluster_role)
    Application.put_env(:eli_hole, :cluster_role, role)

    on_exit(fn ->
      case prev do
        {:ok, v} -> Application.put_env(:eli_hole, :cluster_role, v)
        :error -> Application.delete_env(:eli_hole, :cluster_role)
      end
    end)
  end

  # Ephemeral HTTP "slave" that records config pushes.
  defp start_fake_slave(status) do
    test_pid = self()

    plug = fn conn, _ ->
      {:ok, body, conn} = Plug.Conn.read_body(conn)

      send(
        test_pid,
        {:pushed, conn.request_path, Plug.Conn.get_req_header(conn, "x-cluster-key"), body}
      )

      Plug.Conn.send_resp(conn, status, ~s({"status":"ok"}))
    end

    {:ok, pid} = Bandit.start_link(plug: plug, port: 0, ip: :loopback, startup_log: false)
    {:ok, {_ip, port}} = ThousandIsland.listener_info(pid)
    "http://127.0.0.1:#{port}"
  end

  test "every tool has a name, description and object schema" do
    for t <- Tools.list() do
      assert is_binary(t.name) and is_binary(t.description)
      assert t.inputSchema.type == "object"
    end
  end

  test "unknown tool" do
    assert {:error, "unknown tool: nope"} = Tools.call("nope", %{})
  end

  describe "on a master" do
    setup do
      with_role(:master)
      start_supervised!(ClusterManager)
      :ok
    end

    test "add_node registers and pushes config to the slave" do
      url = start_fake_slave(200)

      assert {:ok, %{node: node, push: "ok"}} =
               Tools.call("add_node", %{"name" => "s1", "url" => url, "api_key" => "k1"})

      assert node.status == "online"
      refute Map.has_key?(node, :api_key)
      assert_receive {:pushed, "/api/cluster/config", ["k1"], body}
      assert %{"upstreams" => _} = Jason.decode!(body)
    end

    test "push_config to all reports per-node failure" do
      url = start_fake_slave(500)
      {:ok, _} = Cluster.create_node(%{name: "bad", url: url, api_key: "k"})

      assert {:ok, %{pushed: [%{node: "bad", result: "error: HTTP 500"}]}} =
               Tools.call("push_config", %{})

      assert Cluster.get_node_by_name("bad").status == "offline"
    end

    test "push_config to a named node only" do
      url = start_fake_slave(200)
      {:ok, _} = Cluster.create_node(%{name: "a", url: url, api_key: "ka"})
      {:ok, _} = Cluster.create_node(%{name: "b", url: "http://127.0.0.1:1", api_key: "kb"})

      assert {:ok, %{pushed: [%{node: "a", result: "ok"}]}} =
               Tools.call("push_config", %{"name" => "a"})

      assert_receive {:pushed, "/api/cluster/config", ["ka"], _}
    end

    test "push_config to unknown node" do
      assert {:error, "node not found: ghost"} = Tools.call("push_config", %{"name" => "ghost"})
    end

    test "update_node and remove_node" do
      {:ok, _} = Cluster.create_node(%{name: "n", url: "http://10.0.0.1:4000", api_key: "k"})

      assert {:ok, %{node: %{name: "n2", url: "http://10.0.0.2:4000"}}} =
               Tools.call("update_node", %{
                 "name" => "n",
                 "new_name" => "n2",
                 "url" => "http://10.0.0.2:4000"
               })

      assert {:error, "nothing to update" <> _} = Tools.call("update_node", %{"name" => "n2"})

      assert {:error, "url must be" <> _} =
               Tools.call("update_node", %{"name" => "n2", "url" => "ftp://x"})

      assert {:ok, %{removed: "n2"}} = Tools.call("remove_node", %{"name" => "n2"})
      assert Cluster.list_nodes() == []
    end

    test "cluster_status and get_node_stats include reported stats" do
      {:ok, _} = Cluster.create_node(%{name: "s", url: "http://10.0.0.9:4000", api_key: "k"})
      ClusterManager.receive_stats("s", %{"qps" => 3.5, "total" => 10, "top_domains" => []})
      :sys.get_state(ClusterManager)

      assert {:ok, status} = Tools.call("cluster_status", %{})
      assert status.role == :master
      assert [%{name: "s", stats: %{"qps" => 3.5, "total" => 10}}] = status.nodes
      assert status.nodes_online == 1

      assert {:ok, %{stats: %{"top_domains" => []}}} =
               Tools.call("get_node_stats", %{"name" => "s"})

      assert {:error, "no stats" <> _} = Tools.call("get_node_stats", %{"name" => "x"})
    end

    test "block/unblock and allow/disallow change the replicated config" do
      assert {:ok, %{replicated: true}} =
               Tools.call("block_domain", %{"domain" => " Ads.Example.COM "})

      assert Blocklist.blocked?("ads.example.com")

      assert {:ok, %{allowed: %{domain: "*.example.org"}}} =
               Tools.call("allow_domain", %{"domain" => "example.org", "type" => "wildcard"})

      assert Whitelist.allowed?("sub.example.org")

      {:ok, cfg} = Tools.call("get_config", %{"full" => true})
      assert Enum.any?(cfg.blocklist_entries, &(&1.domain == "ads.example.com"))
      assert cfg.whitelist_entries_count == 1

      assert {:ok, _} = Tools.call("unblock_domain", %{"domain" => "ads.example.com"})
      refute Blocklist.blocked?("ads.example.com")

      assert {:ok, _} =
               Tools.call("disallow_domain", %{"domain" => "example.org", "type" => "wildcard"})

      refute Whitelist.allowed?("sub.example.org")
    end

    test "regex entries keep their case through block/unblock" do
      args = %{"domain" => " ^ads\\D+\\. ", "type" => "regex"}
      assert {:ok, _} = Tools.call("block_domain", args)
      assert Blocklist.blocked?("ads-x.example.com")
      refute Blocklist.blocked?("ads1.example.com")

      assert {:ok, _} = Tools.call("unblock_domain", args)
      refute Blocklist.blocked?("ads-x.example.com")
    end

    test "unblock_domain refuses gravity entries" do
      {:ok, _} =
        Blocklist.create_entry(%{domain: "tracker.test", type: "exact", source: "gravity:1"})

      assert {:error, msg} = Tools.call("unblock_domain", %{"domain" => "tracker.test"})
      assert msg =~ "allow_domain"
      assert Blocklist.blocked?("tracker.test")
    end

    test "validation errors" do
      assert {:error, "missing required argument: domain"} = Tools.call("block_domain", %{})

      assert {:error, "type must be" <> _} =
               Tools.call("block_domain", %{"domain" => "a", "type" => "x"})

      assert {:error, "no exact entry for nope.test"} =
               Tools.call("unblock_domain", %{"domain" => "nope.test"})
    end
  end

  describe "role guards" do
    test "node tools need a master" do
      with_role(:standalone)
      assert {:error, msg} = Tools.call("list_nodes", %{})
      assert msg =~ "not a cluster master"
    end

    test "config edits are refused on a slave" do
      with_role(:slave)
      assert {:error, msg} = Tools.call("block_domain", %{"domain" => "x.test"})
      assert msg =~ "slave"
      refute Blocklist.blocked?("x.test")
    end

    test "slave refusals point at the master URL" do
      with_role(:slave)
      prev = Application.fetch_env(:eli_hole, :cluster_master_url)
      Application.put_env(:eli_hole, :cluster_master_url, "http://master.test:4000")

      on_exit(fn ->
        case prev do
          {:ok, v} -> Application.put_env(:eli_hole, :cluster_master_url, v)
          :error -> Application.delete_env(:eli_hole, :cluster_master_url)
        end
      end)

      assert {:error, msg} = Tools.call("allow_domain", %{"domain" => "y.test"})
      assert msg =~ "make changes on the master at http://master.test:4000"

      assert {:error, msg} = Tools.call("list_nodes", %{})
      assert msg =~ "not a cluster master"
      assert msg =~ "http://master.test:4000"
    end

    test "config edits work standalone, not replicated" do
      with_role(:standalone)
      assert {:ok, %{replicated: false}} = Tools.call("block_domain", %{"domain" => "solo.test"})
    end
  end
end
