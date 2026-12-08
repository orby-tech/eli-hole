defmodule EliHole.DNS.BlocklistEntry do
  use Ecto.Schema
  import Ecto.Changeset

  alias EliHole.DNS.EntryDomain

  schema "blocklist_entries" do
    field :domain, :string
    field :type, :string, default: "exact"
    field :source, :string
    field :enabled, :boolean, default: true
    field :comment, :string

    timestamps(type: :utc_datetime)
  end

  @valid_types ~w(exact wildcard regex)

  def changeset(entry, attrs) do
    entry
    |> cast(attrs, [:domain, :type, :source, :enabled, :comment])
    |> validate_required([:domain])
    |> validate_inclusion(:type, @valid_types)
    |> normalize_domain()
    |> validate_regex_pattern()
    |> unique_constraint([:domain, :type])
  end

  # Runs on a domain OR type change: switching an entry to/from regex must
  # re-apply the right rule (regex patterns are trimmed only, never lowercased).
  defp normalize_domain(changeset) do
    case get_field(changeset, :domain) do
      nil ->
        changeset

      domain ->
        normalized = EntryDomain.normalize(domain, get_field(changeset, :type))
        if normalized == domain, do: changeset, else: put_change(changeset, :domain, normalized)
    end
  end

  defp validate_regex_pattern(changeset) do
    if get_field(changeset, :type) == "regex" do
      case get_field(changeset, :domain) do
        nil ->
          changeset

        pattern ->
          case EntryDomain.compile_regex(pattern) do
            {:ok, _} -> changeset
            {:error, _} -> add_error(changeset, :domain, "is not a valid regex pattern")
          end
      end
    else
      changeset
    end
  end
end
