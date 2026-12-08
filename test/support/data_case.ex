defmodule EliHole.DataCase do
  @moduledoc """
  This module defines the setup for tests requiring
  access to the application's data layer.

  You may define functions here to be used as helpers in
  your tests.

  Finally, if the test case interacts with the database,
  we enable the SQL sandbox, so changes done to the database
  are reverted at the end of every test. If you are using
  PostgreSQL, you can even run database tests asynchronously
  by setting `use EliHole.DataCase, async: true`, although
  this option is not recommended for other databases.
  """

  use ExUnit.CaseTemplate

  alias EliHole.DNS.{Blocklist, Gravity, PauseControl}

  using do
    quote do
      alias EliHole.Repo

      import Ecto
      import Ecto.Changeset
      import Ecto.Query
      import EliHole.DataCase
    end
  end

  setup tags do
    EliHole.DataCase.setup_sandbox(tags)
    :ok
  end

  @doc """
  Sets up the sandbox based on the test tags.
  """
  def setup_sandbox(tags) do
    pid = Ecto.Adapters.SQL.Sandbox.start_owner!(EliHole.Repo, shared: not tags[:async])
    on_exit(fn -> Ecto.Adapters.SQL.Sandbox.stop_owner(pid) end)

    # on_exit callbacks run in reverse order, so this runs BEFORE the owner is
    # stopped (and after the test's own on_exit callbacks). Async tests get no
    # drain, so they must not trigger Gravity casts or touch PauseControl.
    if not tags[:async], do: on_exit(&reset_global_dns_state/0)
  end

  # App-wide singletons outlive a test, and the SQL sandbox can't roll back
  # their ETS state or the work still queued in their mailboxes:
  #
  #   * `Gravity.update_now/0` is a cast (LiveView/MCP/cluster import trigger it
  #     and return immediately). Left running past the test, it queries through
  #     a dead sandbox owner and crashes Gravity and Blocklist mid-reload — the
  #     restarted Blocklist recreates empty ETS tables and reloads into whichever
  #     test runs next.
  #   * A pause set by a test (e.g. a dashboard click) stays in PauseControl's
  #     ETS, so every later blocklist test resolves its "blocked" domain upstream.
  #
  # Drain the mailboxes (`:sys.get_state` returns only after every message
  # queued before it is handled; Gravity first, since it calls into Blocklist)
  # while the sandbox is still alive, and clear any leaked pause.
  @drain_timeout 30_000

  defp reset_global_dns_state do
    for name <- [Gravity, Blocklist],
        pid = Process.whereis(name) do
      :sys.get_state(pid, @drain_timeout)
    end

    if PauseControl.paused?(), do: PauseControl.resume()
  end

  @doc """
  A helper that transforms changeset errors into a map of messages.

      assert {:error, changeset} = Accounts.create_user(%{password: "short"})
      assert "password is too short" in errors_on(changeset).password
      assert %{password: ["password is too short"]} = errors_on(changeset)

  """
  def errors_on(changeset) do
    Ecto.Changeset.traverse_errors(changeset, fn {message, opts} ->
      Regex.replace(~r"%{(\w+)}", message, fn _, key ->
        opts |> Keyword.get(String.to_existing_atom(key), key) |> to_string()
      end)
    end)
  end
end
