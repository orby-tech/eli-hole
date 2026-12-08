defmodule EliHoleWeb.API.AdlistControllerTest do
  use EliHoleWeb.ConnCase, async: false

  import EliHoleWeb.APITestHelpers

  alias EliHole.DNS.{Adlists, Blocklist}

  @url "https://lists.example.com/hosts.txt"

  setup do
    put_temp_env(:api_key, "test-api-key")
    :ok
  end

  test "create, show, list, update, delete", %{conn: conn} do
    created =
      conn
      |> api(:post, "/api/v1/adlists", %{address: @url, comment: "main list"})
      |> json_response(201)

    assert %{
             "id" => id,
             "address" => @url,
             "enabled" => true,
             "comment" => "main list",
             "domain_count" => 0,
             "last_updated_at" => nil
           } = created

    assert conn |> api(:get, "/api/v1/adlists/#{id}") |> json_response(200) == created

    assert %{"data" => [%{"id" => ^id}]} =
             conn
             |> api(:get, "/api/v1/adlists?address=#{URI.encode_www_form(@url)}")
             |> json_response(200)

    assert %{"data" => []} =
             conn |> api(:get, "/api/v1/adlists?address=https://other") |> json_response(200)

    updated =
      conn
      |> api(:patch, "/api/v1/adlists/#{id}", %{enabled: false, comment: nil})
      |> json_response(200)

    assert %{"enabled" => false, "comment" => nil, "address" => @url} = updated

    assert conn |> api(:delete, "/api/v1/adlists/#{id}") |> response(204)
    assert Adlists.get(id) == nil
    assert conn |> api(:get, "/api/v1/adlists/#{id}") |> json_response(404)
  end

  test "delete removes the adlist's gravity entries", %{conn: conn} do
    {:ok, adlist} = Adlists.create(%{address: @url})

    {:ok, _} =
      Blocklist.create_entry(%{domain: "ads.example.com", source: "gravity:#{adlist.id}"})

    assert Blocklist.blocked?("ads.example.com")
    assert conn |> api(:delete, "/api/v1/adlists/#{adlist.id}") |> response(204)
    refute Blocklist.blocked?("ads.example.com")
  end

  test "validation errors are 422", %{conn: conn} do
    conn1 = api(conn, :post, "/api/v1/adlists", %{address: "ftp://nope"})
    assert %{"errors" => %{"address" => [_]}} = json_response(conn1, 422)

    {:ok, _} = Adlists.create(%{address: @url})
    conn2 = api(conn, :post, "/api/v1/adlists", %{address: @url})
    assert %{"errors" => %{"address" => ["has already been taken"]}} = json_response(conn2, 422)
  end

  test "server-owned fields are ignored on write", %{conn: conn} do
    created =
      conn
      |> api(:post, "/api/v1/adlists", %{address: @url, domain_count: 99})
      |> json_response(201)

    assert created["domain_count"] == 0
  end

  test "unknown or malformed ids are 404", %{conn: conn} do
    assert conn |> api(:get, "/api/v1/adlists/999999") |> json_response(404)
    assert conn |> api(:get, "/api/v1/adlists/abc") |> json_response(404)
    assert conn |> api(:patch, "/api/v1/adlists/999999", %{enabled: false}) |> json_response(404)
    assert conn |> api(:delete, "/api/v1/adlists/-1") |> json_response(404)
  end

  test "writes are refused on a slave, reads allowed", %{conn: conn} do
    {:ok, adlist} = Adlists.create(%{address: @url})
    put_temp_env(:cluster_role, :slave)

    assert %{"error" => "this instance is a slave" <> _} =
             conn
             |> api(:post, "/api/v1/adlists", %{address: "https://x.example/l"})
             |> json_response(409)

    assert conn |> api(:delete, "/api/v1/adlists/#{adlist.id}") |> json_response(409)
    assert conn |> api(:get, "/api/v1/adlists/#{adlist.id}") |> json_response(200)
  end
end
