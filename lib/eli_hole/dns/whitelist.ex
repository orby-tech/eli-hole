defmodule EliHole.DNS.Whitelist do
  @moduledoc """
  Allowlist of domains that bypass the blocklist. A domain matched here is never
  blocked, even if a blocklist entry would otherwise match it. Mirrors
  `EliHole.DNS.Blocklist`: DB-backed entries cached in ETS for fast lookups.
  """
  use GenServer

  import Ecto.Query

  alias EliHole.Repo
  alias EliHole.DNS.Blocklist
  alias EliHole.DNS.EntryDomain
  alias EliHole.DNS.WhitelistEntry

  require Logger

  @exact_table :whitelist_exact
  @wildcard_table :whitelist_wildcard
  @regex_table :whitelist_regex

  # --- Client API ---

  def start_link(_opts) do
    GenServer.start_link(__MODULE__, [], name: __MODULE__)
  end

  @doc "Check if a domain is whitelisted (bypasses blocklist). Fast path: ETS lookup."
  def allowed?(domain) when is_binary(domain) do
    domain = String.downcase(domain)

    exact_match?(domain) or wildcard_match?(domain) or regex_match?(domain)
  end

  def allowed?(_), do: false

  @page_size 50

  @doc "List whitelist entries with pagination."
  def list_entries(opts \\ []) do
    page = Keyword.get(opts, :page, 1)
    per_page = Keyword.get(opts, :per_page, @page_size)

    WhitelistEntry
    |> order_by(desc: :inserted_at)
    |> limit(^per_page)
    |> offset(^((page - 1) * per_page))
    |> Repo.all()
  end

  @doc "List only enabled entries."
  def list_enabled do
    WhitelistEntry
    |> where(enabled: true)
    |> order_by(desc: :inserted_at)
    |> Repo.all()
  end

  @doc "Search entries by domain substring with pagination."
  def search_entries(query, opts \\ []) when is_binary(query) do
    page = Keyword.get(opts, :page, 1)
    per_page = Keyword.get(opts, :per_page, @page_size)
    escaped = query |> String.replace(~r/[%_\\]/, "\\\\\\0")
    pattern = "%#{escaped}%"

    WhitelistEntry
    |> where([e], ilike(e.domain, ^pattern))
    |> order_by(desc: :inserted_at)
    |> limit(^per_page)
    |> offset(^((page - 1) * per_page))
    |> Repo.all()
  end

  def get_entry!(id), do: Repo.get!(WhitelistEntry, id)

  def get_entry(id), do: Repo.get(WhitelistEntry, id)

  @doc """
  List entries, optionally filtered by exact `domain` and/or `type`. Used by the REST API.
  """
  def list_filtered(filters) do
    WhitelistEntry
    |> filter_eq(:domain, filters["domain"])
    |> filter_eq(:type, filters["type"])
    |> order_by(asc: :id)
    |> Repo.all()
  end

  defp filter_eq(query, field, value) when is_binary(value) and value != "",
    do: where(query, [e], field(e, ^field) == ^value)

  defp filter_eq(query, _field, _value), do: query

  def create_entry(attrs) do
    result =
      %WhitelistEntry{}
      |> WhitelistEntry.changeset(attrs)
      |> Repo.insert()

    case result do
      {:ok, entry} ->
        reload_cache()
        broadcast_change()
        {:ok, entry}

      error ->
        error
    end
  end

  def update_entry(%WhitelistEntry{} = entry, attrs) do
    result =
      entry
      |> WhitelistEntry.changeset(attrs)
      |> Repo.update()

    case result do
      {:ok, updated} ->
        reload_cache()
        broadcast_change()
        {:ok, updated}

      error ->
        error
    end
  end

  def delete_entry(%WhitelistEntry{} = entry) do
    result = Repo.delete(entry)

    case result do
      {:ok, _} ->
        reload_cache()
        broadcast_change()
        result

      error ->
        error
    end
  end

  @doc "Import newline-separated domain list. Returns {:ok, count} or {:error, reason}."
  def import_domains(content) when is_binary(content) do
    domains =
      content
      |> String.split("\n")
      |> Enum.map(&String.trim/1)
      |> Enum.reject(&(&1 == "" or String.starts_with?(&1, "#")))
      |> Enum.map(&String.downcase/1)
      |> Enum.uniq()

    do_bulk_insert(domains, "domain_import")
  end

  @doc "Flush and reload the ETS cache from DB."
  def flush_cache do
    GenServer.call(__MODULE__, :flush_cache)
  end

  @doc "Return whitelist stats."
  def stats do
    total = Repo.one(from e in WhitelistEntry, select: count(e.id))
    enabled = Repo.one(from e in WhitelistEntry, select: count(e.id), where: e.enabled == true)

    %{
      total: total,
      enabled: enabled,
      disabled: total - enabled
    }
  end

  # --- Matching logic (reads ETS directly, no GenServer call) ---

  defp exact_match?(domain) do
    :ets.lookup(@exact_table, domain) != []
  end

  defp wildcard_match?(domain) do
    domain
    |> Blocklist.domain_parents()
    |> Enum.any?(fn parent ->
      :ets.lookup(@wildcard_table, parent) != []
    end)
  end

  defp regex_match?(domain) do
    case :ets.lookup(@regex_table, :patterns) do
      [{:patterns, patterns}] ->
        Enum.any?(patterns, fn regex ->
          Regex.match?(regex, domain)
        end)

      [] ->
        false
    end
  end

  # --- Bulk insert ---

  defp do_bulk_insert(domains, source) do
    now = DateTime.utc_now() |> DateTime.truncate(:second)

    entries =
      Enum.map(domains, fn domain ->
        %{
          domain: domain,
          type: "exact",
          source: source,
          enabled: true,
          comment: nil,
          inserted_at: now,
          updated_at: now
        }
      end)

    {count, _} =
      Repo.insert_all(WhitelistEntry, entries,
        on_conflict: :nothing,
        conflict_target: [:domain, :type]
      )

    reload_cache()
    broadcast_change()
    {:ok, count}
  end

  defp broadcast_change do
    Phoenix.PubSub.broadcast(EliHole.PubSub, "dns:whitelist", :whitelist_changed)
  end

  defp reload_cache do
    GenServer.call(__MODULE__, :flush_cache)
  end

  # --- GenServer callbacks ---

  @impl true
  def init(_) do
    :ets.new(@exact_table, [:set, :named_table, :public, read_concurrency: true])
    :ets.new(@wildcard_table, [:set, :named_table, :public, read_concurrency: true])
    :ets.new(@regex_table, [:set, :named_table, :public, read_concurrency: true])

    send(self(), :load_from_db)
    {:ok, %{}}
  end

  @impl true
  def handle_info(:load_from_db, state) do
    load_entries_to_ets()
    {:noreply, state}
  end

  @impl true
  def handle_call(:flush_cache, _from, state) do
    load_entries_to_ets()
    {:reply, :ok, state}
  end

  defp load_entries_to_ets do
    entries =
      WhitelistEntry
      |> where(enabled: true)
      |> Repo.all()

    :ets.delete_all_objects(@exact_table)
    :ets.delete_all_objects(@wildcard_table)
    :ets.delete_all_objects(@regex_table)

    regex_patterns =
      Enum.reduce(entries, [], fn entry, regexes ->
        case entry.type do
          "exact" ->
            :ets.insert(@exact_table, {entry.domain, true})
            regexes

          "wildcard" ->
            if String.starts_with?(entry.domain, "*.") do
              parent = String.slice(entry.domain, 2, String.length(entry.domain))
              :ets.insert(@wildcard_table, {parent, true})
            else
              :ets.insert(@exact_table, {entry.domain, true})
            end

            regexes

          "regex" ->
            case EntryDomain.compile_regex(entry.domain) do
              {:ok, regex} -> [regex | regexes]
              {:error, _} -> regexes
            end

          _ ->
            regexes
        end
      end)

    :ets.insert(@regex_table, {:patterns, regex_patterns})

    Logger.info(
      "Whitelist loaded: #{:ets.info(@exact_table, :size)} exact, " <>
        "#{:ets.info(@wildcard_table, :size)} wildcard, " <>
        "#{length(regex_patterns)} regex patterns"
    )
  end
end
