package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

// normalizedDomain rejects values the server would rewrite (it trims and
// lowercases every domain, regex patterns included). Silently accepting them
// would make every plan show a diff, so fail at validate time instead.
type normalizedDomain struct{}

func (normalizedDomain) Description(context.Context) string {
	return "must be lowercase without surrounding whitespace"
}

func (v normalizedDomain) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (normalizedDomain) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	s := req.ConfigValue.ValueString()
	if want := strings.ToLower(strings.TrimSpace(s)); s != want {
		resp.Diagnostics.AddAttributeError(req.Path, "Domain is not normalized",
			fmt.Sprintf("EliHole stores domains trimmed and lowercased; use %q instead of %q. "+
				"Regex patterns are lowercased too, so write them in lowercase (e.g. [0-9] instead of \\d is fine, \\D is not).", want, s))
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
