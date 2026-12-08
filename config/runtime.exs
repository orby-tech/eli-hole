import Config

# config/runtime.exs is executed for all environments, including
# during releases. It is executed after compilation and before the
# system starts, so it is typically used to load production configuration
# and secrets from environment variables or elsewhere. Do not define
# any compile-time configuration in here, as it won't be applied.
# The block below contains prod specific runtime configuration.

# ## Using releases
#
# If you use `mix release`, you need to explicitly enable the server
# by passing the PHX_SERVER=true when you start it:
#
#     PHX_SERVER=true bin/eli_hole start
#
# Alternatively, you can use `mix phx.gen.release` to generate a `bin/server`
# script that automatically sets the env var above.
if System.get_env("PHX_SERVER") do
  config :eli_hole, EliHoleWeb.Endpoint, server: true
end

config :eli_hole, EliHoleWeb.Endpoint,
  http: [port: String.to_integer(System.get_env("PHX_PORT") || System.get_env("PORT") || "4000")]

cluster_role =
  case System.get_env("INSTANCE_ROLE") do
    "master" -> :master
    "slave" -> :slave
    _ -> :standalone
  end

config :eli_hole,
  dns_port: String.to_integer(System.get_env("DNS_PORT") || "5354"),
  dot_port: String.to_integer(System.get_env("DOT_PORT") || "853"),
  dot_certfile: System.get_env("DOT_CERT_PATH"),
  dot_keyfile: System.get_env("DOT_KEY_PATH"),
  admin_username: System.get_env("ADMIN_USERNAME"),
  admin_password: System.get_env("ADMIN_PASSWORD"),
  cluster_role: cluster_role,
  cluster_api_key: System.get_env("CLUSTER_API_KEY"),
  mcp_api_key: System.get_env("MCP_API_KEY"),
  # REST API (/api/v1); falls back to MCP_API_KEY when unset.
  api_key: System.get_env("API_KEY"),
  cluster_master_url: System.get_env("CLUSTER_MASTER_URL"),
  cluster_instance_name:
    System.get_env("INSTANCE_NAME") || "node-#{System.get_env("HOSTNAME") || "unknown"}",
  cluster_instance_url: System.get_env("INSTANCE_URL")

if dns_upstreams = System.get_env("DNS_UPSTREAMS") do
  upstreams =
    dns_upstreams
    |> String.split(",", trim: true)
    |> Enum.map(fn entry ->
      [ip_str, port_str] = String.split(String.trim(entry), ":")
      {:ok, ip} = :inet.parse_address(String.to_charlist(ip_str))
      {ip, String.to_integer(port_str)}
    end)

  config :eli_hole, dns_upstreams: upstreams
end

if dsn = System.get_env("SENTRY_DSN") do
  config :sentry,
    dsn: dsn,
    environment_name: config_env(),
    enable_source_code_context: true,
    root_source_code_paths: [File.cwd!()]
end

if config_env() == :prod do
  database_url =
    System.get_env("DATABASE_URL") ||
      raise """
      environment variable DATABASE_URL is missing.
      For example: ecto://USER:PASS@HOST/DATABASE
      """

  maybe_ipv6 = if System.get_env("ECTO_IPV6") in ~w(true 1), do: [:inet6], else: []

  config :eli_hole, EliHole.Repo,
    # ssl: true,
    url: database_url,
    pool_size: String.to_integer(System.get_env("POOL_SIZE") || "10"),
    # For machines with several cores, consider starting multiple pools of `pool_size`
    # pool_count: 4,
    socket_options: maybe_ipv6

  # The secret key base is used to sign/encrypt cookies and other secrets.
  # A default value is used in config/dev.exs and config/test.exs but you
  # want to use a different value for prod and you most likely don't want
  # to check this value into version control, so we use an environment
  # variable instead.
  secret_key_base =
    System.get_env("SECRET_KEY_BASE") ||
      raise """
      environment variable SECRET_KEY_BASE is missing.
      You can generate one by calling: mix phx.gen.secret
      """

  host = System.get_env("PHX_HOST") || "example.com"

  config :eli_hole, :dns_cluster_query, System.get_env("DNS_CLUSTER_QUERY")

  config :eli_hole, EliHoleWeb.Endpoint,
    url: [
      host: host,
      port: String.to_integer(System.get_env("PHX_PORT") || "4000"),
      scheme: System.get_env("PHX_SCHEME") || "http"
    ],
    http: [
      # Enable IPv6 and bind on all interfaces.
      # Set it to  {0, 0, 0, 0, 0, 0, 0, 1} for local network only access.
      # See the documentation on https://hexdocs.pm/bandit/Bandit.html#t:options/0
      # for details about using IPv6 vs IPv4 and loopback vs public addresses.
      ip: {0, 0, 0, 0, 0, 0, 0, 0}
    ],
    secret_key_base: secret_key_base

  # ## SSL Support
  #
  # To get SSL working, you will need to add the `https` key
  # to your endpoint configuration:
  #
  #     config :eli_hole, EliHoleWeb.Endpoint,
  #       https: [
  #         ...,
  #         port: 443,
  #         cipher_suite: :strong,
  #         keyfile: System.get_env("SOME_APP_SSL_KEY_PATH"),
  #         certfile: System.get_env("SOME_APP_SSL_CERT_PATH")
  #       ]
  #
  # The `cipher_suite` is set to `:strong` to support only the
  # latest and more secure SSL ciphers. This means old browsers
  # and clients may not be supported. You can set it to
  # `:compatible` for wider support.
  #
  # `:keyfile` and `:certfile` expect an absolute path to the key
  # and cert in disk or a relative path inside priv, for example
  # "priv/ssl/server.key". For all supported SSL configuration
  # options, see https://hexdocs.pm/plug/Plug.SSL.html#configure/1
  #
  # We also recommend setting `force_ssl` in your config/prod.exs,
  # ensuring no data is ever sent via http, always redirecting to https:
  #
  #     config :eli_hole, EliHoleWeb.Endpoint,
  #       force_ssl: [hsts: true]
  #
  # Check `Plug.SSL` for all available options in `force_ssl`.

  # ## Configuring the mailer
  #
  # In production you need to configure the mailer to use a different adapter.
  # Here is an example configuration for Mailgun:
  #
  #     config :eli_hole, EliHole.Mailer,
  #       adapter: Swoosh.Adapters.Mailgun,
  #       api_key: System.get_env("MAILGUN_API_KEY"),
  #       domain: System.get_env("MAILGUN_DOMAIN")
  #
  # Most non-SMTP adapters require an API client. Swoosh supports Req, Hackney,
  # and Finch out-of-the-box. This configuration is typically done at
  # compile-time in your config/prod.exs:
  #
  #     config :swoosh, :api_client, Swoosh.ApiClient.Req
  #
  # See https://hexdocs.pm/swoosh/Swoosh.html#module-installation for details.
end
