# EliHole

DNS sinkhole built with Elixir and Phoenix. Like Pi-hole, but in Elixir.

## Features

### DNS Engine

- UDP DNS server with upstream forwarding via `:gen_udp`
- **DNS-over-HTTPS (DoH, RFC 8484)** — `GET /dns-query?dns=<base64url>` and `POST` (`application/dns-message`); TLS terminated by the endpoint or a reverse proxy
- **DNS-over-TLS (DoT, RFC 7858)** — TLS listener (default port 853), length-prefixed framing, keep-alive with idle timeout; auto-disabled until a cert/key is configured
- **Race resolution** — queries 2 upstreams in parallel, returns fastest response
- Fallback to remaining upstreams if racers fail
- DNS response caching with configurable TTL (ETS, default 300s)
- Blocked domains return `0.0.0.0` for A records, NXDOMAIN for others
- Upstream speed tracking with weighted random selection
- **Rate limiting** — optional per-client (source-IP) query throttling; excess queries are refused (REFUSED) before any upstream lookup and logged as `rate_limited`. Off by default, configurable queries/sec at `/admin/settings`
- All transports (UDP / DoT / DoH) share one `DNS.Handler` — blocking, caching, DNSSEC, and rate limiting behave identically; each query is tagged with its transport in the log

### Local DNS

- Custom domain-to-IP mappings (A, AAAA, CNAME records)
- ETS-backed lookup — resolved before upstream forwarding
- Admin UI at `/admin/local-dns` with CRUD, search, pagination
- Bulk import from Pi-hole `custom.list` / `/etc/hosts` format
- Included in teleporter export/import

### Blocking

- **Exact match** — `ads.example.com`
- **Wildcard match** — `*.example.com` blocks all subdomains
- **Regex match** — `/(ads|tracking)\..*\.com/` (case-insensitive; the pattern is stored as written, only trimmed)
- **CNAME deep inspection** — inspects the answer section of resolved responses and blocks clean-looking domains whose CNAME target points to a blocked domain (CNAME cloaking defense); whitelist still overrides
- **Pause blocking** — temporarily disable all blocking for 1/5/15/60 minutes from the dashboard; live countdown, auto-resumes at expiry, survives a restart, whitelist/local DNS/cache unaffected
- ETS-backed lookup for sub-millisecond blocking decisions
- Manual blocklist entry CRUD with search and pagination
- Bulk import from hosts-file or domain-list formats

### Whitelist

- **Allowlist** — whitelisted domains always bypass the blocklist, even when a blocklist rule matches
- Same matching modes as blocking: exact / wildcard / regex
- ETS-backed lookup, evaluated before serving a blocked response
- Admin UI at `/admin/whitelist` with CRUD, search, pagination, bulk domain import
- Included in teleporter export/import and cluster sync

### Gravity (Adlist Sync)

- Subscribe to remote adlist URLs (same format as Pi-hole)
- Scheduled auto-update every 24 hours
- Manual "Update Now" from admin UI
- Concurrent download (up to 4 lists in parallel)
- Deduplication via `ON CONFLICT DO NOTHING`
- Per-adlist domain count tracking

### Cluster (Master-Slave)

- **Push-based replication** — master pushes config to slaves on change
- **Stats aggregation** — slaves push query stats to master every 30s
- **Auto-registration** — slaves register with master on startup, get initial config
- **Debounced sync** — rapid config changes coalesced into single push (3s window)
- **Health monitoring** — master tracks slave status, marks offline after 120s
- **Synced data**: adlists, custom blocklist entries, local DNS records, upstreams, cache TTL
- Slaves run gravity independently with synced adlist URLs
- Admin UI at `/admin/cluster` — add/remove nodes, view status, trigger manual push
- API key auth via `X-Cluster-Key` header
- REST API `/api/v1` (Bearer `API_KEY`, falls back to `MCP_API_KEY`) — CRUD for adlists, blocklist/whitelist entries, local DNS records and cluster nodes (master only), read/update of replicated settings (upstreams, cache TTL); used by the Terraform/OpenTofu provider (`terraform-provider/`)
- MCP server at `POST /mcp` (Bearer `MCP_API_KEY`) — manage nodes, push config, block/allow domains cluster-wide from Claude Code or any MCP client
- Roles: `standalone` (default), `master`, `slave` — set via `INSTANCE_ROLE` env var
- **Slave is read-only for replicated config** — blocklist, whitelist, adlists, local DNS, upstreams, cache TTL and teleporter import are refused on a slave (the master would overwrite them), with an error pointing at `CLUSTER_MASTER_URL`: admin UI shows a banner with a link to the master, disables the edit controls and rejects the events server-side; `POST /api/cluster/register` and `/api/cluster/stats` return `409 {"error", "master_url"}`; MCP tools return the master URL in the error. Node-local settings (DNSSEC enforce, rate limit, pause, query-log clear, gravity run, cache flush) stay editable on a slave

### Teleporter (Import/Export)

- Import Pi-hole teleporter backups (`.tar.gz`)
  - Blacklists (exact + regex), whitelists (exact + regex), DNS providers, adlists, local DNS (`custom.list`)
  - Reports skipped items (clients, groups)
- Import EliHole's own backups (blocklist + whitelist + providers + local DNS)
- Export current config as `.tar.gz` (blocklist + whitelist entries + providers + local DNS)
- Auto-detect backup format (Pi-hole vs EliHole)

### Admin Panel (LiveView)

- **Dashboard** (`/admin`) — query totals, resolved/blocked/failed counts, queries/sec, a 24h queries-over-time chart (10-min buckets, allowed/blocked/failed stacked), top domains, top clients, cache stats, fastest upstream. A **Today / 7 days / 30 days** period toggle re-scopes the totals, breakdowns, and top lists, and shows a per-day "daily totals" trend chart for the multi-day views
- **Query Log** (`/admin/queries`) — real-time query stream via PubSub (capped live ring), per-query status/timing/upstream. History is persisted to Postgres (`query_logs`, 30-day retention) and the ETS ring + aggregates are rehydrated on boot, so the log survives a restart
- **Long-term statistics** — every stat (totals, status/DNSSEC breakdowns, top domains/clients) comes from per-UTC-day aggregate ETS counters (atomic `update_counter`, 30-day retention), not from scanning a 10k full-entry log. Stat functions take a `Date` or a `Date.Range`; a range sums the daily counters, giving true daily/weekly/monthly figures, while `daily_series/1` feeds the per-day trend chart. The live ring (1k) only feeds the real-time stream and queries/sec gauge. All three ETS tables are mirrored to Postgres and rebuilt on restart (`EliHole.DNS.QueryHistory`)
- **Blocklist** (`/admin/blocklist`) — search, add/edit/delete entries, toggle enable/disable, pagination
- **Whitelist** (`/admin/whitelist`) — allowlist domains that bypass the blocklist; search, CRUD, bulk import, pagination
- **Gravity** (`/admin/gravity`) — adlist management, add/remove URLs, trigger update, view status
- **Local DNS** (`/admin/local-dns`) — custom domain records (A/AAAA/CNAME), bulk import, search
- **Cluster** (`/admin/cluster`) — master: add/remove slave nodes, view stats, push config; slave: connection status; standalone: setup instructions
- **Settings** (`/admin/settings`) — DNSSEC enforcement toggle, rate-limiting toggle + queries/sec, upstream DNS providers (presets: Google/Cloudflare/Quad9 + custom), cache TTL, flush cache, upstream speed table, teleporter import/export

### Auth

- Admin user via `ADMIN_USERNAME` / `ADMIN_PASSWORD` env vars (min 8 chars for password)
- Session-based login with password hashing (bcrypt)
- First-run setup page at `/setup`
- Auth-protected `/admin/*` routes

### Observability

- **Health check** — `GET /api/health` returns JSON (`{"status":"ok"|"degraded","checks":{...}}`) probing the database and core DNS GenServers; `200` healthy / `503` degraded for orchestrator probes (Docker/k8s)
- **Prometheus metrics** — `GET /metrics` text exposition (v0.0.4): per-status query counts, queries/sec, DNSSEC verdicts, cache entries/TTL, component liveness
- Sentry/GlitchTip integration for error tracking
- Phoenix LiveDashboard in dev mode (`/dev/dashboard`)
- Telemetry metrics

## Quick Start

```bash
cp .env.example .env
# edit .env with your DATABASE_URL and generate SECRET_KEY_BASE
make setup
make server
```

- Web UI: http://localhost:4410
- Admin panel: http://localhost:4410/admin
- DNS server listens on UDP port **5354** by default

Test DNS resolution:

```bash
dig @127.0.0.1 -p 5354 google.com
# second request serves from cache
dig @127.0.0.1 -p 5354 google.com
```

### Encrypted DNS (DoH / DoT)

DoH works out of the box at `/dns-query` (TLS terminated by the endpoint or a
reverse proxy). DoT stays disabled until a certificate is configured — generate a
self-signed pair for local testing, then set the paths in `.env`:

```bash
mix phx.gen.cert                       # writes priv/cert/selfsigned{,_key}.pem
# .env: DOT_PORT=8853 (use >1024 to avoid root), DOT_CERT_PATH=..., DOT_KEY_PATH=...
make server                            # log shows "DNS-over-TLS listening on TCP port 8853"

make dev.validate.encrypted            # smoke-test DoH (GET/POST) + DoT against the running server
```

> Self-signed certs work for `dig`/`kdig` and `systemd-resolved` (opportunistic),
> but Android Private DNS / iOS reject them. For those, use a publicly-trusted
> cert (e.g. Let's Encrypt via DNS-01).

## Configuration

| Variable             | Default                 | Description                                                |
| -------------------- | ----------------------- | ---------------------------------------------------------- |
| `DNS_PORT`           | `5354`                  | UDP port for DNS server                                    |
| `DNS_UPSTREAMS`      | `8.8.8.8:53,8.8.4.4:53` | Comma-separated upstream DNS servers                       |
| `PHX_PORT` / `PORT`  | `4410`                  | Web UI port                                                |
| `PHX_HOST`           | `localhost`             | Hostname for URL generation                                |
| `PHX_SCHEME`         | `http`                  | URL scheme (`http` or `https` behind reverse proxy)        |
| `DATABASE_URL`       | (dev default)           | PostgreSQL connection string                               |
| `SECRET_KEY_BASE`    | (required)              | Phoenix secret key                                         |
| `ADMIN_USERNAME`     | (none)                  | Admin username (created on startup)                        |
| `ADMIN_PASSWORD`     | (none)                  | Admin password (min 8 characters)                          |
| `FORCE_SSL`          | `false`                 | Set `true` behind TLS-terminating reverse proxy            |
| `DOT_PORT`           | `853`                   | DNS-over-TLS listener port (use >1024 to run without root) |
| `DOT_CERT_PATH`      | (none)                  | TLS certificate (PEM) — DoT disabled until set + present   |
| `DOT_KEY_PATH`       | (none)                  | TLS private key (PEM) — DoT disabled until set + present   |
| `SENTRY_DSN`         | (none)                  | GlitchTip/Sentry DSN for error tracking                    |
| `INSTANCE_ROLE`      | `standalone`            | Cluster role: `master`, `slave`, or `standalone`           |
| `CLUSTER_API_KEY`    | (none)                  | Shared secret for cluster API auth                         |
| `CLUSTER_MASTER_URL` | (none)                  | Master URL (slave only), e.g. `http://master:4000`         |
| `INSTANCE_NAME`      | auto                    | Node name for cluster identification                       |
| `INSTANCE_URL`       | (none)                  | This instance's URL reachable by master (slave only)       |
| `MCP_API_KEY`        | (none)                  | Bearer token for the `/mcp` endpoint — MCP off until set   |
| `API_KEY`            | (`MCP_API_KEY`)         | Bearer token for the REST API `/api/v1` — off if neither set |

## Architecture

```
Client DNS query (UDP)
        |
  DNS.Server (GenServer, :gen_udp)
        |
  DNS.Blocklist (ETS: exact + wildcard + regex)
        |  blocked? --> return 0.0.0.0 / NXDOMAIN
        |  allowed? v
  DNS.LocalDNS (ETS: custom A/AAAA/CNAME records)
        |  local match? --> return custom response
        |  no match? v
  DNS.Cache (ETS, configurable TTL)
        |  hit? --> return cached response
        |  miss? v
  DNS.Resolver (race 2 upstreams, fallback to rest)
        |
  DNS.SpeedTracker (weighted upstream selection)
        |
  DNS.QueryLog (ETS + Postgres-backed, PubSub broadcast)
        |  (off critical path) DNSSEC.Validator — chain-of-trust from root
        |                      tags each query secure / insecure / bogus
        |
  LiveView admin panel (real-time updates, DNSSEC column)
```

### Key Modules

| Module                       | Role                                                                          |
| ---------------------------- | ----------------------------------------------------------------------------- |
| `EliHole.DNS.Server`         | UDP listener (GenServer, `:gen_udp`)                                          |
| `EliHole.DNS.Resolver`       | Race resolution + fallback forwarding                                         |
| `EliHole.DNS.Cache`          | ETS response cache with TTL                                                   |
| `EliHole.DNS.Blocklist`      | ETS-backed domain blocking (exact/wildcard/regex)                             |
| `EliHole.DNS.Whitelist`      | ETS-backed allowlist; bypasses blocklist (exact/wildcard/regex)               |
| `EliHole.DNS.SpeedTracker`   | Upstream latency tracking + weighted selection                                |
| `EliHole.DNS.RateLimiter`    | Per-client (source-IP) query throttling (ETS atomic counters, off by default) |
| `EliHole.DNS.Gravity`        | Scheduled adlist download and sync                                            |
| `EliHole.DNS.QueryLog`       | ETS query history + PubSub broadcast, mirrored to Postgres                    |
| `EliHole.DNS.QueryHistory`   | Postgres persistence + restart rehydration for the query log                  |
| `EliHole.DNSSEC.Validator`   | Chain-of-trust validation root→name (secure/insecure/bogus)                   |
| `EliHole.DNSSEC.Client`      | DNSKEY/DS fetch (DO bit, UDP+TCP) + ETS cache                                 |
| `EliHole.DNSSEC.Config`      | DNSSEC enforcement toggle (ETS + DB-persisted)                                |
| `EliHole.DNSSEC.Denial`      | NSEC/NSEC3 denial-of-existence (anti-downgrade)                               |
| `EliHole.DNS.LocalDNS`       | Custom local domain records (ETS GenServer)                                   |
| `EliHole.DNS.Teleporter`     | Pi-hole/EliHole backup import/export                                          |
| `EliHole.DNS.Providers`      | Upstream DNS provider CRUD                                                    |
| `EliHole.DNS.Cluster`        | Cluster context: config export/import, node CRUD, push logic                  |
| `EliHole.DNS.ClusterManager` | Master GenServer: PubSub → debounced push to slaves, stats ETS                |
| `EliHole.DNS.ClusterSync`    | Slave GenServer: register with master, push stats periodically                |
| `EliHole.Accounts`           | Admin user management                                                         |

## Docker

App runs with `network_mode: host` for low-latency UDP — binds directly to host ports.

```bash
cp .env.example .env
# edit .env: set SECRET_KEY_BASE, ADMIN_USERNAME, ADMIN_PASSWORD

# Start app + Postgres
docker compose up -d
```

Migrations run automatically on startup. Ports are configured via `.env`:

| Variable   | Default | Description          |
| ---------- | ------- | -------------------- |
| `PHX_PORT` | `4410`  | Web UI port on host  |
| `DNS_PORT` | `5354`  | DNS UDP port on host |

Postgres binds to `127.0.0.1:5432` only (not exposed externally).

Default admin credentials: `admin` / `administrator` — change via env vars for production.

### Deploy to a remote host

Requirements on the host: Docker + **Compose v2** (`docker compose`, _not_ the legacy
`docker-compose` v1 — v1 fails on the `${VAR:?}` interpolation in `docker-compose.yml`).
If only v1 is present, drop the v2 plugin into `~/.docker/cli-plugins/docker-compose`
(no root needed).

```bash
# on the host
git clone <repo-url> eli-hole && cd eli-hole
cp .env.example .env
# set SECRET_KEY_BASE (openssl rand -base64 48), PHX_HOST,
# ADMIN_PASSWORD, DNS_PORT, DNS_UPSTREAMS
docker compose up -d        # builds image, starts Postgres + app, auto-migrates
```

**Binding DNS to port 53.** The app container runs as a non-root user, so it cannot bind
a privileged port (`<1024`) in host-network mode. To serve DNS on the standard port 53, either:

- run the app as root via a `docker-compose.override.yml`, then set `DNS_PORT=53`:
  ```yaml
  services:
    app:
      user: "0:0"
  ```
- or keep `DNS_PORT=5354` (default) and redirect 53→5354 with iptables (see below).

**Low-RAM hosts.** The Elixir release build is memory-hungry (>1 GB peak). On a small box,
build the image on a beefier machine and ship it instead of building on the host:

```bash
# on build machine
docker build -t eli-hole-app .
docker save eli-hole-app | gzip | ssh HOST 'gunzip | docker load'
# on host: docker compose up -d   (reuses the loaded image, skips the build)
```

**Updating:** `git pull && docker compose up -d --build` (migrations re-run on boot).
The `Makefile` wraps this as `make update` / `make redeploy`.

### Production cluster (master/slave)

For a real (non-demo) cluster, set matching env on each node. All nodes share one
`CLUSTER_API_KEY` (auth is an `x-cluster-key` header, validated in **both** directions),
and master and slave must reach each other's web port.

Master `.env`:

```
INSTANCE_ROLE=master
CLUSTER_API_KEY=<shared-secret>
INSTANCE_NAME=<name>
```

Slave `.env`:

```
INSTANCE_ROLE=slave
CLUSTER_API_KEY=<shared-secret>          # identical to master
CLUSTER_MASTER_URL=http://<master-host>:4410
INSTANCE_URL=http://<this-host>:4410     # reachable by master, for config push-back
INSTANCE_NAME=<name>
```

Recreate the app container after editing `.env` (`docker compose up -d`). On boot the slave
registers with the master and pulls its config (adlists/blocklist/whitelist); the master then
debounce-pushes config on every change and the slave pushes stats every 30s. Confirm with the
slave log line `Registered with master successfully` and `/admin/cluster` on the master.

> **Gotcha:** a `.env` without a trailing newline glues an appended variable onto the last
> line. End the file with a newline before appending (`sed -i -e '$a\' .env`).

### MCP: managing the cluster from an AI agent

The master exposes a [Model Context Protocol](https://modelcontextprotocol.io) server at
`POST /mcp` (Streamable HTTP, JSON responses, stateless). Set `MCP_API_KEY` in the master's
`.env` (separate from `CLUSTER_API_KEY` — every slave knows that one) and register it:

```bash
scripts/mcp-register.sh http://<master-host>:4410 <MCP_API_KEY>
# = claude mcp add --transport http eli-hole http://<master-host>:4410/mcp \
#     --header "Authorization: Bearer <MCP_API_KEY>"
```

Tools: `cluster_status`, `list_nodes`, `get_node_stats`, `add_node`, `update_node`,
`remove_node`, `push_config`, `get_config`, `block_domain` / `unblock_domain`,
`allow_domain` / `disallow_domain`, `gravity_update`. Block/allow edits on the master replicate to
every slave through the normal debounced push. Node tools require a master; config edits are
refused on a slave (the master would overwrite them); the error names the master URL to call instead.

### REST API and Terraform/OpenTofu provider

`/api/v1` is a small JSON API for config-as-code. Auth: `Authorization: Bearer <API_KEY>`
(`MCP_API_KEY` is accepted when `API_KEY` is unset; neither set → 503, API off).

| Route | Methods |
| --- | --- |
| `/api/v1/adlists[/:id]` | `GET` (list, `?address=`), `POST`, `GET/PATCH/DELETE :id` |
| `/api/v1/blocklist[/:id]` | same, list filters `?domain=&type=`; gravity entries hidden from the list and read-only (409) |
| `/api/v1/whitelist[/:id]` | same as blocklist |
| `/api/v1/local-dns[/:id]` | same, list filters `?domain=&type=` (`type` = `A`/`AAAA`/`CNAME`) |
| `/api/v1/nodes[/:id]` | **master only** (slave/standalone → 409, a slave also returns `master_url`): `GET` (list, `?name=`), `POST`, `GET/PATCH/DELETE :id`. Body `name`, `url`, `api_key` (the slave's `CLUSTER_API_KEY`; write-only, never returned). `POST` with an already registered name → 409 with the existing `id` (import it). `DELETE` removes the master's registration only, like the button in `/admin/cluster` |
| `/api/v1/settings` | `GET`, `PATCH`/`PUT` (singleton): `{"upstreams": ["1.1.1.1:53", "[2606:4700:4700::1111]:53"], "cache_ttl": 300}`; only keys present are changed, `upstreams` replaces the whole ordered list |

`/api/v1/settings` covers only settings the master replicates to slaves. DNSSEC enforcement,
rate limiting and pause are node-local and stay in the admin UI.

Writes go through the normal contexts, so a master replicates them to every slave; on a
slave writes return 409. Validation errors are 422 `{"errors": {field: [msg]}}`.

The provider lives in [`terraform-provider/`](terraform-provider/README.md) (Go,
terraform-plugin-framework): resources `elihole_adlist`, `elihole_blocked_domain`,
`elihole_allowed_domain`, `elihole_local_dns_record`, `elihole_settings`, `elihole_cluster_node` with import. Install into the local plugin mirror with
`make -C terraform-provider install`.

### Cluster Demo (Master + 2 Slaves)

```bash
docker compose -f docker-compose.demo.yml up --build
```

Opens 3 instances on a bridge network:

| Instance | Web UI                | DNS                                 |
| -------- | --------------------- | ----------------------------------- |
| Master   | http://localhost:4410 | `dig @127.0.0.1 -p 5354 google.com` |
| Slave 1  | http://localhost:4411 | `dig @127.0.0.1 -p 5355 google.com` |
| Slave 2  | http://localhost:4412 | `dig @127.0.0.1 -p 5356 google.com` |

Login: `admin` / `administrator`. Open `/admin/cluster` on each instance to see cluster status.

**Demo flow:**

1. Add an adlist or blocklist entry on master
2. Config auto-pushes to both slaves (~3s debounce)
3. Query DNS on slaves → stats appear on master's Cluster page

### Redirect port 53 to EliHole

Standard DNS uses port 53. To redirect external DNS traffic to EliHole without running as root:

```bash
# Redirect incoming port 53 to EliHole (exclude Docker subnet)
sudo iptables -t nat -A PREROUTING -p udp --dport 53 ! -s 172.16.0.0/12 -j REDIRECT --to-port 5354

# Make persistent
sudo apt install iptables-persistent -y
sudo netfilter-persistent save
```

Then set your router's DHCP DNS to the host IP.

### Set as system DNS (Linux)

```bash
sudo mkdir -p /etc/systemd/resolved.conf.d
echo -e "[Resolve]\nDNS=<elihole-host-ip>\nDNSOverTLS=no" | sudo tee /etc/systemd/resolved.conf.d/elihole.conf
sudo systemctl restart systemd-resolved
```

## Production (bare metal)

```bash
DNS_PORT=53 PHX_SERVER=true bin/eli_hole start
```

Note: binding to port 53 requires root or `CAP_NET_BIND_SERVICE`.

## TODO

### Core DNS

- [x] **DNSSEC validation** — full chain-of-trust validation from the ICANN root, shown per query in the admin log (secure/insecure/bogus); see [`docs/DNSSEC.md`](docs/DNSSEC.md). _Remaining: SERVFAIL enforcement on bogus, NSEC/NSEC3 denial-of-existence._
- [ ] **Conditional forwarding** — route specific domains to specific upstreams

### Admin Panel

- [ ] **Query log filtering** — filter by client, domain, status, type
- [ ] **Client groups** — group clients with different blocklist rules
- [ ] **Redirect pi-hole admin URLs** — redirect `/#/*` to EliHole's admin paths

### Operations

- [ ] **Systemd unit** — production service file
- [ ] **LiveView tests** — currently zero LiveView test coverage
- [ ] **CI pipeline** — GitHub Actions / Forgejo Actions

### Polish

- [ ] **Notification on gravity failure** — alert when adlist download fails
- [ ] **Stats API** — REST/JSON endpoints for query stats (config CRUD is done: `/api/v1`)
