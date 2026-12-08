defmodule EliHoleWeb.Plugs.MCPAuth do
  @moduledoc """
  Authenticates MCP requests via `Authorization: Bearer <MCP_API_KEY>`
  (see `EliHoleWeb.Plugs.BearerAuth`).

  Separate from the cluster key on purpose: every slave holds
  `CLUSTER_API_KEY`, while the MCP endpoint can add/remove nodes and edit
  the replicated config. With no `MCP_API_KEY` configured the endpoint is off.
  """
  alias EliHoleWeb.Plugs.BearerAuth

  @opts BearerAuth.init(keys: [:mcp_api_key], label: "mcp")

  def init(opts), do: opts

  def call(conn, _opts), do: BearerAuth.call(conn, @opts)
end
