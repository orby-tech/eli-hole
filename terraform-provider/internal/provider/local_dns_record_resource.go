package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/orby-tech/eli-hole/terraform-provider/internal/client"
)

var localRecordTypes = []string{"A", "AAAA", "CNAME"}

var (
	_ resource.Resource                   = (*localDNSRecordResource)(nil)
	_ resource.ResourceWithConfigure      = (*localDNSRecordResource)(nil)
	_ resource.ResourceWithImportState    = (*localDNSRecordResource)(nil)
	_ resource.ResourceWithValidateConfig = (*localDNSRecordResource)(nil)
)

// NewLocalDNSRecordResource is elihole_local_dns_record.
func NewLocalDNSRecordResource() resource.Resource { return &localDNSRecordResource{} }

type localDNSRecordResource struct {
	client *client.Client
}

type localRecordModel struct {
	ID      types.String `tfsdk:"id"`
	Domain  types.String `tfsdk:"domain"`
	Type    types.String `tfsdk:"type"`
	Target  types.String `tfsdk:"target"`
	Enabled types.Bool   `tfsdk:"enabled"`
	Comment types.String `tfsdk:"comment"`
}

func (r *localDNSRecordResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_local_dns_record"
}

func (r *localDNSRecordResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A local DNS record answered by EliHole itself (A/AAAA/CNAME), e.g. names for LAN hosts. " +
			"Edits on a cluster master replicate to all slaves.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Numeric record id.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"domain": schema.StringAttribute{
				Required:    true,
				Description: "Name to answer for, e.g. nas.lan. Must be trimmed and lowercase. Unique together with type.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1), lowercaseDomain{}},
			},
			"type": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString("A"),
				Description: "A | AAAA | CNAME. Default A.",
				Validators:  []validator.String{stringvalidator.OneOf(localRecordTypes...)},
			},
			"target": schema.StringAttribute{
				Required:    true,
				Description: "IPv4 address (A), IPv6 address (AAAA) or host name (CNAME). Stored verbatim.",
			},
			"enabled": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
				Description: "Whether the record is answered. Default true. Disabled records are not replicated to slaves.",
			},
			"comment": schema.StringAttribute{
				Optional:    true,
				Description: "Free-form note (not replicated to slaves).",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
		},
	}
}

// ValidateConfig: target must match the record type (null type = default A).
func (r *localDNSRecordResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg localRecordModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() || cfg.Type.IsUnknown() || cfg.Target.IsUnknown() || cfg.Target.IsNull() {
		return
	}
	recordType := cfg.Type.ValueString()
	if cfg.Type.IsNull() {
		recordType = "A"
	}
	if msg := localRecordTargetError(recordType, cfg.Target.ValueString()); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("target"), "Invalid local DNS target", msg)
	}
}

func (r *localDNSRecordResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req, &resp.Diagnostics)
}

func localRecordInput(m localRecordModel) client.LocalRecordInput {
	return client.LocalRecordInput{
		Domain:  m.Domain.ValueString(),
		Type:    m.Type.ValueString(),
		Target:  m.Target.ValueString(),
		Enabled: m.Enabled.ValueBool(),
		Comment: ptrString(m.Comment),
	}
}

func localRecordToModel(rec *client.LocalRecord, m *localRecordModel) {
	m.ID = formatID(rec.ID)
	m.Domain = types.StringValue(rec.Domain)
	m.Type = types.StringValue(rec.Type)
	m.Target = types.StringValue(rec.Target)
	m.Enabled = types.BoolValue(rec.Enabled)
	m.Comment = optString(rec.Comment)
}

func (r *localDNSRecordResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan localRecordModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	rec, err := r.client.CreateLocalRecord(ctx, localRecordInput(plan))
	if err != nil {
		resp.Diagnostics.AddError("Failed to create local DNS record", err.Error())
		return
	}
	localRecordToModel(rec, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *localDNSRecordResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state localRecordModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, err := parseID(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid record id in state", err.Error())
		return
	}
	rec, err := r.client.GetLocalRecord(ctx, id)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Failed to read local DNS record", err.Error())
		return
	}
	localRecordToModel(rec, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *localDNSRecordResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state localRecordModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, err := parseID(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid record id in state", err.Error())
		return
	}
	rec, err := r.client.UpdateLocalRecord(ctx, id, localRecordInput(plan))
	if err != nil {
		resp.Diagnostics.AddError("Failed to update local DNS record", err.Error())
		return
	}
	localRecordToModel(rec, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *localDNSRecordResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state localRecordModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, err := parseID(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid record id in state", err.Error())
		return
	}
	if err := r.client.DeleteLocalRecord(ctx, id); err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Failed to delete local DNS record", err.Error())
	}
}

// ImportState accepts a numeric id or "<type>:<domain>" (e.g. "A:nas.lan").
func (r *localDNSRecordResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if _, err := parseID(req.ID); err == nil {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
		return
	}
	recordType, domain, ok := strings.Cut(req.ID, ":")
	if !ok || domain == "" || !validLocalRecordType(recordType) {
		resp.Diagnostics.AddError("Invalid import id",
			fmt.Sprintf("expected a numeric id or <type>:<domain> with type one of %s, got %q", strings.Join(localRecordTypes, "|"), req.ID))
		return
	}
	if r.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "cannot look up a record by domain")
		return
	}
	rec, err := r.client.FindLocalRecord(ctx, recordType, domain)
	if err != nil {
		resp.Diagnostics.AddError("Cannot import local DNS record", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), formatID(rec.ID))...)
}

func validLocalRecordType(t string) bool {
	for _, v := range localRecordTypes {
		if v == t {
			return true
		}
	}
	return false
}
