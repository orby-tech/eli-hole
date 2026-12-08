package provider

import (
	"context"
	"fmt"
	"net/netip"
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

// lowercaseDomain rejects names the server would rewrite (local DNS records are
// stored trimmed and lowercased).
type lowercaseDomain struct{}

func (lowercaseDomain) Description(context.Context) string { return "must be trimmed and lowercase" }

func (v lowercaseDomain) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (lowercaseDomain) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	s := req.ConfigValue.ValueString()
	if want := strings.ToLower(strings.TrimSpace(s)); s != want {
		resp.Diagnostics.AddAttributeError(req.Path, "Domain is not normalized",
			fmt.Sprintf("EliHole stores local DNS names trimmed and lowercased; use %q instead of %q.", want, s))
	}
}

// cnameTarget mirrors the server's CNAME target check.
var cnameTarget = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

// localRecordTargetError checks target against the record type like the
// server does (A: IPv4, AAAA: IPv6, CNAME: host name); "" means valid.
func localRecordTargetError(recordType, target string) string {
	switch recordType {
	case "A":
		if a, err := netip.ParseAddr(target); err != nil || !a.Is4() {
			return "type A needs an IPv4 address, e.g. 192.168.1.10"
		}
	case "AAAA":
		if a, err := netip.ParseAddr(target); err != nil || !a.Is6() || a.Zone() != "" {
			return "type AAAA needs an IPv6 address without zone, e.g. fd00::10"
		}
	case "CNAME":
		if !cnameTarget.MatchString(target) {
			return "type CNAME needs a host name (letters, digits, '.', '-', '_')"
		}
	}
	return ""
}

// canonicalUpstream returns "" when s is an upstream in the exact form the
// server reports it ("ip:port", "[ipv6]:port"), else a message with a hint.
// The server accepts looser input ("1.1.1.1", "[::1]") but reads it back in
// canonical form, which would show as a diff on every plan.
func canonicalUpstream(s string) string {
	if a, err := netip.ParseAddr(s); err == nil {
		return fmt.Sprintf("include the port: use %q", netip.AddrPortFrom(a.WithZone(""), 53).String())
	}
	ap, err := netip.ParseAddrPort(s)
	if err != nil {
		return "must be ip:port or [ipv6]:port, e.g. 1.1.1.1:53 or [2606:4700:4700::1111]:53"
	}
	a := ap.Addr()
	switch {
	case ap.Port() == 0:
		return "port must be 1-65535"
	case a.Zone() != "":
		return "IPv6 zones are not supported"
	case ipv4Compatible(a):
		// IPv4-compatible (::a.b.c.d, deprecated): Erlang and Go print it differently.
		return "deprecated IPv4-compatible IPv6 address; use the IPv4 address instead"
	case ap.String() != s:
		return fmt.Sprintf("not in canonical form: use %q", ap.String())
	}
	return ""
}

// upstreamValidator applies canonicalUpstream to one list element.
type upstreamValidator struct{}

func (upstreamValidator) Description(context.Context) string {
	return "must be ip:port or [ipv6]:port in canonical form"
}

func (v upstreamValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (upstreamValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if msg := canonicalUpstream(req.ConfigValue.ValueString()); msg != "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid upstream", msg)
	}
}

// ipv4Compatible reports ::a.b.c.d (first 96 bits zero, but not :: or ::1).
func ipv4Compatible(a netip.Addr) bool {
	if !a.Is6() || a == netip.IPv6Unspecified() || a == netip.IPv6Loopback() {
		return false
	}
	b := a.As16()
	return [12]byte(b[:12]) == [12]byte{}
}
