defmodule EliHoleWeb.API.EntryControllerTest do
  use EliHoleWeb.ConnCase, async: false

  import EliHoleWeb.APITestHelpers

  alias EliHole.DNS.{Blocklist, Whitelist}

  setup do
    put_temp_env(:api_key, "test-api-key")
    :ok
  end

  for {path, context, predicate} <- [
        {"/api/v1/blocklist", Blocklist, :blocked?},
        {"/api/v1/whitelist", Whitelist, :allowed?}
      ] do
    @path path
    @context context
    @predicate predicate

    describe @path do
      test "CRUD round-trip takes effect in the DNS cache", %{conn: conn} do
        created =
          conn
          |> api(:post, @path, %{domain: " Ads.Example.COM ", comment: "via api"})
          |> json_response(201)

        assert %{
                 "id" => id,
                 "domain" => "ads.example.com",
                 "type" => "exact",
                 "enabled" => true,
                 "comment" => "via api",
                 "source" => "api"
               } = created

        assert apply(@context, @predicate, ["ads.example.com"])
        assert conn |> api(:get, "#{@path}/#{id}") |> json_response(200) == created

        updated =
          conn
          |> api(:patch, "#{@path}/#{id}", %{
            domain: "*.example.com",
            type: "wildcard",
            enabled: true,
            comment: nil,
            source: "hijack"
          })
          |> json_response(200)

        assert %{"domain" => "*.example.com", "type" => "wildcard", "source" => "api"} =
                 updated

        assert updated["comment"] == nil
        assert apply(@context, @predicate, ["deep.sub.example.com"])

        conn |> api(:patch, "#{@path}/#{id}", %{enabled: false}) |> json_response(200)
        refute apply(@context, @predicate, ["deep.sub.example.com"])

        assert conn |> api(:delete, "#{@path}/#{id}") |> response(204)
        assert conn |> api(:get, "#{@path}/#{id}") |> json_response(404)
      end

      test "custom source on create, filters on list", %{conn: conn} do
        %{"id" => id} =
          conn
          |> api(:post, @path, %{domain: "t.example.com", source: "terraform"})
          |> json_response(201)

        conn |> api(:post, @path, %{domain: "t.example.com", type: "regex"}) |> json_response(201)

        assert %{"data" => [%{"id" => ^id, "source" => "terraform"}]} =
                 conn
                 |> api(:get, "#{@path}?domain=t.example.com&type=exact")
                 |> json_response(200)

        assert %{"data" => list} =
                 conn |> api(:get, "#{@path}?domain=t.example.com") |> json_response(200)

        assert length(list) == 2
      end

      test "regex patterns keep their case end-to-end", %{conn: conn} do
        assert %{"domain" => "^ads\\D+\\.example\\.com$", "type" => "regex"} =
                 conn
                 |> api(:post, @path, %{domain: " ^ads\\D+\\.example\\.com$ ", type: "regex"})
                 |> json_response(201)

        assert apply(@context, @predicate, ["ads-x.example.com"])
        refute apply(@context, @predicate, ["ads1.example.com"])
      end

      test "validation and uniqueness errors are 422", %{conn: conn} do
        assert %{"errors" => %{"type" => _}} =
                 conn
                 |> api(:post, @path, %{domain: "x.com", type: "bogus"})
                 |> json_response(422)

        assert %{"errors" => %{"domain" => _}} =
                 conn
                 |> api(:post, @path, %{domain: "(", type: "regex"})
                 |> json_response(422)

        conn |> api(:post, @path, %{domain: "dup.com"}) |> json_response(201)

        assert %{"errors" => %{"domain" => ["has already been taken"]}} =
                 conn |> api(:post, @path, %{domain: "dup.com"}) |> json_response(422)
      end

      test "source cannot spoof gravity or be arbitrary", %{conn: conn} do
        for source <- ["gravity:1", "Terraform", String.duplicate("a", 33), 5] do
          assert %{"errors" => %{"source" => _}} =
                   conn
                   |> api(:post, @path, %{domain: "spoof.example.com", source: source})
                   |> json_response(422)
        end

        assert %{"data" => []} = conn |> api(:get, @path) |> json_response(200)
      end

      test "non-string fields are 422, not 500", %{conn: conn} do
        assert %{"errors" => %{"domain" => _}} =
                 conn |> api(:post, @path, %{domain: 123}) |> json_response(422)

        assert %{"errors" => %{"domain" => _}} =
                 conn |> api(:post, @path, %{domain: %{"a" => 1}}) |> json_response(422)
      end

      test "slave refuses writes", %{conn: conn} do
        put_temp_env(:cluster_role, :slave)
        assert conn |> api(:post, @path, %{domain: "x.com"}) |> json_response(409)
        assert conn |> api(:get, @path) |> json_response(200)
      end
    end
  end

  describe "gravity entries" do
    setup do
      {:ok, entry} =
        Blocklist.create_entry(%{domain: "gravity.example.com", source: "gravity:1"})

      %{entry: entry}
    end

    test "are hidden from the list", %{conn: conn} do
      {:ok, _} = Blocklist.create_entry(%{domain: "manual.example.com"})

      assert %{"data" => [%{"domain" => "manual.example.com", "source" => nil}]} =
               conn |> api(:get, "/api/v1/blocklist") |> json_response(200)
    end

    test "are readable but not writable", %{conn: conn, entry: entry} do
      assert conn |> api(:get, "/api/v1/blocklist/#{entry.id}") |> json_response(200)

      assert %{"error" => "entry comes from an adlist" <> _} =
               conn
               |> api(:patch, "/api/v1/blocklist/#{entry.id}", %{enabled: false})
               |> json_response(409)

      assert conn |> api(:delete, "/api/v1/blocklist/#{entry.id}") |> json_response(409)
      assert Blocklist.blocked?("gravity.example.com")
    end
  end
end
