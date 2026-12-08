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
| `elihole_cluster_node` (master only) | `name` (unique, = slave's `INSTANCE_NAME`), `url` (http/https, unique, = slave's `INSTANCE_URL`), `api_key` (sensitive, = slave's `CLUSTER_API_KEY`) | `id` | id or name |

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

### `elihole_cluster_node`

A slave registered on the master: the master pushes its config to `url`, sending `api_key`
as `x-cluster-key`. Only a master serves `/api/v1/nodes`; a slave or standalone instance
answers 409.

- **`api_key` is write-only.** The API never returns it, so the provider keeps the
  configured value in state and never reads it back. A key changed outside Terraform (in
  the UI, or by the slave re-registering with another `CLUSTER_API_KEY`) is not detected;
  change the HCL value to push a new one. After `import` the state has no key, so the first
  plan shows an in-place update that sends the configured key.
- **Slaves register themselves.** On startup a slave calls `/api/cluster/register` and the
  master creates or updates the node **by name** (url, api_key). The resource follows the
  same rule:
  - Slave registered first, then `apply` → create fails with "already registered (id N)".
    Terraform never adopts a node silently (two slaves left on a default name would
    otherwise be merged). Adopt it with `tofu import elihole_cluster_node.<x> <name>`; the
    next apply sets `url` and `api_key` from config.
  - Resource created first, slave starts later → the slave updates the same row (same name,
    same id). If its `INSTANCE_URL` differs from `url`, the next plan reverts it, and the
    slave overwrites it again on its next restart. Keep the two equal.
  - Node deleted in the UI and re-registered by the slave (new id) → read finds it by name,
    adopts the new id and plans an update, not a create.
  - Node deleted outside Terraform and not re-registered → dropped from state, recreated.
- **Destroy removes only the registration**, like the button in `/admin/cluster`. A running
  slave keeps its last config and stays unregistered until its next restart, when it
  registers again (and then shows up as an unmanaged node). To retire a slave, stop it or
  unset its `CLUSTER_MASTER_URL` as well.
- A purely numeric name can only be imported by id.

## Tests

```bash
make check                       # gofmt + vet + unit + acceptance tests (OpenTofu, in-process fake API)
ELIHOLE_ENDPOINT=http://localhost:4000 ELIHOLE_API_KEY=... make testacc   # against a real instance
```

The acceptance tests use `tofu` from PATH (`TF_ACC_TERRAFORM_PATH` overrides it). Against a real
instance they create entries under random `tf-*.example.com` / `tf-*.lan` names (and cluster nodes
named `tf-*` pointing at `http://tf-*.invalid:4000`, so the real master's config push fails fast)
and delete them afterwards; the node tests need the instance to run with `INSTANCE_ROLE=master`; the settings test rewrites upstreams and cache TTL and restores the originals at the end.
