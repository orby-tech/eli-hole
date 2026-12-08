defmodule EliHoleWeb.SlaveReadOnlyTest do
  # Mutates global app env (:cluster_role / :cluster_master_url) → not async.
  use EliHoleWeb.ConnCase, async: false

  import Phoenix.LiveViewTest

  alias EliHole.DNS.{Adlist, BlocklistEntry, LocalRecord, Provider, WhitelistEntry}
  alias EliHole.Repo

  @master "http://master.test:4000"

  setup :register_and_log_in_admin

  defp put_env(key, value) do
    prev = Application.fetch_env(:eli_hole, key)
    Application.put_env(:eli_hole, key, value)

    on_exit(fn ->
      case prev do
        {:ok, v} -> Application.put_env(:eli_hole, key, v)
        :error -> Application.delete_env(:eli_hole, key)
      end
    end)
  end

  defp count(schema), do: Repo.aggregate(schema, :count)

  describe "on a slave" do
    setup do
      put_env(:cluster_role, :slave)
      put_env(:cluster_master_url, @master)
      :ok
    end

    test "blocklist: banner, disabled form, write events refused", %{conn: conn} do
      {:ok, view, _html} = live(conn, ~p"/admin/blocklist")

      assert has_element?(view, "#slave-read-only-banner a[href='#{@master}']")
      assert has_element?(view, "#add-entry-form button[type=submit][disabled]")

      html = render_hook(view, "add_entry", %{"blocklist_entry" => %{"domain" => "x.test"}})
      assert html =~ "make changes on the master at #{@master}"

      render_hook(view, "import", %{"import_text" => "a.test\nb.test"})
      assert count(BlocklistEntry) == 0

      # Read-only events still work.
      assert render_hook(view, "search", %{"query" => "x"}) =~ "Blocklist"
    end

    test "whitelist write events refused", %{conn: conn} do
      {:ok, view, _html} = live(conn, ~p"/admin/whitelist")
      assert has_element?(view, "#slave-read-only-banner")

      html = render_hook(view, "add_entry", %{"whitelist_entry" => %{"domain" => "ok.test"}})
      assert html =~ @master
      render_hook(view, "import", %{"import_text" => "ok.test"})
      assert count(WhitelistEntry) == 0
    end

    test "gravity adlist edits refused", %{conn: conn} do
      {:ok, view, _html} = live(conn, ~p"/admin/gravity")

      html = render_hook(view, "add_adlist", %{"adlist" => %{"address" => "https://a.test/h"}})
      assert html =~ @master
      assert count(Adlist) == 0
    end

    test "local DNS edits refused", %{conn: conn} do
      {:ok, view, _html} = live(conn, ~p"/admin/local-dns")

      html =
        render_hook(view, "add_record", %{
          "local_record" => %{"domain" => "nas.lan", "type" => "A", "value" => "10.0.0.2"}
        })

      assert html =~ @master
      assert count(LocalRecord) == 0
    end

    test "settings: replicated settings refused", %{conn: conn} do
      {:ok, view, _html} = live(conn, ~p"/admin/settings")
      assert has_element?(view, "#slave-read-only-banner")

      before = count(Provider)
      assert render_hook(view, "add_upstream", %{"upstream" => "9.9.9.9:53"}) =~ @master
      assert render_hook(view, "set_ttl", %{"ttl" => "7"}) =~ @master
      assert count(Provider) == before
    end

    # Every guarded event on every page is refused (catches guard-list typos).
    for {path, events} <- [
          {"/admin/blocklist", ~w(add_entry toggle_entry delete_entry import)},
          {"/admin/whitelist", ~w(add_entry toggle_entry delete_entry import)},
          {"/admin/gravity", ~w(add_adlist toggle_adlist delete_adlist)},
          {"/admin/local-dns", ~w(add_record toggle_record delete_record import)},
          {"/admin/settings",
           ~w(set_ttl toggle_preset add_upstream remove_upstream import_teleporter)}
        ] do
      test "#{path} refuses #{Enum.join(events, ", ")}", %{conn: conn} do
        {:ok, view, _html} = live(conn, unquote(path))

        for event <- unquote(events) do
          html = render_hook(view, event, %{"id" => "0"})
          assert html =~ "make changes on the master at #{@master}", "#{event} not refused"
        end
      end
    end

    test "node-local settings stay editable", %{conn: conn} do
      {:ok, view, _html} = live(conn, ~p"/admin/settings")
      refute render_hook(view, "flush_cache", %{}) =~ "make changes on the master"
      refute render_hook(view, "toggle_dnssec_enforce", %{}) =~ "make changes on the master"
      # Restore the default.
      render_hook(view, "toggle_dnssec_enforce", %{})
    end

    test "missing CLUSTER_MASTER_URL is reported", %{conn: conn} do
      put_env(:cluster_master_url, nil)
      {:ok, view, _html} = live(conn, ~p"/admin/blocklist")

      assert render_hook(view, "add_entry", %{"blocklist_entry" => %{"domain" => "x.test"}}) =~
               "CLUSTER_MASTER_URL is not set"
    end
  end

  test "standalone node is writable, no banner", %{conn: conn} do
    {:ok, view, _html} = live(conn, ~p"/admin/blocklist")

    refute has_element?(view, "#slave-read-only-banner")
    refute has_element?(view, "#add-entry-form button[type=submit][disabled]")
  end
end
