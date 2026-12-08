defmodule EliHoleWeb.SlaveReadOnly do
  @moduledoc """
  LiveView `on_mount` hook that makes config pages read-only on a cluster slave.

  A slave's replicated config (blocklist, whitelist, adlists, local DNS,
  upstreams, cache TTL) is overwritten by every push from the master, so local
  edits would silently vanish. Usage in a LiveView:

      on_mount {EliHoleWeb.SlaveReadOnly, ~w(add_entry delete_entry)}

  Always assigns `:read_only` (boolean) and `:master_url` (string | nil) for the
  template (banner + disabled controls via `<Layouts.app read_only=...>`). On a
  slave it also attaches a `:handle_event` hook that halts the listed write
  events server-side with an error flash pointing at the master — the disabled
  buttons are only UX, this is the enforcement.
  """

  import Phoenix.Component, only: [assign: 3]
  import Phoenix.LiveView, only: [attach_hook: 4, put_flash: 3]

  alias EliHole.DNS.Cluster

  def on_mount(write_events, _params, _session, socket) when is_list(write_events) do
    read_only = Cluster.slave?()

    socket =
      socket
      |> assign(:read_only, read_only)
      |> assign(:master_url, Cluster.master_url())

    if read_only do
      {:cont,
       attach_hook(socket, :slave_read_only, :handle_event, &guard(write_events, &1, &2, &3))}
    else
      {:cont, socket}
    end
  end

  defp guard(write_events, event, _params, socket) do
    if event in write_events,
      do: {:halt, put_flash(socket, :error, Cluster.slave_write_error())},
      else: {:cont, socket}
  end
end
