## Mandatory

- **Always** keep `README.md` and this `AGENTS.md` file up to date when adding, removing, or changing features, modules, config, or architecture
- Update README architecture diagram, features list, and env vars table as needed
- Update this file's project description and guidelines when project scope changes

---

This is a DNS sinkhole web application (Pi-hole analog) built with the Phoenix web framework.

### Project-specific modules

- `lib/eli_hole/dns/server.ex` — UDP DNS listener (GenServer, `:gen_udp`, port 5354)
- `lib/eli_hole/dns/dot_server.ex` — DNS-over-TLS listener (RFC 7858, `:ssl`, `packet: 2`, default port 853); supervised task per connection, keep-alive + idle timeout; returns `:ignore` unless cert+key configured and present
- `lib/eli_hole_web/controllers/doh_controller.ex` — DNS-over-HTTPS endpoint (RFC 8484) at `/dns-query`: `GET ?dns=<base64url>` + `POST application/dns-message` (no browser/session pipeline)
- `lib/eli_hole/dns/handler.ex` — shared query pipeline for all transports (UDP/DoT/DoH): per-client rate-limit check → resolve + DNSSEC enforce + QueryLog; tags each query `:udp | :dot | :doh`. Throttled queries short-circuit to REFUSED (logged `:rate_limited`) before any upstream work; callers pass a bare source-IP `rate_key` (`nil` skips throttling)
- `lib/eli_hole/dns/rate_limiter.ex` — RateLimiter GenServer: per-client (source-IP) query throttling via atomic per-second ETS counters (`:ets.update_counter`, lock-free on the hot path); `enabled?`/`limit` config ETS-cached + persisted to `dns_settings` (PubSub `dns:rate_limit`); disabled by default, `allow?/1` is a no-op when off
- `lib/eli_hole/dns/resolver.ex` — forwards queries to upstream DNS, integrates cache; inspects answer-section CNAME targets to block CNAME-cloaked domains (whitelist overrides)
- `lib/eli_hole/dns/cache.ex` — ETS-based DNS response cache with configurable TTL; also holds the effective upstream list. `format_upstream/1` ↔ `parse_upstream/1` round-trip: `ip:port` / `[ipv6]:port` (used by cluster replication and `/api/v1/settings`)
- `lib/eli_hole/dns/query_log.ex` — query logging over two ETS stores: a capped live ring (`@max_recent` 1k, full entry maps) feeding `recent/1` + `recent_rate/0` + the `dns:queries` PubSub stream, and per-UTC-day aggregate counters (`{iso_date, kind, key}`, atomic `:ets.update_counter`) backing `stats/1`/`status_breakdown/1`/`dnssec_breakdown/1`/`top_domains/2`/`top_clients/2`. Daily totals are uncapped (no 10k scan); old days reaped via lexicographic-ISO `select_delete` (`@retention_days` 30). Stat funcs default to today and accept a `Date` **or a `Date.Range`** — a range sums the per-day counters across the window (bounded-ISO match-spec), powering the dashboard's Today/7-day/30-day long-term views; `daily_series/1` returns per-day `%{date, ok, blocked, error, rate_limited, total}` rows (zero-filled) for the daily-totals trend chart. A third store keys per-status counters by `{bucket_start_unix, status}` in 10-min slices over a rolling 24h window (`@series_buckets` 144), reaped with the daily prune; `series/0` returns the full zero-filled window (oldest first) for the dashboard "queries over time" chart. **Postgres-backed:** every logged entry is also mirrored to the `query_logs` table via `QueryHistory` (buffered + batch-flushed every 5s / 50 rows, best-effort so DNS never breaks); on boot all three ETS stores are rehydrated from Postgres (recent ring, daily aggregates, 24h series) so the log + stats survive a restart. DB rows pruned to the same 30-day retention; `persist:` config flag (off in test) gates the mirroring.
- `lib/eli_hole/dns/query_history.ex` — Postgres persistence layer behind `QueryLog`: `insert_many/1` (batch), `recent/1` + `recent_with_time/1` (rehydrate the ring), `daily_counts/2` + `series_counts/1` (rebuild ETS aggregates via SQL `GROUP BY`), `prune/1`, `clear/0`. `status`/`dnssec`/`transport` round-trip as strings, restored to fixed atom sets on read.
- `lib/eli_hole/dns/query_log_entry.ex` — QueryLogEntry Ecto schema (`query_logs` table; `queried_at` is the durable timestamp).
- `lib/eli_hole/dns/whitelist.ex` — Whitelist GenServer: ETS allowlist (`allowed?/1` bypasses blocklist), CRUD, bulk import
- `lib/eli_hole/dns/whitelist_entry.ex` — WhitelistEntry Ecto schema (exact/wildcard/regex)
- `lib/eli_hole/dns/entry_domain.ex` — single domain-normalization rule for blocklist/whitelist entries, used by every write path (changesets → UI/REST/MCP, teleporter import, cluster sync): exact/wildcard trimmed + lowercased, regex **only trimmed** (lowercasing turns `\D` into `\d`); `compile_regex/1` compiles patterns caseless for the ETS caches. Regex rows lowercased before #794 can't be restored automatically — fix them by hand
- `lib/eli_hole/dns/pause_control.ex` — PauseControl GenServer: global "pause blocking for N minutes". ETS-cached `paused_until` unix deadline (hot path: `Resolver.blocked_domain?/1` short-circuits to not-blocked when `paused?/0`), persisted to `dns_settings` (key `pause_until`, survives restart mid-pause), PubSub `dns:pause`, auto-resume timer at expiry; `remaining/0` self-heals to 0 once the deadline passes. Whitelist/local DNS/cache unaffected. Controlled from the dashboard.
- `lib/eli_hole/dns/adlist.ex` — Adlist Ecto schema (subscription URLs)
- `lib/eli_hole/dns/adlists.ex` — Adlist CRUD context
- `lib/eli_hole/dns/gravity.ex` — Gravity GenServer: scheduled + manual adlist download/sync. First update `:initial_update_delay` ms after boot (default 60s, then every 24h; init opt overrides `config :eli_hole, EliHole.DNS.Gravity`); `:infinity`/`nil` disables scheduling — set in `config/test.exs`, tests call `update_sync/0` explicitly
- `lib/eli_hole/dns/local_record.ex` — LocalRecord Ecto schema (A/AAAA/CNAME)
- `lib/eli_hole/dns/local_dns.ex` — Local DNS GenServer: ETS cache + CRUD + bulk import
- `lib/eli_hole/dns/teleporter.ex` — Pi-hole teleporter import/export
- `lib/eli_hole/dns/cluster.ex` — Cluster context: config export/import, node CRUD, push logic; `master_url/0` + `slave_write_error/0` (single refusal text for slave writes, names `CLUSTER_MASTER_URL`)
- `lib/eli_hole/dns/cluster_node.ex` — ClusterNode Ecto schema
- `lib/eli_hole/dns/cluster_manager.ex` — Master GenServer: PubSub → debounced push to slaves
- `lib/eli_hole/dns/cluster_sync.ex` — Slave GenServer: register + push stats to master
- `lib/eli_hole/dnssec/` — **DNSSEC validating resolver (in progress, see `docs/DNSSEC.md`)**. Loops 1–2 done = full validation engine + chain-of-trust walk:
  - `wire.ex` — DNS wire parser: RRs with raw RDATA, name decompression (pointer-loop guarded), AD/CD bits, EDNS0 DO-bit query builder
  - `rr.ex` — RDATA parsers (DNSKEY/RRSIG/DS/NSEC/NSEC3), key tag (RFC 4034 App B), DNSKEY → `:crypto` key
  - `canonical.ex` — canonical RR form, RRset sort, RRSIG signing input (RFC 4034 §3.1.8.1/§6, RFC 6840 §5.1, wildcard per RFC 4035 §5.3.2)
  - `crypto.ex` — `verify_rrsig` (RSA/ECDSA-DER-wrapped/EdDSA) + `verify_ds`
  - `trust_anchor.ex` — hardcoded root DS (KSK-2017 + KSK-2024)
  - `client.ex` — GenServer: DNSKEY/DS fetch with DO bit (UDP + TCP fallback) + ETS cache; in the supervision tree
  - `validator.ex` — chain-of-trust walk root→signer, returns `{:secure, signer} | {:insecure, reason} | {:bogus, reason}`; fetcher + clock injectable for offline tests; tries all RRSIGs (multi-key), binds RRset/RRSIG to the queried owner name
  - `config.ex` — GenServer: `enforce` toggle (ETS-cached, persisted to `dns_settings`, PubSub `dnssec:config`); in the supervision tree
  - `denial.ex` — NSEC/NSEC3 denial-of-existence: NSEC3 iterated-SHA1 hash (RFC 5155), base32hex, match/cover/opt-out; NSEC canonical name ordering (RFC 4034 §6.1), match/cover/type-absent. Used for two things: (a) `prove_ds_absence` — empty DS needs a signed denial → `:insecure` if proven, `:bogus` (stripped-DS downgrade) if not; (b) `prove_denial` — authenticated NXDOMAIN/NODATA for the answer → `:secure` if a signed NSEC/NSEC3 proves absence, else `:insecure` (never `:bogus`).
  - Live demo: `make dnssec.demo`.
  - **Integrated (Loop 3):** `Resolver.dnssec_status/3` classifies each resolved query; `Server` records the verdict in `QueryLog` (off the client's critical path); `QueryLogLive` shows a DNSSEC badge (secure/insecure/bogus). Client queries usually lack the DO bit, so the status is computed via a separate DO lookup through `Client` + `Validator`; failures degrade to `nil` (DNS never breaks).
  - **Enforcement (Loop 4):** `EliHole.DNSSEC.Config` — `enforce` toggle (ETS+DB+PubSub, default off) in the supervision tree, toggled at `/admin/settings`. When on, `Server` validates BEFORE replying and `Resolver.enforce_response/4` returns SERVFAIL on `:bogus` / sets the AD bit on `:secure`.
  - **Downgrade defense (Loop 5):** an empty DS RRset now requires a signed NSEC/NSEC3 absence proof (`Validator.prove_ds_absence` + `Denial`) — proven → `:insecure`, unproven → `:bogus`. *Pending (optional):* secure NXDOMAIN/NODATA proof for the answer itself, RFC 9276 iteration limits, dashboard counters.
- `lib/eli_hole_web/live/query_log_live.ex` — real-time admin panel at `/admin/queries`
- `lib/eli_hole_web/live/blocklist_live.ex` — blocklist management at `/admin/blocklist`
- `lib/eli_hole_web/live/whitelist_live.ex` — whitelist management at `/admin/whitelist`
- `lib/eli_hole_web/live/gravity_live.ex` — gravity/adlist management at `/admin/gravity`
- `lib/eli_hole_web/live/local_dns_live.ex` — local DNS record management at `/admin/local-dns`
- `lib/eli_hole_web/live/cluster_live.ex` — cluster management at `/admin/cluster`
- `lib/eli_hole_web/controllers/cluster_controller.ex` — cluster API endpoints (register, stats, config)
- `lib/eli_hole/health.ex` — `Health.check/0`: DB ping (`SELECT 1`) + `Process.whereis` liveness of `DNS.Server`/`Cache`/`QueryLog`; pure `summarize/1` rolls per-component results into `:ok | :degraded`
- `lib/eli_hole/metrics.ex` — `Metrics.prometheus_text/0`: Prometheus v0.0.4 text exposition from `QueryLog`/`Cache`/`Health`. All series are **gauges** (the ETS query log is a capped rolling window, not monotonic)
- `lib/eli_hole_web/controllers/health_controller.ex` — `GET /api/health` (`:api` pipeline): 200 ok / 503 degraded JSON
- `lib/eli_hole_web/controllers/metrics_controller.ex` — `GET /metrics` (no auth/session): `text/plain; version=0.0.4` exposition
- `lib/eli_hole_web/plugs/cluster_auth.ex` — API key auth for cluster endpoints
- `lib/eli_hole_web/slave_read_only.ex` — LiveView `on_mount {EliHoleWeb.SlaveReadOnly, ~w(write events)}`: assigns `read_only`/`master_url` (pass both to `<Layouts.app>` → read-only banner linking the master) and on a slave halts the listed write events server-side with an error flash from `Cluster.slave_write_error/0`. **Any new LiveView event that mutates replicated config (blocklist/whitelist/adlists/local DNS/upstreams/TTL) must be added to its page's list** and its control get `disabled={@read_only}`. `ClusterController` refuses master-only `register`/`stats` on a slave with `409 {error, master_url}`; MCP `require_master`/`require_not_slave` use the same message
- `lib/eli_hole/mcp/tools.ex` — MCP tool catalogue + dispatch for cluster management (`list/0`, `call/2` → `{:ok, map} | {:error, msg}`): status/nodes/stats, node CRUD, config push, block/allow domains (via Blocklist/Whitelist contexts → ClusterManager replicates), gravity. Node tools master-only; config edits refused on slaves. Wildcard domains normalized to `*.parent`; gravity entries can't be unblocked
- `lib/eli_hole_web/controllers/mcp_controller.ex` — MCP Streamable HTTP endpoint `POST /mcp` (stateless JSON-RPC 2.0, batches, no SSE; GET/DELETE → 405): `initialize` (version negotiation), `ping`, `tools/list`, `tools/call`
- `lib/eli_hole_web/plugs/bearer_auth.ex` — generic `Authorization: Bearer` plug (opts `keys:` app-env keys tried in order, `label:` for the 503 message); constant-time compare + same-host `Origin` guard
- `lib/eli_hole_web/plugs/mcp_auth.ex` — `BearerAuth` with `MCP_API_KEY` for `/mcp`; 503 when the key is unset
- `lib/eli_hole_web/controllers/api/` — REST API `/api/v1` (pipeline `:api_v1`, `BearerAuth` keys `[:api_key, :mcp_api_key]`): `AdlistController`, `BlocklistController`, `WhitelistController` (the latter two delegate to `EntryActions`), `LocalDNSController` (`/local-dns`, API field `type` ↔ schema `record_type`), `NodeController` (`/nodes`, cluster nodes, **master only** via `Helpers.require_master` — slave/standalone → 409; `api_key` write-only, never in JSON; create on a taken name → 409 + existing `id` so a self-registered slave is imported, not overwritten; create/url-or-key change push config async like `/admin/cluster`), `SettingsController` (`/settings` singleton: GET + PATCH/PUT of **replicated settings only** — `upstreams` (replaces the `dns_providers` table via `Providers.replace_all/1`, then `Cache.load_upstreams_from_db` + flush) and `cache_ttl`; node-local DNSSEC/rate limit/pause are deliberately not exposed), shared `Helpers` (slave write guard → 409, id parsing, 422 changeset errors, JSON shapes). Writes go through the contexts (ETS reload + replication). Gravity blocklist entries (`source` = `gravity:<id>`) are hidden from lists and read-only. Contexts expose `get/1`/`get_entry/1`/`get_record/1` + `list_filtered/1` for it. Any new replicated setting must be added both to `Cluster.export_config` and here
- `terraform-provider/` — Go Terraform/OpenTofu provider over `/api/v1`: `elihole_adlist`, `elihole_blocked_domain`, `elihole_allowed_domain`, `elihole_local_dns_record`, `elihole_settings` (singleton; destroy = state only), `elihole_cluster_node` (api_key kept from config, never read back; Read rebinds by name when the id vanished — slave re-registered). Validators reject any value the server would rewrite (no perpetual diffs) — keep them in sync with server normalization (own `go.mod`, `make check` = gofmt + vet + acceptance tests against an in-process fake API; `ELIHOLE_ENDPOINT`/`ELIHOLE_API_KEY` to run them against a real instance). Spec: `specs/001-terraform-provider/`

## Project guidelines

- Use `mix precommit` alias when you are done with all changes and fix any pending issues
- Use the already included and available `:req` (`Req`) library for HTTP requests, **avoid** `:httpoison`, `:tesla`, and `:httpc`. Req is included by default and is the preferred HTTP client for Phoenix apps

### Phoenix v1.8 guidelines

- **Always** begin your LiveView templates with `<Layouts.app flash={@flash} ...>` which wraps all inner content
- The `MyAppWeb.Layouts` module is aliased in the `my_app_web.ex` file, so you can use it without needing to alias it again
- Anytime you run into errors with no `current_scope` assign:
  - You failed to follow the Authenticated Routes guidelines, or you failed to pass `current_scope` to `<Layouts.app>`
  - **Always** fix the `current_scope` error by moving your routes to the proper `live_session` and ensure you pass `current_scope` as needed
- Phoenix v1.8 moved the `<.flash_group>` component to the `Layouts` module. You are **forbidden** from calling `<.flash_group>` outside of the `layouts.ex` module
- Out of the box, `core_components.ex` imports an `<.icon name="hero-x-mark" class="w-5 h-5"/>` component for hero icons. **Always** use the `<.icon>` component for icons, **never** use `Heroicons` modules or similar
- **Always** use the imported `<.input>` component for form inputs from `core_components.ex` when available. `<.input>` is imported and using it will save steps and prevent errors
- If you override the default input classes (`<.input class="myclass px-2 py-1 rounded-lg">)`) class with your own values, no default classes are inherited, so your
custom classes must fully style the input

### JS and CSS guidelines

- **Use Tailwind CSS classes and custom CSS rules** to create polished, responsive, and visually stunning interfaces.
- Tailwindcss v4 **no longer needs a tailwind.config.js** and uses a new import syntax in `app.css`:

      @import "tailwindcss" source(none);
      @source "../css";
      @source "../js";
      @source "../../lib/my_app_web";

- **Always use and maintain this import syntax** in the app.css file for projects generated with `phx.new`
- **Never** use `@apply` when writing raw css
- **Always** manually write your own tailwind-based components instead of using daisyUI for a unique, world-class design
- Out of the box **only the app.js and app.css bundles are supported**
  - You cannot reference an external vendor'd script `src` or link `href` in the layouts
  - You must import the vendor deps into app.js and app.css to use them
  - **Never write inline <script>custom js</script> tags within templates**

### UI/UX & design guidelines

- **Produce world-class UI designs** with a focus on usability, aesthetics, and modern design principles
- Implement **subtle micro-interactions** (e.g., button hover effects, and smooth transitions)
- Ensure **clean typography, spacing, and layout balance** for a refined, premium look
- Focus on **delightful details** like hover effects, loading states, and smooth page transitions


<!-- usage-rules-start -->

<!-- phoenix:elixir-start -->
## Elixir guidelines

- Elixir lists **do not support index based access via the access syntax**

  **Never do this (invalid)**:

      i = 0
      mylist = ["blue", "green"]
      mylist[i]

  Instead, **always** use `Enum.at`, pattern matching, or `List` for index based list access, ie:

      i = 0
      mylist = ["blue", "green"]
      Enum.at(mylist, i)

- Elixir variables are immutable, but can be rebound, so for block expressions like `if`, `case`, `cond`, etc
  you *must* bind the result of the expression to a variable if you want to use it and you CANNOT rebind the result inside the expression, ie:

      # INVALID: we are rebinding inside the `if` and the result never gets assigned
      if connected?(socket) do
        socket = assign(socket, :val, val)
      end

      # VALID: we rebind the result of the `if` to a new variable
      socket =
        if connected?(socket) do
          assign(socket, :val, val)
        end

- **Never** nest multiple modules in the same file as it can cause cyclic dependencies and compilation errors
- **Never** use map access syntax (`changeset[:field]`) on structs as they do not implement the Access behaviour by default. For regular structs, you **must** access the fields directly, such as `my_struct.field` or use higher level APIs that are available on the struct if they exist, `Ecto.Changeset.get_field/2` for changesets
- Elixir's standard library has everything necessary for date and time manipulation. Familiarize yourself with the common `Time`, `Date`, `DateTime`, and `Calendar` interfaces by accessing their documentation as necessary. **Never** install additional dependencies unless asked or for date/time parsing (which you can use the `date_time_parser` package)
- Don't use `String.to_atom/1` on user input (memory leak risk)
- Predicate function names should not start with `is_` and should end in a question mark. Names like `is_thing` should be reserved for guards
- Elixir's builtin OTP primitives like `DynamicSupervisor` and `Registry`, require names in the child spec, such as `{DynamicSupervisor, name: MyApp.MyDynamicSup}`, then you can use `DynamicSupervisor.start_child(MyApp.MyDynamicSup, child_spec)`
- Use `Task.async_stream(collection, callback, options)` for concurrent enumeration with back-pressure. The majority of times you will want to pass `timeout: :infinity` as option

## Mix guidelines

- Read the docs and options before using tasks (by using `mix help task_name`)
- To debug test failures, run tests in a specific file with `mix test test/my_test.exs` or run all previously failed tests with `mix test --failed`
- `mix deps.clean --all` is **almost never needed**. **Avoid** using it unless you have good reason

## Test guidelines

- **Always use `start_supervised!/1`** to start processes in tests as it guarantees cleanup between tests
- **Avoid** `Process.sleep/1` and `Process.alive?/1` in tests
  - Instead of sleeping to wait for a process to finish, **always** use `Process.monitor/1` and assert on the DOWN message:

      ref = Process.monitor(pid)
      assert_receive {:DOWN, ^ref, :process, ^pid, :normal}

   - Instead of sleeping to synchronize before the next call, **always** use `_ = :sys.get_state/1` to ensure the process has handled prior messages
<!-- phoenix:elixir-end -->

<!-- phoenix:phoenix-start -->
## Phoenix guidelines

- Remember Phoenix router `scope` blocks include an optional alias which is prefixed for all routes within the scope. **Always** be mindful of this when creating routes within a scope to avoid duplicate module prefixes.

- You **never** need to create your own `alias` for route definitions! The `scope` provides the alias, ie:

      scope "/admin", AppWeb.Admin do
        pipe_through :browser

        live "/users", UserLive, :index
      end

  the UserLive route would point to the `AppWeb.Admin.UserLive` module

- `Phoenix.View` no longer is needed or included with Phoenix, don't use it
<!-- phoenix:phoenix-end -->

<!-- phoenix:ecto-start -->
## Ecto Guidelines

- **Always** preload Ecto associations in queries when they'll be accessed in templates, ie a message that needs to reference the `message.user.email`
- Remember `import Ecto.Query` and other supporting modules when you write `seeds.exs`
- `Ecto.Schema` fields always use the `:string` type, even for `:text`, columns, ie: `field :name, :string`
- `Ecto.Changeset.validate_number/2` **DOES NOT SUPPORT the `:allow_nil` option**. By default, Ecto validations only run if a change for the given field exists and the change value is not nil, so such as option is never needed
- You **must** use `Ecto.Changeset.get_field(changeset, :field)` to access changeset fields
- Fields which are set programmatically, such as `user_id`, must not be listed in `cast` calls or similar for security purposes. Instead they must be explicitly set when creating the struct
- **Always** invoke `mix ecto.gen.migration migration_name_using_underscores` when generating migration files, so the correct timestamp and conventions are applied
<!-- phoenix:ecto-end -->

<!-- phoenix:html-start -->
## Phoenix HTML guidelines

- Phoenix templates **always** use `~H` or .html.heex files (known as HEEx), **never** use `~E`
- **Always** use the imported `Phoenix.Component.form/1` and `Phoenix.Component.inputs_for/1` function to build forms. **Never** use `Phoenix.HTML.form_for` or `Phoenix.HTML.inputs_for` as they are outdated
- When building forms **always** use the already imported `Phoenix.Component.to_form/2` (`assign(socket, form: to_form(...))` and `<.form for={@form} id="msg-form">`), then access those forms in the template via `@form[:field]`
- **Always** add unique DOM IDs to key elements (like forms, buttons, etc) when writing templates, these IDs can later be used in tests (`<.form for={@form} id="product-form">`)
- For "app wide" template imports, you can import/alias into the `my_app_web.ex`'s `html_helpers` block, so they will be available to all LiveViews, LiveComponent's, and all modules that do `use MyAppWeb, :html` (replace "my_app" by the actual app name)

- Elixir supports `if/else` but **does NOT support `if/else if` or `if/elsif`**. **Never use `else if` or `elseif` in Elixir**, **always** use `cond` or `case` for multiple conditionals.

  **Never do this (invalid)**:

      <%= if condition do %>
        ...
      <% else if other_condition %>
        ...
      <% end %>

  Instead **always** do this:

      <%= cond do %>
        <% condition -> %>
          ...
        <% condition2 -> %>
          ...
        <% true -> %>
          ...
      <% end %>

- HEEx require special tag annotation if you want to insert literal curly's like `{` or `}`. If you want to show a textual code snippet on the page in a `<pre>` or `<code>` block you *must* annotate the parent tag with `phx-no-curly-interpolation`:

      <code phx-no-curly-interpolation>
        let obj = {key: "val"}
      </code>

  Within `phx-no-curly-interpolation` annotated tags, you can use `{` and `}` without escaping them, and dynamic Elixir expressions can still be used with `<%= ... %>` syntax

- HEEx class attrs support lists, but you must **always** use list `[...]` syntax. You can use the class list syntax to conditionally add classes, **always do this for multiple class values**:

      <a class={[
        "px-2 text-white",
        @some_flag && "py-5",
        if(@other_condition, do: "border-red-500", else: "border-blue-100"),
        ...
      ]}>Text</a>

  and **always** wrap `if`'s inside `{...}` expressions with parens, like done above (`if(@other_condition, do: "...", else: "...")`)

  and **never** do this, since it's invalid (note the missing `[` and `]`):

      <a class={
        "px-2 text-white",
        @some_flag && "py-5"
      }> ...
      => Raises compile syntax error on invalid HEEx attr syntax

- **Never** use `<% Enum.each %>` or non-for comprehensions for generating template content, instead **always** use `<%= for item <- @collection do %>`
- HEEx HTML comments use `<%!-- comment --%>`. **Always** use the HEEx HTML comment syntax for template comments (`<%!-- comment --%>`)
- HEEx allows interpolation via `{...}` and `<%= ... %>`, but the `<%= %>` **only** works within tag bodies. **Always** use the `{...}` syntax for interpolation within tag attributes, and for interpolation of values within tag bodies. **Always** interpolate block constructs (if, cond, case, for) within tag bodies using `<%= ... %>`.

  **Always** do this:

      <div id={@id}>
        {@my_assign}
        <%= if @some_block_condition do %>
          {@another_assign}
        <% end %>
      </div>

  and **Never** do this – the program will terminate with a syntax error:

      <%!-- THIS IS INVALID NEVER EVER DO THIS --%>
      <div id="<%= @invalid_interpolation %>">
        {if @invalid_block_construct do}
        {end}
      </div>
<!-- phoenix:html-end -->

<!-- phoenix:liveview-start -->
## Phoenix LiveView guidelines

- **Never** use the deprecated `live_redirect` and `live_patch` functions, instead **always** use the `<.link navigate={href}>` and  `<.link patch={href}>` in templates, and `push_navigate` and `push_patch` functions LiveViews
- **Avoid LiveComponent's** unless you have a strong, specific need for them
- LiveViews should be named like `AppWeb.WeatherLive`, with a `Live` suffix. When you go to add LiveView routes to the router, the default `:browser` scope is **already aliased** with the `AppWeb` module, so you can just do `live "/weather", WeatherLive`

### LiveView streams

- **Always** use LiveView streams for collections for assigning regular lists to avoid memory ballooning and runtime termination with the following operations:
  - basic append of N items - `stream(socket, :messages, [new_msg])`
  - resetting stream with new items - `stream(socket, :messages, [new_msg], reset: true)` (e.g. for filtering items)
  - prepend to stream - `stream(socket, :messages, [new_msg], at: -1)`
  - deleting items - `stream_delete(socket, :messages, msg)`

- When using the `stream/3` interfaces in the LiveView, the LiveView template must 1) always set `phx-update="stream"` on the parent element, with a DOM id on the parent element like `id="messages"` and 2) consume the `@streams.stream_name` collection and use the id as the DOM id for each child. For a call like `stream(socket, :messages, [new_msg])` in the LiveView, the template would be:

      <div id="messages" phx-update="stream">
        <div :for={{id, msg} <- @streams.messages} id={id}>
          {msg.text}
        </div>
      </div>

- LiveView streams are *not* enumerable, so you cannot use `Enum.filter/2` or `Enum.reject/2` on them. Instead, if you want to filter, prune, or refresh a list of items on the UI, you **must refetch the data and re-stream the entire stream collection, passing reset: true**:

      def handle_event("filter", %{"filter" => filter}, socket) do
        # re-fetch the messages based on the filter
        messages = list_messages(filter)

        {:noreply,
         socket
         |> assign(:messages_empty?, messages == [])
         # reset the stream with the new messages
         |> stream(:messages, messages, reset: true)}
      end

- LiveView streams *do not support counting or empty states*. If you need to display a count, you must track it using a separate assign. For empty states, you can use Tailwind classes:

      <div id="tasks" phx-update="stream">
        <div class="hidden only:block">No tasks yet</div>
        <div :for={{id, task} <- @streams.tasks} id={id}>
          {task.name}
        </div>
      </div>

  The above only works if the empty state is the only HTML block alongside the stream for-comprehension.

- When updating an assign that should change content inside any streamed item(s), you MUST re-stream the items
  along with the updated assign:

      def handle_event("edit_message", %{"message_id" => message_id}, socket) do
        message = Chat.get_message!(message_id)
        edit_form = to_form(Chat.change_message(message, %{content: message.content}))

        # re-insert message so @editing_message_id toggle logic takes effect for that stream item
        {:noreply,
         socket
         |> stream_insert(:messages, message)
         |> assign(:editing_message_id, String.to_integer(message_id))
         |> assign(:edit_form, edit_form)}
      end

  And in the template:

      <div id="messages" phx-update="stream">
        <div :for={{id, message} <- @streams.messages} id={id} class="flex group">
          {message.username}
          <%= if @editing_message_id == message.id do %>
            <%!-- Edit mode --%>
            <.form for={@edit_form} id="edit-form-#{message.id}" phx-submit="save_edit">
              ...
            </.form>
          <% end %>
        </div>
      </div>

- **Never** use the deprecated `phx-update="append"` or `phx-update="prepend"` for collections

### LiveView JavaScript interop

- Remember anytime you use `phx-hook="MyHook"` and that JS hook manages its own DOM, you **must** also set the `phx-update="ignore"` attribute
- **Always** provide an unique DOM id alongside `phx-hook` otherwise a compiler error will be raised

LiveView hooks come in two flavors, 1) colocated js hooks for "inline" scripts defined inside HEEx,
and 2) external `phx-hook` annotations where JavaScript object literals are defined and passed to the `LiveSocket` constructor.

#### Inline colocated js hooks

**Never** write raw embedded `<script>` tags in heex as they are incompatible with LiveView.
Instead, **always use a colocated js hook script tag (`:type={Phoenix.LiveView.ColocatedHook}`)
when writing scripts inside the template**:

    <input type="text" name="user[phone_number]" id="user-phone-number" phx-hook=".PhoneNumber" />
    <script :type={Phoenix.LiveView.ColocatedHook} name=".PhoneNumber">
      export default {
        mounted() {
          this.el.addEventListener("input", e => {
            let match = this.el.value.replace(/\D/g, "").match(/^(\d{3})(\d{3})(\d{4})$/)
            if(match) {
              this.el.value = `${match[1]}-${match[2]}-${match[3]}`
            }
          })
        }
      }
    </script>

- colocated hooks are automatically integrated into the app.js bundle
- colocated hooks names **MUST ALWAYS** start with a `.` prefix, i.e. `.PhoneNumber`

#### External phx-hook

External JS hooks (`<div id="myhook" phx-hook="MyHook">`) must be placed in `assets/js/` and passed to the
LiveSocket constructor:

    const MyHook = {
      mounted() { ... }
    }
    let liveSocket = new LiveSocket("/live", Socket, {
      hooks: { MyHook }
    });

#### Pushing events between client and server

Use LiveView's `push_event/3` when you need to push events/data to the client for a phx-hook to handle.
**Always** return or rebind the socket on `push_event/3` when pushing events:

    # re-bind socket so we maintain event state to be pushed
    socket = push_event(socket, "my_event", %{...})

    # or return the modified socket directly:
    def handle_event("some_event", _, socket) do
      {:noreply, push_event(socket, "my_event", %{...})}
    end

Pushed events can then be picked up in a JS hook with `this.handleEvent`:

    mounted() {
      this.handleEvent("my_event", data => console.log("from server:", data));
    }

Clients can also push an event to the server and receive a reply with `this.pushEvent`:

    mounted() {
      this.el.addEventListener("click", e => {
        this.pushEvent("my_event", { one: 1 }, reply => console.log("got reply from server:", reply));
      })
    }

Where the server handled it via:

    def handle_event("my_event", %{"one" => 1}, socket) do
      {:reply, %{two: 2}, socket}
    end

### LiveView tests

- `Phoenix.LiveViewTest` module and `LazyHTML` (included) for making your assertions
- Form tests are driven by `Phoenix.LiveViewTest`'s `render_submit/2` and `render_change/2` functions
- Come up with a step-by-step test plan that splits major test cases into small, isolated files. You may start with simpler tests that verify content exists, gradually add interaction tests
- **Always reference the key element IDs you added in the LiveView templates in your tests** for `Phoenix.LiveViewTest` functions like `element/2`, `has_element/2`, selectors, etc
- **Never** tests again raw HTML, **always** use `element/2`, `has_element/2`, and similar: `assert has_element?(view, "#my-form")`
- Instead of relying on testing text content, which can change, favor testing for the presence of key elements
- Focus on testing outcomes rather than implementation details
- Be aware that `Phoenix.Component` functions like `<.form>` might produce different HTML than expected. Test against the output HTML structure, not your mental model of what you expect it to be
- When facing test failures with element selectors, add debug statements to print the actual HTML, but use `LazyHTML` selectors to limit the output, ie:

      html = render(view)
      document = LazyHTML.from_fragment(html)
      matches = LazyHTML.filter(document, "your-complex-selector")
      IO.inspect(matches, label: "Matches")

### Form handling

#### Creating a form from params

If you want to create a form based on `handle_event` params:

    def handle_event("submitted", params, socket) do
      {:noreply, assign(socket, form: to_form(params))}
    end

When you pass a map to `to_form/1`, it assumes said map contains the form params, which are expected to have string keys.

You can also specify a name to nest the params:

    def handle_event("submitted", %{"user" => user_params}, socket) do
      {:noreply, assign(socket, form: to_form(user_params, as: :user))}
    end

#### Creating a form from changesets

When using changesets, the underlying data, form params, and errors are retrieved from it. The `:as` option is automatically computed too. E.g. if you have a user schema:

    defmodule MyApp.Users.User do
      use Ecto.Schema
      ...
    end

And then you create a changeset that you pass to `to_form`:

    %MyApp.Users.User{}
    |> Ecto.Changeset.change()
    |> to_form()

Once the form is submitted, the params will be available under `%{"user" => user_params}`.

In the template, the form form assign can be passed to the `<.form>` function component:

    <.form for={@form} id="todo-form" phx-change="validate" phx-submit="save">
      <.input field={@form[:field]} type="text" />
    </.form>

Always give the form an explicit, unique DOM ID, like `id="todo-form"`.

#### Avoiding form errors

**Always** use a form assigned via `to_form/2` in the LiveView, and the `<.input>` component in the template. In the template **always access forms this**:

    <%!-- ALWAYS do this (valid) --%>
    <.form for={@form} id="my-form">
      <.input field={@form[:field]} type="text" />
    </.form>

And **never** do this:

    <%!-- NEVER do this (invalid) --%>
    <.form for={@changeset} id="my-form">
      <.input field={@changeset[:field]} type="text" />
    </.form>

- You are FORBIDDEN from accessing the changeset in the template as it will cause errors
- **Never** use `<.form let={f} ...>` in the template, instead **always use `<.form for={@form} ...>`**, then drive all form references from the form assign as in `@form[:field]`. The UI should **always** be driven by a `to_form/2` assigned in the LiveView module that is derived from a changeset
<!-- phoenix:liveview-end -->

<!-- usage-rules-end -->