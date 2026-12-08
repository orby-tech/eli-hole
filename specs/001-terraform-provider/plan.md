# 001 — Plan

## EliHole side (Elixir)

1. `EliHoleWeb.Plugs.BearerAuth` — generalize `MCPAuth` (opts: config keys in priority
   order + label for the 503 message). `MCPAuth` stays as a thin wrapper so existing
   behaviour/tests are untouched; the API pipeline uses
   `BearerAuth, keys: [:api_key, :mcp_api_key], label: "api"`.
2. `config/runtime.exs`: `api_key: System.get_env("API_KEY")`.
3. Router: `scope "/api/v1", EliHoleWeb.API` with pipeline `:api_v1`
   (`accepts json` + BearerAuth). `resources` for adlists / blocklist / whitelist
   (`only: [:index, :show, :create, :update, :delete]`).
4. Controllers `EliHoleWeb.API.{AdlistController, BlocklistController,
   WhitelistController}` + shared `EliHoleWeb.API.Helpers` (slave guard, id parsing,
   changeset → 422, JSON views). Entry controllers share one implementation
   parametrized by context + schema (`EliHoleWeb.API.EntryController` helper functions).
5. Context additions: `Adlists.get/1`, `Adlists.find_by_address/1`;
   `Blocklist.get_entry/1`, `Whitelist.get_entry/1`; filtered list for API
   (`list_for_api/1` with `domain`/`type`, blocklist excluding gravity).
6. Tests: `test/eli_hole_web/controllers/api/*_test.exs` — auth (401/503/fallback),
   CRUD, 404, 422, slave 409, gravity 409, filters, ETS effect (`blocked?/1`).
7. Docs: README (feature + env `API_KEY` + API section), AGENTS.md module list.

## Provider (Go)

```
terraform-provider/
  go.mod                         module github.com/orby-tech/eli-hole/terraform-provider
  main.go                        providerserver.Serve, address registry.opentofu.org/orby/elihole
  Makefile                       build / install / test / testacc / fmt / vet
  README.md                      usage, install, import formats
  examples/                      provider + resources HCL
  internal/client/               typed HTTP client (Adlist, Entry, APIError{Status,Msg})
  internal/provider/
    provider.go                  schema endpoint/api_key/timeout_seconds + env fallback
    adlist_resource.go
    domain_entry_resource.go     one implementation, two resources (blocklist|whitelist)
    validators.go                lowercase/trimmed domain, wildcard prefix, http(s) URL
    fakeapi_test.go              in-memory httptest server mimicking /api/v1 semantics
    *_test.go                    acceptance tests (resource.Test) + unit tests
```

- Acceptance tests run when `TF_ACC=1`; endpoint = `ELIHOLE_ENDPOINT` if set (real
  instance), else an in-process fake API started per test. Binary: OpenTofu via
  `TF_ACC_TERRAFORM_PATH=$(which tofu)` + `TF_ACC_PROVIDER_NAMESPACE=orby`,
  `TF_ACC_PROVIDER_HOST=registry.opentofu.org`.
- Fake API mirrors server rules that matter for plans: downcase domain, empty comment →
  null, unique (domain,type) → 422, unknown id → 404.

## T12 additions (local DNS + settings)

- Elixir: `LocalDNS.get_record/1` + `list_filtered/1`; `Providers.replace_all/1` +
  `same_as?/1`; `Cache.parse_upstream`/`format_upstream` handle `[ipv6]:port`;
  `LocalRecord` requires `record_type`. Controllers `EliHoleWeb.API.LocalDNSController`,
  `EliHoleWeb.API.SettingsController`; `Helpers.changeset_errors/1`,
  `validation_error/2`, `local_record_json/1`. Routes `resources "/local-dns"`,
  `get/patch/put "/settings"`.
- Go: client `LocalRecord*`, `Settings*`; resources `local_dns_record_resource.go`,
  `settings_resource.go`; validators `lowercaseDomain`, `localRecordTargetError`,
  `upstreamValidator`; fake API serves `/api/v1/local-dns` and `/api/v1/settings`.
- Tests: `test/eli_hole_web/controllers/api/{local_dns,settings}_controller_test.exs`,
  `cache_test.exs` (IPv6 upstreams), `local_dns_settings_acc_test.go`.

## T11 additions (cluster nodes)

- Elixir: `Cluster.get_node/1` + `list_nodes_filtered/1`; `Helpers.require_master/2` (plug)
  + `node_json/1`; `EliHoleWeb.API.NodeController` (409 on taken name, async push on
  create / url-or-key change); route `resources "/nodes"`; `:phoenix, :filter_parameters`
  adds `api_key`.
- Go: client `Node*`, `FindNodeByName`, `IsConflict`; `cluster_node_resource.go`;
  `httpURLValidator` gets an `attr` label, new `notBlank`; fake API serves
  `/api/v1/nodes` (role switch for the slave 409).
- Tests: `test/eli_hole_web/controllers/api/node_controller_test.exs` (fake slave via
  Bandit, waits for push tasks), `cluster_node_acc_test.go` (CRUD, rename in place, import
  by id/name, UI-delete + re-register rebind, out-of-band delete, self-registered → 409 →
  import → apply, validation, slave 409).

## Risks

- Server-side normalization vs. plan consistency → validators reject non-normalized
  input (spec P4).
- ~~Changeset downcases regex patterns too (`\D` → `\d`)~~ — fixed (task #794):
  regex patterns are only trimmed (`EliHole.DNS.EntryDomain`), the validator lowercases
  only exact/wildcard.
- Concurrent agent in the repo: work in worktree `task/6`, test DB `eli_hole_test_db6`.
