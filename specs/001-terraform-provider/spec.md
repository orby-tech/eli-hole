# 001 — Terraform/OpenTofu provider for EliHole

Vikunja: #6 «Провайдер терраформа» (проект «программные задачи/eli-hole»).
Status: MVP implemented (T01–T10); follow-ups T11–T13 open.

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

- Cluster nodes resource (`elihole_cluster_node`) — follow-up (T-task left open).
- Local DNS records, upstreams/settings, data sources — follow-ups.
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
- **REST, not MCP**: MCP has no read-by-id and is keyed by domain, which can't support
  in-place updates or drift detection.

## Acceptance

- `make precommit` green (format, credo, sobelow, full suite incl. new API tests).
- `cd terraform-provider && go vet ./... && go test ./...` green; acceptance suite
  (`TF_ACC=1`) green against the fake API; create → no-op plan → update → import →
  destroy covered for all three resources.
