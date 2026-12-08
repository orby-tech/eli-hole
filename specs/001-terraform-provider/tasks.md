# 001 — Tasks

- [x] T01 Spec, plan, tasks (this folder)
- [x] T02 REST API auth: BearerAuth plug (API_KEY → MCP_API_KEY fallback), `/api/v1` pipeline
- [x] T03 REST API adlists CRUD + filters + tests
- [x] T04 REST API blocklist/whitelist CRUD (slave 409, gravity 409, filters) + tests
- [x] T05 README / AGENTS.md: API section, `API_KEY` env, provider section
- [x] T06 Provider scaffold: go.mod, main.go, provider config, HTTP client, Makefile
- [x] T07 Resource `elihole_adlist` (CRUD + import by id/address)
- [x] T08 Resources `elihole_blocked_domain` / `elihole_allowed_domain` (CRUD + import by id/type:domain)
- [x] T09 Acceptance tests (terraform-plugin-testing + OpenTofu) against fake API; real instance via ELIHOLE_ENDPOINT
- [x] T10 E2E smoke: provider against a locally running EliHole
- [x] T11 Resource `elihole_cluster_node` (#790: `/api/v1/nodes` master-only, api_key write-only, 409 on taken name → import by name, read rebinds by name)
- [x] T12 Local DNS records resource + settings (upstreams, cache TTL) resources (#791: `/api/v1/local-dns`, `/api/v1/settings`, `elihole_local_dns_record`, `elihole_settings`)
- [ ] T13 Wire provider into `/home/a/infra/terraform` (mirror install, import existing master config)
