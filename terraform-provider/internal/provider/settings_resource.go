package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/orby-tech/eli-hole/terraform-provider/internal/client"
)

// settingsID is the fixed id of the singleton settings resource.
const settingsID = "settings"

var (
	_ resource.Resource                = (*settingsResource)(nil)
	_ resource.ResourceWithConfigure   = (*settingsResource)(nil)
	_ resource.ResourceWithImportState = (*settingsResource)(nil)
)

// NewSettingsResource is elihole_settings (singleton).
func NewSettingsResource() resource.Resource { return &settingsResource{} }

type settingsResource struct {
	client *client.Client
}

type settingsModel struct {
	ID        types.String `tfsdk:"id"`
	Upstreams types.List   `tfsdk:"upstreams"`
	CacheTTL  types.Int64  `tfsdk:"cache_ttl"`
}

func (r *settingsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_settings"
}

func (r *settingsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Replicated DNS settings of the instance (singleton: declare it at most once per provider). " +
			"Only settings the master pushes to slaves are managed here; node-local settings " +
			"(DNSSEC enforcement, rate limit, pause) stay in the admin UI. Creating the resource adopts the " +
			"current settings and applies the configured attributes; omitted attributes are left as they are. " +
			"Destroying it only removes it from state: the instance keeps its settings.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Always \"settings\".",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"upstreams": schema.ListAttribute{
				ElementType: types.StringType,
				Optional:    true,
				Computed:    true,
				Description: "Upstream resolvers in priority order, \"ip:port\" or \"[ipv6]:port\" in canonical form " +
					"(e.g. \"1.1.1.1:53\", \"[2606:4700:4700::1111]:53\"). Replaces the whole list. Unset = keep the server's list.",
				Validators: []validator.List{
					listvalidator.SizeAtLeast(1),
					listvalidator.UniqueValues(),
					listvalidator.ValueStringsAre(upstreamValidator{}),
				},
				PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
			},
			"cache_ttl": schema.Int64Attribute{
				Optional:      true,
				Computed:      true,
				Description:   "DNS response cache TTL in seconds (0 disables caching). Unset = keep the server's value.",
				Validators:    []validator.Int64{int64validator.AtLeast(0)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *settingsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req, &resp.Diagnostics)
}

// settingsInput sends only the attributes set in the configuration.
func settingsInput(ctx context.Context, m settingsModel, diags *diag.Diagnostics) client.SettingsInput {
	var in client.SettingsInput
	if !m.Upstreams.IsNull() && !m.Upstreams.IsUnknown() {
		diags.Append(m.Upstreams.ElementsAs(ctx, &in.Upstreams, false)...)
	}
	if !m.CacheTTL.IsNull() && !m.CacheTTL.IsUnknown() {
		ttl := m.CacheTTL.ValueInt64()
		in.CacheTTL = &ttl
	}
	return in
}

func settingsToModel(ctx context.Context, s *client.Settings, m *settingsModel, diags *diag.Diagnostics) {
	m.ID = types.StringValue(settingsID)
	upstreams, d := types.ListValueFrom(ctx, types.StringType, s.Upstreams)
	diags.Append(d...)
	m.Upstreams = upstreams
	m.CacheTTL = types.Int64Value(s.CacheTTL)
}

// apply PATCHes the configured attributes and stores what the server reports.
func (r *settingsResource) apply(ctx context.Context, cfg tfsdkGetter, state stateSetter, diags *diag.Diagnostics) {
	var plan settingsModel
	diags.Append(cfg.Get(ctx, &plan)...)
	if diags.HasError() {
		return
	}
	in := settingsInput(ctx, plan, diags)
	if diags.HasError() {
		return
	}
	s, err := r.client.UpdateSettings(ctx, in)
	if err != nil {
		diags.AddError("Failed to update settings", err.Error())
		return
	}
	settingsToModel(ctx, s, &plan, diags)
	if diags.HasError() {
		return
	}
	diags.Append(state.Set(ctx, &plan)...)
}

type tfsdkGetter interface {
	Get(ctx context.Context, target any) diag.Diagnostics
}

type stateSetter interface {
	Set(ctx context.Context, val any) diag.Diagnostics
}

func (r *settingsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *settingsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *settingsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state settingsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := r.client.GetSettings(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Failed to read settings", err.Error())
		return
	}
	settingsToModel(ctx, s, &state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Delete leaves the server untouched: settings always exist, and resetting
// upstreams to a built-in default would silently reroute every DNS query.
func (r *settingsResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning("EliHole settings left unchanged",
		"elihole_settings was removed from state only; the instance keeps its current upstreams and cache TTL.")
}

// ImportState accepts only the fixed id "settings".
func (r *settingsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != settingsID {
		resp.Diagnostics.AddError("Invalid import id", fmt.Sprintf("elihole_settings is a singleton: import it with id %q, got %q", settingsID, req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), settingsID)...)
}
