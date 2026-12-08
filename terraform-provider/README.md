# terraform-provider-elihole

Terraform/OpenTofu provider for [EliHole](../README.md). It manages a cluster master's
config through the REST API `/api/v1`, and the master replicates every change to its slaves.

Spec and design decisions: [`specs/001-terraform-provider/`](../specs/001-terraform-provider/spec.md).

## Install (local mirror)

```bash
make install            # builds and copies into ~/.terraform.d/plugins/registry.opentofu.org/orby/elihole/<ver>/<os>_<arch>/
```

OpenTofu and Terraform search that directory without extra CLI config. Go >= 1.25 is required
(the `go` directive downloads the toolchain automatically).

For a dev loop without reinstalling, add a `dev_overrides` block to `~/.tofurc`:

```hcl
provider_installation {
  dev_overrides { "registry.opentofu.org/orby/elihole" = "/path/to/eli-hole/terraform-provider/bin" }
  direct {}
}
```

## Usage

See [`examples/main.tf`](examples/main.tf).

```hcl
provider "elihole" {
  endpoint = "http://master:4410" # or ELIHOLE_ENDPOINT
  api_key  = var.elihole_api_key  # or ELIHOLE_API_KEY; the instance's API_KEY (or MCP_API_KEY)
  # timeout_seconds = 30
}
```

| Resource | Arguments | Computed | Import ID |
| --- | --- | --- | --- |
| `elihole_adlist` | `address` (http/https, unique), `enabled` (default true), `comment` | `id`, `domain_count`, `last_updated_at` | id or address |
| `elihole_blocked_domain` | `domain`, `type` (`exact`/`wildcard`/`regex`, default exact), `enabled` (default true), `comment` | `id`, `source` | id or `<type>:<domain>` |
| `elihole_allowed_domain` | same as blocked | `id`, `source` | id or `<type>:<domain>` |
| `elihole_local_dns_record` | `domain`, `type` (`A`/`AAAA`/`CNAME`, default A), `target`, `enabled` (default true), `comment` | `id` | id or `<type>:<domain>` (e.g. `A:nas.lan`) |
| `elihole_settings` (singleton) | `upstreams` (ordered list), `cache_ttl` (seconds, ≥ 0) — both optional | `id` (`settings`) | `settings` |

Rules, checked at plan time so the plan never keeps showing a diff:

- `domain` must have no surrounding whitespace and, for `exact`/`wildcard`, be lowercase,
  because the server stores it that way. Regex patterns keep their case (`\D` stays `\D`)
  and match case-insensitively.
- Wildcards are written as `*.parent`. They match subdomains of `parent`.
- `comment`, when set, must not be empty. Leave it out to have no comment.
- Changing `domain` or `type` updates the entry in place, and its id stays the same.
- An object deleted outside Terraform is dropped from state, so the next apply recreates it.
- Blocklist entries that come from adlists (gravity) are read-only, and the API does not list them.
- Writes to a slave fail with HTTP 409. Point the provider at the master.
- Local DNS `domain` must be trimmed and lowercase; `target` must match `type` (IPv4 for A,
  IPv6 for AAAA, host name for CNAME). Disabled records and comments are not replicated to slaves.
- `elihole_settings` manages only settings the master replicates (upstreams, cache TTL).
  DNSSEC enforcement, rate limit and pause are node-local and stay in the admin UI.
  Declare it once. Create adopts the instance's current settings and applies the
  attributes you set; an omitted attribute keeps the server value (no diff).
  `upstreams` replaces the whole list, in priority order, written canonically:
  `1.1.1.1:53`, `[2606:4700:4700::1111]:53` (port required, lowercase compressed IPv6).
  **Destroy only removes it from state**: the instance keeps its settings (there is no
  "no settings" state, and a reset to built-in upstreams would silently reroute DNS).

## Tests

```bash
make check                       # gofmt + vet + unit + acceptance tests (OpenTofu, in-process fake API)
ELIHOLE_ENDPOINT=http://localhost:4000 ELIHOLE_API_KEY=... make testacc   # against a real instance
```

The acceptance tests use `tofu` from PATH (`TF_ACC_TERRAFORM_PATH` overrides it). Against a real
instance they create entries under random `tf-*.example.com` / `tf-*.lan` names and delete them
afterwards; the settings test rewrites upstreams and cache TTL and restores the originals at the end.
