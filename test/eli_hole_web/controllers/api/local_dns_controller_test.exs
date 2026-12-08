defmodule EliHoleWeb.API.LocalDNSControllerTest do
  use EliHoleWeb.ConnCase, async: false

  import EliHoleWeb.APITestHelpers

  alias EliHole.DNS.LocalDNS

  @path "/api/v1/local-dns"

  setup do
    put_temp_env(:api_key, "test-api-key")
    :ok
  end

  test "CRUD round-trip takes effect in the local DNS cache", %{conn: conn} do
    created =
      conn
      |> api(:post, @path, %{domain: " NAS.Api-Test.LAN ", target: "192.168.1.10", comment: "nas"})
      |> json_response(201)

    assert %{
             "id" => id,
             "domain" => "nas.api-test.lan",
             "type" => "A",
             "target" => "192.168.1.10",
             "enabled" => true,
             "comment" => "nas"
           } = created

    assert {:ok, "192.168.1.10"} = LocalDNS.lookup("nas.api-test.lan", "A")
    assert conn |> api(:get, "#{@path}/#{id}") |> json_response(200) == created

    updated =
      conn
      |> api(:patch, "#{@path}/#{id}", %{type: "CNAME", target: "nas.example.com", comment: nil})
      |> json_response(200)

    assert %{"type" => "CNAME", "target" => "nas.example.com", "comment" => nil} = updated
    assert :miss = LocalDNS.lookup("nas.api-test.lan", "A")
    assert {:ok, "nas.example.com"} = LocalDNS.lookup("nas.api-test.lan", "CNAME")

    conn |> api(:patch, "#{@path}/#{id}", %{enabled: false}) |> json_response(200)
    assert :miss = LocalDNS.lookup("nas.api-test.lan", "CNAME")

    assert conn |> api(:delete, "#{@path}/#{id}") |> response(204)
    assert conn |> api(:get, "#{@path}/#{id}") |> json_response(404)
    assert conn |> api(:delete, "#{@path}/#{id}") |> json_response(404)
  end

  test "list filters by domain and type", %{conn: conn} do
    %{"id" => a_id} =
      conn
      |> api(:post, @path, %{domain: "dual.api-test.lan", target: "10.0.0.1"})
      |> json_response(201)

    conn
    |> api(:post, @path, %{domain: "dual.api-test.lan", type: "AAAA", target: "fd00::1"})
    |> json_response(201)

    conn
    |> api(:post, @path, %{domain: "other.api-test.lan", target: "10.0.0.2"})
    |> json_response(201)

    assert %{"data" => [%{"id" => ^a_id}]} =
             conn
             |> api(:get, "#{@path}?domain=Dual.api-test.lan&type=A")
             |> json_response(200)

    assert %{"data" => list} =
             conn |> api(:get, "#{@path}?domain=dual.api-test.lan") |> json_response(200)

    assert length(list) == 2
    assert %{"data" => all} = conn |> api(:get, @path) |> json_response(200)
    assert length(all) == 3
  end

  test "validation and uniqueness errors are 422 under API field names", %{conn: conn} do
    assert %{"errors" => %{"type" => _}} =
             conn
             |> api(:post, @path, %{domain: "x.api-test.lan", type: "MX", target: "1.2.3.4"})
             |> json_response(422)

    assert %{"errors" => %{"type" => _}} =
             conn
             |> api(:post, @path, %{domain: "x.api-test.lan", type: nil, target: "1.2.3.4"})
             |> json_response(422)

    assert %{"errors" => %{"target" => ["must be a valid IPv4 address"]}} =
             conn
             |> api(:post, @path, %{domain: "x.api-test.lan", target: "fd00::1"})
             |> json_response(422)

    assert %{"errors" => %{"domain" => _, "target" => _}} =
             conn |> api(:post, @path, %{}) |> json_response(422)

    assert %{"errors" => %{"domain" => _}} =
             conn
             |> api(:post, @path, %{domain: 123, target: "1.2.3.4"})
             |> json_response(422)

    conn
    |> api(:post, @path, %{domain: "dup.api-test.lan", target: "1.2.3.4"})
    |> json_response(201)

    assert %{"errors" => %{"domain" => ["has already been taken"]}} =
             conn
             |> api(:post, @path, %{domain: "dup.api-test.lan", target: "5.6.7.8"})
             |> json_response(422)
  end

  test "unknown or malformed id is 404", %{conn: conn} do
    assert conn |> api(:get, "#{@path}/999999") |> json_response(404)
    assert conn |> api(:get, "#{@path}/abc") |> json_response(404)
    assert conn |> api(:patch, "#{@path}/0", %{enabled: false}) |> json_response(404)
  end

  test "slave refuses writes, reads still work", %{conn: conn} do
    put_temp_env(:cluster_role, :slave)

    assert conn
           |> api(:post, @path, %{domain: "s.api-test.lan", target: "1.2.3.4"})
           |> json_response(409)

    assert conn |> api(:patch, "#{@path}/1", %{enabled: false}) |> json_response(409)
    assert conn |> api(:delete, "#{@path}/1") |> json_response(409)
    assert %{"data" => []} = conn |> api(:get, @path) |> json_response(200)
  end

  test "requires the API key", %{conn: conn} do
    assert conn |> api(:get, @path, nil, "wrong") |> json_response(401)
  end
end
