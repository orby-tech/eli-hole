package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// normalizeDomain mirrors the server rule (EliHole.DNS.EntryDomain): every
// domain is trimmed; exact/wildcard domains are also lowercased, regex patterns
// are not (lowercasing would turn \D into \d).
func normalizeDomain(domain, typ string) string {
	d := strings.TrimSpace(domain)
	if typ == "regex" {
		return d
	}
	return strings.ToLower(d)
}

// normalizedDomain rejects values the server would rewrite. Silently accepting
// them would make every plan show a diff, so fail at validate time instead.
// The rule depends on the sibling `type` attribute (null = default "exact").
type normalizedDomain struct{}

func (normalizedDomain) Description(context.Context) string {
	return "must be trimmed; lowercase unless type is regex"
}

func (v normalizedDomain) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (normalizedDomain) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	var typ types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("type"), &typ)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s := req.ConfigValue.ValueString()
	want := normalizeDomain(s, typ.ValueString())
	if typ.IsUnknown() {
		// Type known only at apply: enforce the part common to every type.
		want = strings.TrimSpace(s)
	}
	if s != want {
		resp.Diagnostics.AddAttributeError(req.Path, "Domain is not normalized",
			fmt.Sprintf("EliHole stores domains trimmed, and lowercased unless type = \"regex\"; use %q instead of %q.", want, s))
	}
}

var httpURL = regexp.MustCompile(`^https?://`)

// httpURLValidator mirrors the server's adlist address check.
type httpURLValidator struct{}

func (httpURLValidator) Description(context.Context) string { return "must be an HTTP(S) URL" }

func (v httpURLValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (httpURLValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	v := req.ConfigValue.ValueString()
	if !httpURL.MatchString(v) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid adlist address", "address must start with http:// or https://")
	} else if strings.ContainsAny(v, " \t\r\n") {
		// The server stores the address verbatim: a stray newline from file()
		// or a heredoc would silently become a different adlist.
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid adlist address", "address must not contain whitespace")
	}
}
