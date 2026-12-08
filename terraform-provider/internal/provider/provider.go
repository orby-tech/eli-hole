// Package provider implements the elihole Terraform/OpenTofu provider.
package provider

import (
	"context"
	"os"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/orby-tech/eli-hole/terraform-provider/internal/client"
)

// Address is the provider source address (installed from a local mirror).
const Address = "registry.opentofu.org/orby/elihole"

const defaultTimeout = 30 * time.Second

var _ provider.Provider = (*eliholeProvider)(nil)

type eliholeProvider struct {
	version string
}

type providerModel struct {
	Endpoint       types.String `tfsdk:"endpoint"`
	APIKey         types.String `tfsdk:"api_key"`
	TimeoutSeconds types.Int64  `tfsdk:"timeout_seconds"`
}

// New returns a provider factory.
func New(version string) func() provider.Provider {
	return func() provider.Provider { return &eliholeProvider{version: version} }
}

func (p *eliholeProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "elihole"
	resp.Version = p.version
}

func (p *eliholeProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manage an EliHole DNS sinkhole (normally the cluster master) through its REST API /api/v1. " +
			"Edits on a master replicate to every slave.",
		Attributes: map[string]schema.Attribute{
			"endpoint": schema.StringAttribute{
				Optional:    true,
				Description: "Base URL of the EliHole instance, e.g. http://master:4410. Env: ELIHOLE_ENDPOINT.",
			},
			"api_key": schema.StringAttribute{
				Optional:    true,
				Sensitive:   true,
				Description: "Bearer token: the instance's API_KEY (or MCP_API_KEY when API_KEY is unset). Env: ELIHOLE_API_KEY.",
			},
			"timeout_seconds": schema.Int64Attribute{
				Optional:    true,
				Description: "HTTP timeout per request in seconds. Default 30.",
			},
		},
	}
}

func (p *eliholeProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if cfg.Endpoint.IsUnknown() || cfg.APIKey.IsUnknown() {
		// Values depend on other resources; defer until they are known.
		return
	}

	endpoint := firstNonEmpty(cfg.Endpoint.ValueString(), os.Getenv("ELIHOLE_ENDPOINT"))
	apiKey := firstNonEmpty(cfg.APIKey.ValueString(), os.Getenv("ELIHOLE_API_KEY"))

	if endpoint == "" {
		resp.Diagnostics.AddAttributeError(path.Root("endpoint"), "Missing EliHole endpoint",
			"Set provider attribute endpoint or env ELIHOLE_ENDPOINT.")
	}
	if apiKey == "" {
		resp.Diagnostics.AddAttributeError(path.Root("api_key"), "Missing EliHole API key",
			"Set provider attribute api_key or env ELIHOLE_API_KEY.")
	}
	timeout := defaultTimeout
	if !cfg.TimeoutSeconds.IsNull() && !cfg.TimeoutSeconds.IsUnknown() {
		if cfg.TimeoutSeconds.ValueInt64() <= 0 {
			resp.Diagnostics.AddAttributeError(path.Root("timeout_seconds"), "Invalid timeout",
				"timeout_seconds must be positive.")
		}
		timeout = time.Duration(cfg.TimeoutSeconds.ValueInt64()) * time.Second
	}
	if resp.Diagnostics.HasError() {
		return
	}

	c := client.New(endpoint, apiKey, timeout)
	resp.ResourceData = c
	resp.DataSourceData = c
}

func (p *eliholeProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewAdlistResource,
		NewBlockedDomainResource,
		NewAllowedDomainResource,
		NewLocalDNSRecordResource,
		NewSettingsResource,
		NewClusterNodeResource,
	}
}

func (p *eliholeProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
