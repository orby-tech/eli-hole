defmodule EliHole.DNS.EntryDomain do
  @moduledoc """
  Single normalization rule for blocklist/whitelist entry domains, shared by
  every write path (changesets → UI/REST/MCP, teleporter import, cluster sync).

  Exact and wildcard domains are trimmed and lowercased. Regex patterns are only
  trimmed: lowercasing a pattern changes its meaning (`\\D` → `\\d`, `\\S` → `\\s`).
  Patterns are compiled case-insensitively instead (`compile_regex/1`), so an
  uppercase literal still matches the lowercased query name.
  """

  @doc "Normalize `domain` for an entry of `type` (\"exact\" | \"wildcard\" | \"regex\")."
  def normalize(domain, "regex") when is_binary(domain), do: String.trim(domain)

  def normalize(domain, _type) when is_binary(domain),
    do: domain |> String.trim() |> String.downcase()

  def normalize(domain, _type), do: domain

  @doc "Compile a stored regex entry the way the DNS hot path matches it (caseless)."
  def compile_regex(pattern), do: Regex.compile(pattern, "i")
end
