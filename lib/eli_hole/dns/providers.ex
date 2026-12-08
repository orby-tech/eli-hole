defmodule EliHole.DNS.Providers do
  import Ecto.Query

  alias EliHole.Repo
  alias EliHole.DNS.{Cache, Provider}

  def list_enabled do
    Provider
    |> where(enabled: true)
    |> order_by(:position)
    |> Repo.all()
  end

  def list_all do
    Provider
    |> order_by([:position, :id])
    |> Repo.all()
  end

  def get!(id), do: Repo.get!(Provider, id)

  def create(attrs) do
    max_pos =
      Repo.one(from p in Provider, select: max(p.position)) || 0

    %Provider{}
    |> Provider.changeset(Map.put(attrs, "position", max_pos + 1))
    |> Repo.insert()
  end

  def update(%Provider{} = provider, attrs) do
    provider
    |> Provider.changeset(attrs)
    |> Repo.update()
  end

  def delete(%Provider{} = provider) do
    Repo.delete(provider)
  end

  @doc """
  Make the provider table exactly `upstreams` (a non-empty, duplicate-free list
  of `{ip_tuple, port}`), in that order and all enabled. Existing rows are
  matched by parsed address (names kept, ip rewritten canonically); rows not
  in the list are deleted. Callers reload the cache via
  `Cache.load_upstreams_from_db/0` afterwards.
  """
  def replace_all([_ | _] = upstreams) do
    Repo.transaction(fn ->
      {by_key, extra} =
        Enum.reduce(list_all(), {%{}, []}, fn p, {acc, extra} ->
          key = Provider.to_tuple(p)

          if Map.has_key?(acc, key),
            do: {acc, [p | extra]},
            else: {Map.put(acc, key, p), extra}
        end)

      wanted = MapSet.new(upstreams)
      stale = for {key, p} <- by_key, not MapSet.member?(wanted, key), do: p
      Enum.each(stale ++ extra, &Repo.delete!/1)

      upstreams
      |> Enum.with_index(1)
      |> Enum.each(fn {{ip, port} = key, position} ->
        attrs = %{
          "ip" => to_string(:inet.ntoa(ip)),
          "port" => port,
          "position" => position,
          "enabled" => true
        }

        (Map.get(by_key, key) || %Provider{})
        |> Provider.changeset(attrs)
        |> Repo.insert_or_update!()
      end)
    end)
  end

  @doc "True when the table already holds exactly `upstreams`, in order, all enabled."
  def same_as?(upstreams) when is_list(upstreams) do
    rows = list_all()
    Enum.all?(rows, & &1.enabled) and Enum.map(rows, &Provider.to_tuple/1) == upstreams
  end

  def to_tuples(providers) do
    Enum.map(providers, &Provider.to_tuple/1)
  end

  def seed_defaults do
    defaults = [
      %{"name" => "Google 1", "ip" => "8.8.8.8", "port" => 53, "position" => 1},
      %{"name" => "Google 2", "ip" => "8.8.4.4", "port" => 53, "position" => 2}
    ]

    Enum.each(defaults, fn attrs ->
      %Provider{}
      |> Provider.changeset(attrs)
      |> Repo.insert(on_conflict: :nothing, conflict_target: [:ip, :port])
    end)
  end

  def toggle_preset(preset_name) do
    presets = Cache.presets()

    case Map.get(presets, preset_name) do
      nil ->
        {:error, :unknown_preset}

      servers ->
        existing = list_all()
        existing_tuples = MapSet.new(Enum.map(existing, fn p -> {p.ip, p.port} end))

        preset_tuples =
          Enum.map(servers, fn {ip, port} ->
            {to_string(:inet.ntoa(ip)), port}
          end)

        all_present? = Enum.all?(preset_tuples, &MapSet.member?(existing_tuples, &1))

        Repo.transaction(fn ->
          if all_present? do
            remaining =
              Enum.reject(existing, fn p ->
                {p.ip, p.port} in preset_tuples
              end)

            if remaining == [] do
              :noop
            else
              Enum.each(existing, fn p ->
                if {p.ip, p.port} in preset_tuples, do: delete(p)
              end)
            end
          else
            preset_tuples
            |> Enum.with_index(1)
            |> Enum.each(fn {{ip_str, port}, idx} ->
              unless MapSet.member?(existing_tuples, {ip_str, port}) do
                max_pos = Repo.one(from p in Provider, select: max(p.position)) || 0

                %Provider{}
                |> Provider.changeset(%{
                  "name" => "#{String.capitalize(preset_name)} #{idx}",
                  "ip" => ip_str,
                  "port" => port,
                  "position" => max_pos + 1
                })
                |> Repo.insert(on_conflict: :nothing, conflict_target: [:ip, :port])
              end
            end)
          end
        end)
    end
  end
end
