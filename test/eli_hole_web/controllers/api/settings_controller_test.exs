defmodule EliHoleWeb.API.SettingsControllerTest do
  use EliHoleWeb.ConnCase, async: false

  import EliHoleWeb.APITestHelpers

  alias EliHole.DNS.{Cache, Providers}

  @path "/api/v1/settings"

  setup do
    put_temp_env(:api_key, "test-api-key")

    # Upstreams and TTL live in global ETS shared across tests: restore them.
    # (DB rows roll back with the sandbox; write ETS directly on exit.)
    prev_ttl = Cache.get_ttl()
    prev_upstreams = Cache.get_upstreams()

    on_exit(fn ->
      :ets.insert(:dns_cache_settings, {:ttl, prev_ttl})
      Cache.set_upstreams(prev_upstreams)
    end)

    :ok
  end

  test "GET returns the effective replicated settings", %{conn: conn} do
    Cache.set_upstreams([{{9, 9, 9, 9}, 53}, {{0x2620, 0xFE, 0, 0, 0, 0, 0, 0xFE}, 5353}])
    :ets.insert(:dns_cache_settings, {:ttl, 120})

    assert conn |> api(:get, @path) |> json_response(200) == %{
             "upstreams" => ["9.9.9.9:53", "[2620:fe::fe]:5353"],
             "cache_ttl" => 120
           }
  end

  test "PATCH replaces the upstream list in order and persists it", %{conn: conn} do
    {:ok, _} = Providers.create(%{"name" => "Keep", "ip" => "1.1.1.1", "port" => 53})
    {:ok, _} = Providers.create(%{"name" => "Drop", "ip" => "8.8.8.8", "port" => 53})

    {:ok, _} =
      Providers.create(%{"name" => "Off", "ip" => "9.9.9.9", "port" => 53, "enabled" => false})

    Cache.load_upstreams_from_db()
    Phoenix.PubSub.subscribe(EliHole.PubSub, "dns:cache_settings")

    body =
      conn
      |> api(:patch, @path, %{upstreams: ["[2606:4700:4700::1111]:53", "9.9.9.9", "1.1.1.1:53"]})
      |> json_response(200)

    assert body["upstreams"] == ["[2606:4700:4700::1111]:53", "9.9.9.9:53", "1.1.1.1:53"]
    assert_receive {:upstreams_changed, _}

    rows = Providers.list_all()

    assert Enum.map(rows, &{&1.ip, &1.port, &1.enabled, &1.position}) ==
             [
               {"2606:4700:4700::1111", 53, true, 1},
               {"9.9.9.9", 53, true, 2},
               {"1.1.1.1", 53, true, 3}
             ]

    assert Enum.find(rows, &(&1.ip == "1.1.1.1")).name == "Keep"

    # Same list again is a no-op (no reload/broadcast → no cluster push).
    conn |> api(:patch, @path, %{upstreams: body["upstreams"]}) |> json_response(200)
    refute_receive {:upstreams_changed, _}, 100
  end

  test "PATCH cache_ttl only touches the TTL", %{conn: conn} do
    before = conn |> api(:get, @path) |> json_response(200)

    assert %{"cache_ttl" => 0} =
             body = conn |> api(:put, @path, %{cache_ttl: 0}) |> json_response(200)

    assert body["upstreams"] == before["upstreams"]
    assert Cache.get_ttl() == 0
    assert EliHole.Repo.get_by(EliHole.DNS.Setting, key: "ttl").value == "0"
  end

  test "invalid values are 422 and nothing is applied", %{conn: conn} do
    before = conn |> api(:get, @path) |> json_response(200)

    for {body, field} <- [
          {%{upstreams: []}, "upstreams"},
          {%{upstreams: "1.1.1.1"}, "upstreams"},
          {%{upstreams: ["1.1.1.1", "1.1.1.1:53"]}, "upstreams"},
          {%{upstreams: ["dns.google"]}, "upstreams"},
          {%{upstreams: ["1.1.1.1:0"]}, "upstreams"},
          {%{upstreams: [53]}, "upstreams"},
          {%{cache_ttl: -1}, "cache_ttl"},
          {%{cache_ttl: "300"}, "cache_ttl"},
          {%{cache_ttl: 1.5}, "cache_ttl"}
        ] do
      assert %{"errors" => %{^field => [_]}} =
               conn |> api(:patch, @path, body) |> json_response(422)
    end

    # One bad field rejects the whole request.
    assert %{"errors" => errors} =
             conn
             |> api(:patch, @path, %{upstreams: ["4.4.4.4"], cache_ttl: -5})
             |> json_response(422)

    assert Map.keys(errors) == ["cache_ttl"]
    assert conn |> api(:get, @path) |> json_response(200) == before
  end

  test "slave refuses writes, reads still work", %{conn: conn} do
    put_temp_env(:cluster_role, :slave)
    assert conn |> api(:patch, @path, %{cache_ttl: 60}) |> json_response(409)
    assert conn |> api(:get, @path) |> json_response(200)
  end
end
