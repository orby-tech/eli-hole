import Config

# Configure your database
#
# The MIX_TEST_PARTITION environment variable can be used
# to provide built-in test partitioning in CI environment.
# Run `mix help test` for more information.
config :eli_hole, EliHole.Repo,
  url:
    System.get_env("DATABASE_URL_TEST") || System.get_env("DATABASE_URL") ||
      "ecto://postgres:postgres@localhost:5432/eli_hole_test#{System.get_env("MIX_TEST_PARTITION")}",
  pool: Ecto.Adapters.SQL.Sandbox,
  pool_size: System.schedulers_online() * 2

# We don't run a server during test. If one is required,
# you can enable the server option below.
config :eli_hole, EliHoleWeb.Endpoint,
  http: [ip: {127, 0, 0, 1}, port: 4002],
  secret_key_base: "f+UZBxbpI8XrKC6Jw+FOR/ZS1217D3/Lf4o2KiRv7gY93GObESx6BEfZvrbughQd",
  server: false

# The DoT listener binds a fixed TLS port; the suite starts its own ephemeral
# listener in dot_server_test, so keep the supervision-tree one out of test.
config :eli_hole, start_dot_server?: false

# The app-wide QueryLog boots before any test checks out a sandbox connection,
# so disable its Postgres mirroring here. The persistence layer itself is
# covered directly via EliHole.DNS.QueryHistory in query_history_test.exs.
config :eli_hole, EliHole.DNS.QueryLog, persist: false

# Gravity schedules its first adlist update 60s after boot; in a long suite that
# timer fires between tests with no live sandbox owner ("owner exited") and
# crashes Gravity/Blocklist. Tests trigger updates explicitly instead.
config :eli_hole, EliHole.DNS.Gravity, initial_update_delay: :infinity

# In test we don't send emails
config :eli_hole, EliHole.Mailer, adapter: Swoosh.Adapters.Test

# Disable swoosh api client as it is only required for production adapters
config :swoosh, :api_client, false

# Print only warnings and errors during test
config :logger, level: :warning

# Initialize plugs at runtime for faster test compilation
config :phoenix, :plug_init_mode, :runtime

# Enable helpful, but potentially expensive runtime checks
config :phoenix_live_view,
  enable_expensive_runtime_checks: true

# Sort query params output of verified routes for robust url comparisons
config :phoenix,
  sort_verified_routes_query_params: true
