defmodule EliHole.DNS.Gravity do
  use GenServer

  import Ecto.Query

  alias EliHole.Repo
  alias EliHole.DNS.{Adlists, Blocklist, BlocklistEntry}

  require Logger

  @default_interval_hours 24
  @default_initial_delay 60_000

  def start_link(opts) do
    GenServer.start_link(__MODULE__, opts, name: __MODULE__)
  end

  def update_now do
    GenServer.cast(__MODULE__, :update)
  end

  def update_sync do
    GenServer.call(__MODULE__, :update, :infinity)
  end

  def status do
    GenServer.call(__MODULE__, :status)
  end

  # --- GenServer ---

  # `:initial_update_delay` (ms) — first scheduled update after boot; the
  # 24h cycle starts from it. `:infinity`/`nil` disables scheduling entirely
  # (test env: a timer firing mid-suite would query through a dead sandbox
  # owner). Init opts override `config :eli_hole, EliHole.DNS.Gravity`.
  @impl true
  def init(opts) do
    config = Application.get_env(:eli_hole, __MODULE__, [])

    delay =
      Keyword.get(
        opts,
        :initial_update_delay,
        Keyword.get(config, :initial_update_delay, @default_initial_delay)
      )

    {:ok,
     %{
       last_update: nil,
       updating: false,
       last_result: nil,
       timer: schedule_update(delay)
     }}
  end

  @impl true
  def handle_cast(:update, %{updating: true} = state) do
    {:noreply, state}
  end

  def handle_cast(:update, state) do
    {:noreply, do_update(state)}
  end

  @impl true
  def handle_call(:update, _from, %{updating: true} = state) do
    {:reply, {:error, :already_updating}, state}
  end

  def handle_call(:update, _from, state) do
    new_state = do_update(state)
    {:reply, {:ok, new_state.last_result}, new_state}
  end

  @impl true
  def handle_call(:status, _from, state) do
    {:reply, Map.delete(state, :timer), state}
  end

  @impl true
  def handle_info(:scheduled_update, %{updating: true} = state) do
    {:noreply, %{state | timer: schedule_update(@default_interval_hours * 3_600_000)}}
  end

  def handle_info(:scheduled_update, state) do
    new_state = do_update(state)
    {:noreply, %{new_state | timer: schedule_update(@default_interval_hours * 3_600_000)}}
  end

  defp schedule_update(delay) when delay in [nil, :infinity], do: nil

  defp schedule_update(delay) when is_integer(delay) and delay >= 0,
    do: Process.send_after(self(), :scheduled_update, delay)

  defp do_update(state) do
    broadcast_status(:updating)
    state = %{state | updating: true}

    adlists = Adlists.list_enabled()

    if adlists == [] do
      # Nothing to download, so nothing can fail: drop rows of removed lists.
      delete_orphaned_entries()
      Blocklist.flush_cache()
      broadcast_status(:idle)
      %{state | updating: false, last_result: %{total: 0, lists: 0}}
    else
      results =
        adlists
        |> Task.async_stream(
          &download_and_import/1,
          timeout: :infinity,
          max_concurrency: 4
        )
        |> Enum.map(fn
          {:ok, result} -> result
          {:exit, reason} -> {:error, inspect(reason)}
        end)

      total =
        Enum.reduce(results, 0, fn
          {:ok, count}, acc -> acc + count
          _, acc -> acc
        end)

      # Only after a clean run: an orphan may be the sole holder of a domain that
      # a failed download would otherwise have reclaimed.
      if Enum.all?(results, &match?({:ok, _}, &1)) do
        delete_orphaned_entries()
      else
        Logger.warning("Gravity: orphan cleanup skipped, not every adlist downloaded")
      end

      Blocklist.flush_cache()

      result = %{total: total, lists: length(adlists)}
      Logger.info("Gravity update complete: #{total} domains from #{length(adlists)} lists")
      broadcast_status(:idle)
      broadcast_change()

      %{state | updating: false, last_update: DateTime.utc_now(), last_result: result}
    end
  end

  defp download_and_import(adlist) do
    Logger.info("Gravity: downloading #{adlist.address}")

    case Req.get(adlist.address, receive_timeout: 120_000) do
      {:ok, %{status: 200, body: body}} ->
        source = "gravity:#{adlist.id}"
        now = DateTime.utc_now() |> DateTime.truncate(:second)

        Repo.delete_all(from e in BlocklistEntry, where: e.source == ^source)

        domains =
          body
          |> String.split("\n")
          |> Enum.map(&String.trim/1)
          |> Enum.reject(&(&1 == "" or String.starts_with?(&1, "#")))
          |> Enum.flat_map(fn line ->
            parts = String.split(line, ~r/\s+/)

            case parts do
              [_ip | doms] -> Enum.reject(doms, &(&1 in ["localhost", "local", ""]))
              _ -> []
            end
          end)
          |> Enum.map(&String.downcase/1)
          |> Enum.uniq()
          # Reclaim takes row locks; a global order keeps concurrent list imports
          # from deadlocking on shared domains.
          |> Enum.sort()

        entries =
          Enum.map(domains, fn domain ->
            %{
              domain: domain,
              type: "exact",
              source: source,
              enabled: true,
              comment: "gravity",
              inserted_at: now,
              updated_at: now
            }
          end)

        # A domain already held by another gravity source (another list, or an
        # orphan left by a deleted adlist) moves to this list so it gets cleaned
        # up with it. Manual and cluster-synced entries are left untouched.
        reclaim =
          from e in BlocklistEntry,
            where: like(e.source, "gravity:%") and e.source != ^source,
            update: [set: [source: ^source, updated_at: ^now]]

        count =
          entries
          |> Enum.chunk_every(5000)
          |> Enum.reduce(0, fn chunk, acc ->
            {c, _} =
              Repo.insert_all(BlocklistEntry, chunk,
                on_conflict: reclaim,
                conflict_target: [:domain, :type]
              )

            acc + c
          end)

        Adlists.update_stats(adlist, length(domains))
        Logger.info("Gravity: #{count} domains imported or reclaimed from #{adlist.address}")
        {:ok, count}

      {:ok, %{status: status}} ->
        Logger.warning("Gravity: HTTP #{status} from #{adlist.address}")
        {:error, "HTTP #{status}"}

      {:error, reason} ->
        Logger.warning("Gravity: #{inspect(reason)} from #{adlist.address}")
        {:error, inspect(reason)}
    end
  end

  # Rows whose "gravity:<id>" no longer matches any adlist (the list was removed,
  # or a slave re-created it under a new id) would otherwise block forever.
  defp delete_orphaned_entries do
    sources = Enum.map(Adlists.list_all(), &"gravity:#{&1.id}")

    {deleted, _} =
      Repo.delete_all(
        from e in BlocklistEntry,
          where: like(e.source, "gravity:%") and e.source not in ^sources
      )

    if deleted > 0, do: Logger.info("Gravity: removed #{deleted} orphaned entries")
  end

  defp broadcast_status(status) do
    Phoenix.PubSub.broadcast(EliHole.PubSub, "dns:gravity", {:gravity_status, status})
  end

  defp broadcast_change do
    Phoenix.PubSub.broadcast(EliHole.PubSub, "dns:gravity", :gravity_updated)
  end
end
