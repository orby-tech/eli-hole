# 001 — Terraform/OpenTofu provider for EliHole

Vikunja: #6 «Провайдер терраформа» (проект «программные задачи/eli-hole»).
Status: MVP implemented (T01–T10), T12 done (local DNS + settings, Vikunja #791), T11 done
(cluster nodes, Vikunja #790); follow-up T13 open.

## Context

EliHole master config (adlists, blocklist, whitelist, cluster nodes) is edited today
through the admin UI or the MCP endpoint (`POST /mcp`). The owner's infra is IaC-first
on OpenTofu (`/home/a/infra/terraform/`: AWS, Cloudflare, Dokploy providers), so the
DNS sinkhole config should be declarative too: reviewed in git, applied with
`tofu plan/apply`, drift visible.

There is no REST API for config writes: only LiveView, MCP (JSON-RPC tool calls keyed by
domain, no stable ids, no read-by-id) and the cluster sync API (whole-config push,
cluster key shared with every slave). A provider needs CRUD by stable id → a small REST
API is part of this work.

## Goals

1. **REST API `/api/v1`** on EliHole (JSON, Bearer auth) with CRUD for adlists,
   blocklist entries, whitelist entries.
2. **Provider `elihole`** (Go, terraform-plugin-framework) with resources
   `elihole_adlist`, `elihole_blocked_domain`, `elihole_allowed_domain`:
   create / read / update / delete / import, no perpetual diffs.
3. Tests: Phoenix controller tests for the API; provider acceptance tests
   (terraform-plugin-testing) runnable against an in-process fake API by default and
   against a real instance when `ELIHOLE_ENDPOINT` is set.

## Non-goals (MVP)

- ~~Cluster nodes resource~~ — added in T11, see below.
- Data sources — follow-up. (Local DNS records and replicated settings: added in T12, see below.)
- Publishing to the public OpenTofu/Terraform registry.
- Managing gravity-sourced blocklist entries (they come from adlists).

## Requirements

### API

- R1. Scope `/api/v1`, `Authorization: Bearer <key>`. Key = `API_KEY` env; if unset,
  falls back to `MCP_API_KEY` (same trust level: both edit the replicated config).
  Neither set → 503 `{"error":"api not configured"}` (API off by default). Wrong/missing
  token → 401. Constant-time compare. Same `Origin` guard as MCP (DNS rebinding).
- R2. Resources and routes (JSON bodies, top-level object, no envelope except lists):
  - `GET/POST /api/v1/adlists`, `GET/PATCH/DELETE /api/v1/adlists/:id`
  - `GET/POST /api/v1/blocklist`, `GET/PATCH/DELETE /api/v1/blocklist/:id`
  - `GET/POST /api/v1/whitelist`, `GET/PATCH/DELETE /api/v1/whitelist/:id`
  - List: `{"data":[...]}`; filters `domain`, `type` (exact match) for lookup/import.
    Blocklist list excludes gravity entries (`source` = `gravity:<id>`) — there can be
    hundreds of thousands.
- R3. Status codes: 200 read/update, 201 create, 204 delete, 404 unknown id,
  422 `{"errors":{field:[msg]}}` validation, 409 conflicts listed below.
- R4. Writes go through the existing contexts (`Adlists`, `Blocklist`, `Whitelist`) so
  ETS reload, PubSub and master→slave replication behave exactly like UI edits.
- R5. Writes on a **slave** → 409 (its config is overwritten by the master's next push).
  Reads are allowed everywhere.
- R6. Gravity blocklist entries are read-only via API: PATCH/DELETE → 409.
- R7. `source` is set on create only: request may pass `source` matching `[a-z0-9_.-]{1,32}` (so never `gravity:<id>`; else 422), default `"api"`;
  the provider sends `"terraform"`. Not updatable.
- R8. Entry JSON: `id, domain, type, enabled, comment, source, inserted_at, updated_at`.
  Adlist JSON: `id, address, enabled, comment, domain_count, last_updated_at,
  inserted_at, updated_at`.

### Provider

- P1. Name `elihole`, address `registry.opentofu.org/orby/elihole` (local mirror only).
  Config: `endpoint` (or `ELIHOLE_ENDPOINT`), `api_key` (sensitive, or
  `ELIHOLE_API_KEY`), `timeout_seconds` (default 30).
- P2. `elihole_adlist`: `address` (req), `enabled` (opt, default true), `comment`
  (opt); computed `id`, `domain_count`, `last_updated_at`.
- P3. `elihole_blocked_domain` / `elihole_allowed_domain`: `domain` (req), `type`
  (opt, default `exact`, one of exact|wildcard|regex), `enabled` (default true),
  `comment` (opt); computed `id`, `source`. Changing `domain`/`type` updates in place.
- P4. No perpetual diffs. The server normalizes (`domain` downcase+trim, empty
  `comment` → null), so the provider **validates** instead of normalizing silently:
  `domain` must be trimmed and (except type regex) lowercase; wildcard must start with `*.`; `comment`
  non-empty if set; `address` must be http(s).
- P5. Read of a deleted object (404) removes it from state (drift → recreate).
- P6. Import: `tofu import elihole_adlist.x <id|address>`;
  `elihole_blocked_domain.x <id|type:domain>` (e.g. `exact:ads.example.com`,
  `wildcard:*.tracker.io`).
- P7. Errors from 409/422 surface the server message as a diagnostic.

### T12 — local DNS records and settings (Vikunja #791)

- R9. `GET/POST /api/v1/local-dns`, `GET/PATCH/DELETE /api/v1/local-dns/:id`. JSON:
  `id, domain, type, target, enabled, comment, inserted_at, updated_at`; API field `type`
  maps to the schema's `record_type` (`A`|`AAAA`|`CNAME`, default `A`); 422 errors use the
  API name `type`. List filters `domain` (normalized like the changeset) and `type`.
  Server rules: `domain` trimmed + lowercased; `target` stored verbatim, checked against
  the type (IPv4 / IPv6 / `[a-zA-Z0-9._-]+`); `(domain, type)` unique → 422. Writes via
  `LocalDNS` (ETS reload + PubSub → cluster push). Slave writes → 409.
- R10. `GET /api/v1/settings`, `PATCH|PUT /api/v1/settings` — singleton
  `{"upstreams": [...], "cache_ttl": n}`. Only keys present in the body change; one invalid
  key rejects the whole request (422, nothing applied). `upstreams` = non-empty,
  duplicate-free, ordered list replacing the whole `dns_providers` table (rows matched by
  address keep their name; all enabled; position = list order), then the cache reloads and
  flushes exactly like a UI edit. Input accepts `ip`, `ip:port`, `[ipv6]`, `[ipv6]:port`,
  bare IPv6; output is canonical `ip:port` / `[ipv6]:port`. `cache_ttl` integer ≥ 0.
  Unchanged values are a no-op (no broadcast → no cluster push). Slave writes → 409.
  Read returns the **effective** values (`Cache` ETS), i.e. what the master replicates.
- R11. Settings scope = **only what the master replicates** (`Cluster.export_config`:
  upstreams, cache TTL). Not in the API/provider, because a slave never receives them and
  each node keeps its own: DNSSEC enforce (`DNSSEC.Config`), rate limit
  (`RateLimiter` enabled/limit), pause (`PauseControl`), plus actions (cache flush, gravity
  run, query-log clear). Managing those per node would need a provider per node — out of
  scope until asked.
- P8. `elihole_local_dns_record`: `domain` (req; trimmed + lowercase validator), `type`
  (opt, default `A`, one of A|AAAA|CNAME), `target` (req; validated against `type` in
  `ValidateConfig`, Go `netip` for A/AAAA, server regex for CNAME), `enabled` (default
  true), `comment` (non-empty if set); computed `id`. Domain/type/target change in place.
  Import: id or `<type>:<domain>` (`A:nas.lan`).
- P9. `elihole_settings` (singleton): `upstreams` (list, optional+computed, ≥ 1, unique,
  each canonical `ip:port`/`[ipv6]:port` — the validator rejects anything the server would
  print differently: missing port, non-compressed/uppercase IPv6, port 0, zones, deprecated
  IPv4-compatible `::a.b.c.d` (Erlang and Go print it differently)), `cache_ttl` (int,
  optional+computed, ≥ 0). Omitted attributes keep the server value
  (`UseStateForUnknown`, not sent in PATCH). Create = adopt + PATCH. Import id `settings`.

### T11 — cluster nodes (Vikunja #790)

- R12. `GET/POST /api/v1/nodes`, `GET/PATCH/DELETE /api/v1/nodes/:id`, **master only**: on a
  slave every action (reads too — a slave's node table is meaningless) → 409
  `{"error", "master_url"}` (same body as `/api/cluster/register`); standalone → 409 naming
  `INSTANCE_ROLE=master`. JSON: `id, name, url, status, last_seen_at, inserted_at,
  updated_at`. Writable: `name`, `url`, `api_key`; `status`/`last_seen_at` are server-owned.
  List filter `name` (exact). Server rules (`ClusterNode` changeset, nothing normalized):
  `name`, `url`, `api_key` required (whitespace-only = blank), `url` `^https?://`, `name`
  and `url` unique → 422.
- R13. `api_key` = the key the master sends as `x-cluster-key` when pushing to the slave
  (the slave's `CLUSTER_API_KEY`). **Write-only**: never in any response. Request logs
  filter `api_key` (`:phoenix, :filter_parameters`).
- R14. `POST` with a name that is already registered → 409 `{"error", "id"}` (see the
  auto-registration decision). Create, and an update that changes `url` or `api_key`, push
  the current config to the node in the background (as adding a node in `/admin/cluster`
  does) → status `online`/`offline`; a rename does not push.
- R15. `DELETE` removes the master's registration only (= the button in `/admin/cluster`):
  the slave keeps its last config, stops receiving pushes, and registers again on its next
  start.
- P10. `elihole_cluster_node`: `name` (req, non-blank), `url` (req, http(s), no whitespace),
  `api_key` (req, sensitive, non-blank); computed `id`. All three update in place.
  `api_key` is kept in state as configured and never read (the server can't return it): no
  perpetual diff, but out-of-band key changes are invisible. `status`/`last_seen_at` are not
  exposed (they change every minute → refresh noise; data source later if needed). Import:
  id or name; after import `api_key` is null in state → first plan = in-place update that
  sends the configured key.

## Decisions

- **Stack**: Go + `terraform-plugin-framework` (protocol 6; SDKv2 is maintenance-mode).
  Tests via `terraform-plugin-testing`, run with OpenTofu (`TF_ACC_TERRAFORM_PATH=tofu`).
- **Location**: subdirectory `terraform-provider/` of this repo (own `go.mod`).
  Reversible; API and provider change together in one PR. Split into its own Forgejo
  repo only if it gets published to a registry.
- **Distribution**: `make -C terraform-provider install` builds into the implicit local
  mirror `~/.terraform.d/plugins/registry.opentofu.org/orby/elihole/<ver>/<os>_<arch>/`;
  dev loop via `dev_overrides`. Hooking into `/home/a/infra/terraform` is a follow-up.
- **Auth key**: dedicated `API_KEY` with fallback to `MCP_API_KEY` (no extra secret
  needed on existing masters; can be split later without breaking the provider).
- **Settings delete = remove from state only** (T12). Settings always exist; "reset to
  defaults" would mean falling back to the built-in `DNS_UPSTREAMS` (Google) and TTL 300 —
  a silent reroute of every DNS query (and a privacy change) on `tofu destroy` or on a
  refactor that drops the resource. Destroy emits a warning diagnostic and leaves the
  instance untouched; to change values, change them in HCL.
- **Upstream string format** (T12): `[ipv6]:port` with brackets. Before, `Cache.format_upstream`
  produced `2001:db8::1:53`, which `parse_upstream` could not read back, so IPv6 upstreams
  were silently dropped by cluster replication. Fixed in the same change; an older slave
  still drops IPv6 upstreams (as before), and a new slave drops the ambiguous unbracketed
  IPv6 an older master sends (`Cluster.import_upstreams`) instead of misreading the port.
  IPv4 is unchanged.
- **Cluster node identity = name; auto-registration race** (T11). A slave calls
  `/api/cluster/register` on every start and the master upserts **by name**
  (`Cluster.register_or_update/3`: url + api_key overwritten, id kept). Chosen behaviour:
  - *Slave registered before `apply`*: `POST` → 409 with the existing id; the provider fails
    with a hint to `tofu import elihole_cluster_node.<x> <name>`. No silent adoption: the
    default `INSTANCE_NAME` is `node-<hostname>`, and adopting on create would let one
    resource take over whichever node happens to have that name; "create" stays "create a
    new registration", import is the explicit adopt.
  - *Resource created first, slave starts later*: the slave updates the same row (same id).
    A different `INSTANCE_URL` shows up as `url` drift and the next apply reverts it; the
    slave overwrites it again on restart → the docs require `url` = `INSTANCE_URL`. An
    `api_key` overwrite is invisible (write-only).
  - *Deleted in the UI and re-registered by the slave* (new id): Read gets 404 by id, then
    looks the node up by the name in state and rebinds to the new id (plan = update, not a
    create that would hit the 409). Not found by name either → removed from state →
    recreate. A rebind only follows the name the resource already owns, so it doesn't
    contradict "no adoption on create".
  - *Destroy while the slave runs*: the registration is gone until the slave restarts; then
    it re-registers as an unmanaged node. Retiring a slave = destroy + stop it / unset its
    `CLUSTER_MASTER_URL`.
  Rejected: provider-side adopt-on-create (above); a server upsert on `POST` (would make
  create overwrite a live slave's url/key); returning a key hash for drift detection
  (leaks a verifier of the cluster secret for little gain; revisit if key drift bites).
- **REST, not MCP**: MCP has no read-by-id and is keyed by domain, which can't support
  in-place updates or drift detection.

## Acceptance

- `make precommit` green (format, credo, sobelow, full suite incl. new API tests).
- `cd terraform-provider && go vet ./... && go test ./...` green; acceptance suite
  (`TF_ACC=1`) green against the fake API; create → no-op plan → update → import →
  destroy covered for every resource (T12, T11: also run against a local instance via
  `ELIHOLE_ENDPOINT`; T11 needs `INSTANCE_ROLE=master`).
