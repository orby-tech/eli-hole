package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/orby-tech/eli-hole/terraform-provider/internal/client"
)

var (
	_ resource.Resource                = (*adlistResource)(nil)
	_ resource.ResourceWithConfigure   = (*adlistResource)(nil)
	_ resource.ResourceWithImportState = (*adlistResource)(nil)
)

// NewAdlistResource is the elihole_adlist resource.
func NewAdlistResource() resource.Resource { return &adlistResource{} }

type adlistResource struct {
	client *client.Client
}

type adlistModel struct {
	ID            types.String `tfsdk:"id"`
	Address       types.String `tfsdk:"address"`
	Enabled       types.Bool   `tfsdk:"enabled"`
	Comment       types.String `tfsdk:"comment"`
	DomainCount   types.Int64  `tfsdk:"domain_count"`
	LastUpdatedAt types.String `tfsdk:"last_updated_at"`
}

func (r *adlistResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_adlist"
}

func (r *adlistResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "An adlist (blocklist subscription URL). Gravity downloads it on schedule; " +
			"deleting the adlist removes the domains it contributed.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Numeric adlist id.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"address": schema.StringAttribute{
				Required:    true,
				Description: "HTTP(S) URL of the list (hosts or plain domains format). Unique.",
				Validators:  []validator.String{httpURLValidator{attr: "adlist address"}},
			},
			"enabled": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
				Description: "Whether gravity uses this list. Default true.",
			},
			"comment": schema.StringAttribute{
				Optional:    true,
				Description: "Free-form note.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"domain_count": schema.Int64Attribute{
				Computed:    true,
				Description: "Domains loaded from the list by the last gravity run.",
			},
			"last_updated_at": schema.StringAttribute{
				Computed:    true,
				Description: "Time of the last gravity download (ISO 8601), null if never.",
			},
		},
	}
}

func (r *adlistResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req, &resp.Diagnostics)
}

func adlistInput(m adlistModel) client.AdlistInput {
	return client.AdlistInput{
		Address: m.Address.ValueString(),
		Enabled: m.Enabled.ValueBool(),
		Comment: ptrString(m.Comment),
	}
}

func adlistToModel(a *client.Adlist, m *adlistModel) {
	m.ID = formatID(a.ID)
	m.Address = types.StringValue(a.Address)
	m.Enabled = types.BoolValue(a.Enabled)
	m.Comment = optString(a.Comment)
	m.DomainCount = types.Int64Value(a.DomainCount)
	m.LastUpdatedAt = optString(a.LastUpdatedAt)
}

func (r *adlistResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan adlistModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	a, err := r.client.CreateAdlist(ctx, adlistInput(plan))
	if err != nil {
		resp.Diagnostics.AddError("Failed to create adlist", err.Error())
		return
	}
	adlistToModel(a, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *adlistResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state adlistModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, err := parseID(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid adlist id in state", err.Error())
		return
	}
	a, err := r.client.GetAdlist(ctx, id)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Failed to read adlist", err.Error())
		return
	}
	adlistToModel(a, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *adlistResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state adlistModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, err := parseID(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid adlist id in state", err.Error())
		return
	}
	a, err := r.client.UpdateAdlist(ctx, id, adlistInput(plan))
	if err != nil {
		resp.Diagnostics.AddError("Failed to update adlist", err.Error())
		return
	}
	adlistToModel(a, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *adlistResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state adlistModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, err := parseID(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid adlist id in state", err.Error())
		return
	}
	if err := r.client.DeleteAdlist(ctx, id); err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Failed to delete adlist", err.Error())
	}
}

// ImportState accepts a numeric id or the adlist address.
func (r *adlistResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if _, err := parseID(req.ID); err == nil {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
		return
	}
	if r.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "cannot look up an adlist by address")
		return
	}
	a, err := r.client.FindAdlistByAddress(ctx, req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Cannot import adlist",
			fmt.Sprintf("import id must be a numeric id or an existing adlist address: %s", err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), formatID(a.ID))...)
}
