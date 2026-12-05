#!/usr/bin/env bash
# Register an EliHole master's MCP endpoint in Claude Code.
# Usage: scripts/mcp-register.sh <master-base-url> [MCP_API_KEY] [name] [scope]
#   key falls back to $MCP_API_KEY env (keeps it out of shell history)
#   scripts/mcp-register.sh http://192.168.123.50:4410 "$MCP_API_KEY"
set -euo pipefail

url="${1:?master base URL, e.g. http://host:4410}"
key="${2:-${MCP_API_KEY:?pass key as arg 2 or set MCP_API_KEY}}"
name="${3:-eli-hole}"
scope="${4:-user}"

# Smoke-test before registering.
code=$(curl -s -o /dev/null -w '%{http_code}' -X POST "${url%/}/mcp" \
  -H "Authorization: Bearer ${key}" -H 'content-type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"ping"}')
if [[ "$code" != "200" ]]; then
  echo "MCP endpoint ${url%/}/mcp answered HTTP $code (expected 200)" >&2
  exit 1
fi

claude mcp add --scope "$scope" --transport http "$name" "${url%/}/mcp" \
  --header "Authorization: Bearer ${key}"
echo "Registered '$name' -> ${url%/}/mcp"
