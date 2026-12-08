defmodule EliHoleWeb.API.SettingsController do
  @moduledoc """
  Replicated DNS settings singleton (`/api/v1/settings`): `upstreams` (ordered
  list of `ip:port` / `[ipv6]:port`) and `cache_ttl` (seconds).

  Only settings the master pushes to slaves are exposed here. Node-local
  settings (DNSSEC enforce, rate limit, pause) are not replicated and stay in
  the admin UI. `PATCH`/`PUT` change only the keys present in the body.
  """
  use EliHoleWeb, :controller

  import EliHoleWeb.API.Helpers

  alias EliHole.DNS.{Cache, Providers}

  plug :require_not_slave when action in [:update]

  def show(conn, _params), do: json(conn, settings_json())

  def update(conn, params) do
    upstreams = cast(params, "upstreams", &cast_upstreams/1)
    ttl = cast(params, "cache_ttl", &cast_ttl/1)

    errors =
      for {field, {:error, msg}} <- [upstreams: upstreams, cache_ttl: ttl],
          into: %{},
          do: {field, [msg]}

    if errors == %{} do
      apply_upstreams(upstreams)
      apply_ttl(ttl)
      json(conn, settings_json())
    else
      validation_error(conn, errors)
    end
  end

  defp settings_json do
    %{
      upstreams: Enum.map(Cache.get_upstreams(), &Cache.format_upstream/1),
      cache_ttl: Cache.get_ttl()
    }
  end

  defp cast(params, key, fun) do
    case Map.fetch(params, key) do
      {:ok, value} -> fun.(value)
      :error -> :absent
    end
  end

  defp cast_upstreams([_ | _] = list) do
    parsed =
      Enum.reduce_while(list, [], fn
        str, acc when is_binary(str) ->
          case Cache.parse_upstream(str) do
            {:ok, upstream} ->
              {:cont, [upstream | acc]}

            {:error, _} ->
              {:halt,
               {:error, "invalid upstream #{inspect(str)}: use ip, ip:port or [ipv6]:port"}}
          end

        other, _acc ->
          {:halt, {:error, "invalid upstream #{inspect(other)}: must be a string"}}
      end)

    case parsed do
      {:error, _} = error ->
        error

      reversed ->
        upstreams = Enum.reverse(reversed)

        if Enum.uniq(upstreams) == upstreams,
          do: {:ok, upstreams},
          else: {:error, "must not contain duplicates"}
    end
  end

  defp cast_upstreams(_), do: {:error, "must be a non-empty list of upstream strings"}

  defp cast_ttl(ttl) when is_integer(ttl) and ttl >= 0, do: {:ok, ttl}
  defp cast_ttl(_), do: {:error, "must be a non-negative integer (seconds)"}

  defp apply_upstreams({:ok, upstreams}) do
    unless Providers.same_as?(upstreams) and Cache.get_upstreams() == upstreams do
      {:ok, _} = Providers.replace_all(upstreams)
      # Same as an admin-UI edit: reload ETS (broadcasts → cluster push), drop
      # answers cached from the old upstreams.
      Cache.load_upstreams_from_db()
      Cache.flush()
    end
  end

  defp apply_upstreams(:absent), do: :ok

  defp apply_ttl({:ok, ttl}) do
    if ttl != Cache.get_ttl(), do: Cache.set_ttl(ttl)
  end

  defp apply_ttl(:absent), do: :ok
end
