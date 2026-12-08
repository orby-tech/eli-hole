defmodule EliHole.MCP.Tools do
  @moduledoc """
  MCP tool catalogue for cluster management.

  Pure dispatch layer behind `EliHoleWeb.MCPController`: `list/0` returns the
  tool definitions (name, description, JSON-schema input) and `call/2` runs a
  tool, returning `{:ok, map}` or `{:error, message}`.

  Config mutations (block/allow domains) go through the regular contexts, so
  on a master the `ClusterManager` PubSub listener debounces and pushes them to
  every slave — exactly like an edit from the admin UI. On a slave they are
  refused: the next push from the master would overwrite them.
  """

  import Ecto.Query

  alias EliHole.DNS.{
    Blocklist,
    BlocklistEntry,
    Cluster,
    ClusterManager,
    ClusterNode,
    EntryDomain,
    Gravity,
    QueryLog,
    Whitelist,
    WhitelistEntry
  }

  alias EliHole.Repo

  require Logger

  @entry_types ~w(exact wildcard regex)

  @entry_schema %{
    type: "object",
    properties: %{
      domain: %{
        type: "string",
        description:
          "Domain; for type=wildcard `example.com` or `*.example.com` (matches subdomains); a regex for type=regex"
      },
      type: %{type: "string", enum: @entry_types, default: "exact"},
      comment: %{type: "string"}
    },
    required: ["domain"]
  }

  @entry_key_schema %{
    type: "object",
    properties: %{
      domain: %{type: "string"},
      type: %{type: "string", enum: @entry_types, default: "exact"}
    },
    required: ["domain"]
  }

  @tools [
    %{
      name: "cluster_status",
      description:
        "Overview of this EliHole instance and its cluster: role, gravity state, local query stats, and every registered node with status, last-seen time and latest reported stats (qps, totals).",
      inputSchema: %{type: "object", properties: %{}}
    },
    %{
      name: "list_nodes",
      description: "List registered cluster nodes (master only). API keys are never returned.",
      inputSchema: %{type: "object", properties: %{}}
    },
    %{
      name: "get_node_stats",
      description:
        "Full latest stats a slave node reported to the master (top domains, top clients, cache, counters).",
      inputSchema: %{
        type: "object",
        properties: %{name: %{type: "string", description: "Node name"}},
        required: ["name"]
      }
    },
    %{
      name: "add_node",
      description:
        "Register a slave node on the master and immediately push the current config to it.",
      inputSchema: %{
        type: "object",
        properties: %{
          name: %{type: "string"},
          url: %{
            type: "string",
            description: "Base HTTP(S) URL of the slave, e.g. http://10.0.0.5:4000"
          },
          api_key: %{type: "string", description: "Slave's CLUSTER_API_KEY"}
        },
        required: ["name", "url", "api_key"]
      }
    },
    %{
      name: "update_node",
      description: "Change a node's name, URL or API key (master only).",
      inputSchema: %{
        type: "object",
        properties: %{
          name: %{type: "string", description: "Current node name"},
          new_name: %{type: "string"},
          url: %{type: "string"},
          api_key: %{type: "string"}
        },
        required: ["name"]
      }
    },
    %{
      name: "remove_node",
      description: "Unregister a node from the master. The slave keeps its last config.",
      inputSchema: %{
        type: "object",
        properties: %{name: %{type: "string"}},
        required: ["name"]
      }
    },
    %{
      name: "push_config",
      description:
        "Push the master's config (adlists, blocklist, whitelist, local DNS, upstreams, cache TTL) to one node, or to all nodes when `name` is omitted. Returns per-node result.",
      inputSchema: %{
        type: "object",
        properties: %{name: %{type: "string", description: "Node name; omit for all"}}
      }
    },
    %{
      name: "get_config",
      description:
        "The config that the master replicates to slaves. Summary (counts, upstreams, TTL, adlists, local DNS) by default; `full: true` also returns every blocklist/whitelist entry.",
      inputSchema: %{
        type: "object",
        properties: %{full: %{type: "boolean", default: false}}
      }
    },
    %{
      name: "block_domain",
      description: "Add a domain to the blocklist. Replicated to all slaves on a master.",
      inputSchema: @entry_schema
    },
    %{
      name: "unblock_domain",
      description:
        "Remove a manual blocklist entry. Gravity (adlist) entries can't be removed — use allow_domain instead.",
      inputSchema: @entry_key_schema
    },
    %{
      name: "allow_domain",
      description:
        "Add a domain to the whitelist (always overrides the blocklist). Replicated to all slaves on a master.",
      inputSchema: @entry_schema
    },
    %{
      name: "disallow_domain",
      description: "Remove a domain from the whitelist.",
      inputSchema: @entry_key_schema
    },
    %{
      name: "gravity_update",
      description:
        "Start an adlist (gravity) download in the background on this instance. Slaves run their own gravity after each config push.",
      inputSchema: %{type: "object", properties: %{}}
    }
  ]

  @doc "Tool definitions for `tools/list`."
  def list, do: @tools

  @doc "Run a tool by name with its decoded JSON arguments."
  def call(name, args) when is_binary(name) and is_map(args) do
    run(name, args)
  rescue
    e ->
      Logger.error("MCP tool #{name} crashed: " <> Exception.format(:error, e, __STACKTRACE__))
      {:error, "internal error in #{name} (see server log)"}
  end

  def call(name, _args) when is_binary(name), do: call(name, %{})

  # --- tools ---

  defp run("cluster_status", _args) do
    nodes = if Cluster.master?(), do: Enum.map(Cluster.list_nodes(), &node_summary/1), else: []

    {:ok,
     %{
       role: Cluster.instance_role(),
       instance_name: Application.get_env(:eli_hole, :cluster_instance_name),
       master_url: if(Cluster.slave?(), do: Cluster.master_url()),
       gravity: gravity_status(),
       local_stats: Map.put(QueryLog.stats(), :qps, QueryLog.recent_rate()),
       blocklist: Blocklist.stats(),
       nodes: nodes,
       nodes_online: Enum.count(nodes, &(&1.status == "online")),
       nodes_total: length(nodes)
     }}
  end

  defp run("list_nodes", _args) do
    with :ok <- require_master() do
      {:ok, %{nodes: Enum.map(Cluster.list_nodes(), &node_summary/1)}}
    end
  end

  defp run("get_node_stats", args) do
    with :ok <- require_master(),
         {:ok, name} <- fetch_string(args, "name") do
      case ClusterManager.get_node_stats(name) do
        {:ok, stats, received_at} -> {:ok, %{name: name, received_at: received_at, stats: stats}}
        :miss -> {:error, "no stats received from node #{inspect(name)} yet"}
      end
    end
  end

  defp run("add_node", args) do
    with :ok <- require_master(),
         {:ok, name} <- fetch_string(args, "name"),
         {:ok, url} <- fetch_string(args, "url"),
         {:ok, api_key} <- fetch_string(args, "api_key"),
         {:ok, node} <-
           wrap_changeset(Cluster.create_node(%{name: name, url: url, api_key: api_key})) do
      push = push_result(node)
      {:ok, %{node: node_summary(Repo.reload!(node)), push: push}}
    end
  end

  defp run("update_node", args) do
    with :ok <- require_master(),
         {:ok, node} <- fetch_node(args) do
      attrs =
        %{"name" => args["new_name"], "url" => args["url"], "api_key" => args["api_key"]}
        |> Enum.reject(fn {_k, v} -> v in [nil, ""] end)
        |> Map.new()

      if attrs == %{} do
        {:error, "nothing to update: pass new_name, url or api_key"}
      else
        with {:ok, updated} <- wrap_changeset(Cluster.update_node(node, attrs)) do
          {:ok, %{node: node_summary(updated)}}
        end
      end
    end
  end

  defp run("remove_node", args) do
    with :ok <- require_master(),
         {:ok, node} <- fetch_node(args),
         {:ok, _} <- wrap_changeset(Cluster.delete_node(node)) do
      {:ok, %{removed: node.name}}
    end
  end

  defp run("push_config", args) do
    with :ok <- require_master() do
      nodes =
        case args["name"] do
          name when is_binary(name) and name != "" ->
            with {:ok, node} <- fetch_node(args), do: {:ok, [node]}

          _ ->
            {:ok, Cluster.list_nodes()}
        end

      with {:ok, nodes} <- nodes do
        results =
          nodes
          |> Task.async_stream(&{&1.name, push_result(&1)},
            timeout: 15_000,
            on_timeout: :kill_task
          )
          |> Enum.zip(nodes)
          |> Enum.map(fn
            {{:ok, {name, result}}, _node} -> %{node: name, result: result}
            {{:exit, reason}, node} -> %{node: node.name, result: "error: #{inspect(reason)}"}
          end)

        {:ok, %{pushed: results}}
      end
    end
  end

  defp run("get_config", args) do
    config = Cluster.export_config()

    summary = %{
      upstreams: config.upstreams,
      cache_ttl: config.cache_ttl,
      adlists: config.adlists,
      local_dns: config.local_dns,
      blocklist_entries_count: length(config.blocklist_entries),
      whitelist_entries_count: length(config.whitelist_entries)
    }

    if args["full"] == true do
      {:ok,
       Map.merge(summary, %{
         blocklist_entries: config.blocklist_entries,
         whitelist_entries: config.whitelist_entries
       })}
    else
      {:ok, summary}
    end
  end

  defp run("block_domain", args) do
    with :ok <- require_not_slave(),
         {:ok, attrs} <- entry_attrs(args),
         {:ok, entry} <- wrap_changeset(Blocklist.create_entry(attrs)) do
      {:ok, %{blocked: entry_summary(entry), replicated: Cluster.master?()}}
    end
  end

  defp run("unblock_domain", args) do
    with :ok <- require_not_slave(),
         {:ok, domain, type} <- entry_key(args),
         {:ok, entry} <- fetch_entry(BlocklistEntry, domain, type),
         :ok <- refuse_gravity(entry),
         {:ok, _} <- wrap_changeset(Blocklist.delete_entry(entry)) do
      {:ok, %{unblocked: entry_summary(entry), replicated: Cluster.master?()}}
    end
  end

  defp run("allow_domain", args) do
    with :ok <- require_not_slave(),
         {:ok, attrs} <- entry_attrs(args),
         {:ok, entry} <- wrap_changeset(Whitelist.create_entry(attrs)) do
      {:ok, %{allowed: entry_summary(entry), replicated: Cluster.master?()}}
    end
  end

  defp run("disallow_domain", args) do
    with :ok <- require_not_slave(),
         {:ok, domain, type} <- entry_key(args),
         {:ok, entry} <- fetch_entry(WhitelistEntry, domain, type),
         {:ok, _} <- wrap_changeset(Whitelist.delete_entry(entry)) do
      {:ok, %{disallowed: entry_summary(entry), replicated: Cluster.master?()}}
    end
  end

  defp run("gravity_update", _args) do
    Gravity.update_now()
    {:ok, %{started: true}}
  end

  defp run(name, _args), do: {:error, "unknown tool: #{name}"}

  # --- helpers ---

  defp require_master do
    cond do
      Cluster.master?() ->
        :ok

      Cluster.slave?() ->
        {:error, "not a cluster master — " <> Cluster.slave_write_error() <> " (use its MCP)"}

      true ->
        {:error, "this instance is #{Cluster.instance_role()}, not a cluster master"}
    end
  end

  defp require_not_slave do
    if Cluster.slave?(),
      do: {:error, Cluster.slave_write_error() <> " (use its MCP)"},
      else: :ok
  end

  defp fetch_string(args, key) do
    case args[key] do
      v when is_binary(v) and v != "" -> {:ok, v}
      _ -> {:error, "missing required argument: #{key}"}
    end
  end

  defp fetch_node(args) do
    with {:ok, name} <- fetch_string(args, "name") do
      case Cluster.get_node_by_name(name) do
        nil -> {:error, "node not found: #{name}"}
        node -> {:ok, node}
      end
    end
  end

  defp entry_attrs(args) do
    with {:ok, domain, type} <- entry_key(args) do
      {:ok, %{domain: domain, type: type, source: "mcp", comment: args["comment"]}}
    end
  end

  defp entry_key(args) do
    with {:ok, domain} <- fetch_string(args, "domain") do
      type = args["type"] || "exact"

      if type in @entry_types do
        {:ok, normalize_domain(domain, type), type}
      else
        {:error, "type must be one of: #{Enum.join(@entry_types, ", ")}"}
      end
    end
  end

  # Shared rule (EntryDomain) so lookups match what the changeset stores.
  # Wildcards are stored as "*.parent"; MCP accepts a bare parent for convenience.
  defp normalize_domain(domain, "wildcard") do
    case EntryDomain.normalize(domain, "wildcard") do
      "*." <> _ = d -> d
      d -> "*." <> d
    end
  end

  defp normalize_domain(domain, type), do: EntryDomain.normalize(domain, type)

  defp fetch_entry(schema, domain, type) do
    case Repo.one(from e in schema, where: e.domain == ^domain and e.type == ^type) do
      nil -> {:error, "no #{type} entry for #{domain}"}
      entry -> {:ok, entry}
    end
  end

  defp refuse_gravity(%{source: "gravity:" <> _} = entry) do
    {:error,
     "#{entry.domain} comes from an adlist (gravity) and would return on the next update — use allow_domain"}
  end

  defp refuse_gravity(_entry), do: :ok

  defp push_result(%ClusterNode{} = node) do
    case Cluster.push_config_to_node(node) do
      :ok -> "ok"
      {:error, reason} when is_binary(reason) -> "error: #{reason}"
      {:error, reason} -> "error: #{inspect(reason)}"
    end
  end

  defp wrap_changeset({:ok, _} = ok), do: ok

  defp wrap_changeset({:error, %Ecto.Changeset{} = cs}) do
    errors =
      Ecto.Changeset.traverse_errors(cs, fn {msg, opts} ->
        Enum.reduce(opts, msg, fn {k, v}, acc ->
          String.replace(acc, "%{#{k}}", to_string(inspect_value(v)))
        end)
      end)

    {:error,
     Enum.map_join(errors, "; ", fn {field, msgs} -> "#{field} #{Enum.join(msgs, ", ")}" end)}
  end

  defp wrap_changeset({:error, other}), do: {:error, inspect(other)}

  defp inspect_value(v) when is_binary(v) or is_number(v) or is_atom(v), do: v
  defp inspect_value(v), do: inspect(v)

  defp node_summary(%ClusterNode{} = node) do
    stats =
      case ClusterManager.get_node_stats(node.name) do
        {:ok, stats, received_at} ->
          stats
          |> Map.take(["qps", "total", "blocked", "resolved", "failed", "cache_active"])
          |> Map.put("received_at", received_at)

        :miss ->
          nil
      end

    %{
      name: node.name,
      url: node.url,
      status: node.status,
      last_seen_at: node.last_seen_at,
      stats: stats
    }
  end

  defp entry_summary(entry) do
    %{domain: entry.domain, type: entry.type, source: entry.source, comment: entry.comment}
  end

  # Gravity's GenServer is busy for the whole download, so a status call can
  # block for minutes; don't let it hang the MCP request.
  defp gravity_status do
    Gravity
    |> GenServer.call(:status, 1_000)
    |> Map.take([:last_update, :updating, :last_result])
    |> sanitize()
  catch
    :exit, _ -> %{updating: true}
  end

  defp sanitize(s), do: Map.update(s, :last_result, nil, &(&1 && inspect(&1)))
end
