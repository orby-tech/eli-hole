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

// sourceTerraform marks entries created by this provider.
const sourceTerraform = "terraform"

var entryTypes = []string{"exact", "wildcard", "regex"}

var (
	_ resource.Resource                   = (*domainEntryResource)(nil)
	_ resource.ResourceWithConfigure      = (*domainEntryResource)(nil)
	_ resource.ResourceWithImportState    = (*domainEntryResource)(nil)
	_ resource.ResourceWithValidateConfig = (*domainEntryResource)(nil)
)

// NewBlockedDomainResource is elihole_blocked_domain (blocklist entry).
func NewBlockedDomainResource() resource.Resource {
	return &domainEntryResource{
		list:     client.Blocklist,
		typeName: "_blocked_domain",
		what:     "A blocklist entry: matching queries are answered with a sinkhole response. The allowlist always wins.",
	}
}

// NewAllowedDomainResource is elihole_allowed_domain (whitelist entry).
func NewAllowedDomainResource() resource.Resource {
	return &domainEntryResource{
		list:     client.Whitelist,
		typeName: "_allowed_domain",
		what:     "An allowlist (whitelist) entry: matching domains are never blocked, even if a blocklist/adlist entry matches.",
	}
}

// domainEntryResource implements both entry resources; they differ only in the API list.
type domainEntryResource struct {
	client   *client.Client
	list     string
	typeName string
	what     string
}

type entryModel struct {
	ID      types.String `tfsdk:"id"`
	Domain  types.String `tfsdk:"domain"`
	Type    types.String `tfsdk:"type"`
	Enabled types.Bool   `tfsdk:"enabled"`
	Comment types.String `tfsdk:"comment"`
	Source  types.String `tfsdk:"source"`
}

func (r *domainEntryResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + r.typeName
}

func (r *domainEntryResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: r.what + " Edits on a cluster master replicate to all slaves.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Numeric entry id.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"domain": schema.StringAttribute{
				Required: true,
				Description: "Domain (type=exact), `*.parent` (type=wildcard, matches subdomains) or a regex (type=regex). " +
					"Must be trimmed and, unless type is regex, lowercase (regex patterns keep their case and match case-insensitively). " +
					"Unique together with type.",
				Validators: []validator.String{normalizedDomain{}},
			},
			"type": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString("exact"),
				Description: "exact | wildcard | regex. Default exact.",
				Validators:  []validator.String{stringvalidator.OneOf(entryTypes...)},
			},
			"enabled": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
				Description: "Whether the entry is active. Default true.",
			},
			"comment": schema.StringAttribute{
				Optional:    true,
				Description: "Free-form note.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"source": schema.StringAttribute{
				Computed:      true,
				Description:   "Who created the entry (\"terraform\" for entries created here; kept from the original on import).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

// ValidateConfig: wildcard entries must be written as `*.parent`.
func (r *domainEntryResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg entryModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() || cfg.Type.IsUnknown() || cfg.Domain.IsUnknown() || cfg.Domain.IsNull() {
		return
	}
	if cfg.Type.ValueString() == "wildcard" && !strings.HasPrefix(cfg.Domain.ValueString(), "*.") {
		resp.Diagnostics.AddAttributeError(path.Root("domain"), "Invalid wildcard domain",
			fmt.Sprintf("wildcard entries are written as \"*.parent\", e.g. %q", "*."+cfg.Domain.ValueString()))
	}
}

func (r *domainEntryResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req, &resp.Diagnostics)
}

func entryInput(m entryModel) client.EntryInput {
	return client.EntryInput{
		Domain:  m.Domain.ValueString(),
		Type:    m.Type.ValueString(),
		Enabled: m.Enabled.ValueBool(),
		Comment: ptrString(m.Comment),
		Source:  sourceTerraform,
	}
}

func entryToModel(e *client.Entry, m *entryModel) {
	m.ID = formatID(e.ID)
	m.Domain = types.StringValue(e.Domain)
	m.Type = types.StringValue(e.Type)
	m.Enabled = types.BoolValue(e.Enabled)
	m.Comment = optString(e.Comment)
	m.Source = optString(e.Source)
}

func (r *domainEntryResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan entryModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	e, err := r.client.CreateEntry(ctx, r.list, entryInput(plan))
	if err != nil {
		resp.Diagnostics.AddError("Failed to create "+r.list+" entry", err.Error())
		return
	}
	entryToModel(e, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *domainEntryResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state entryModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, err := parseID(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid entry id in state", err.Error())
		return
	}
	e, err := r.client.GetEntry(ctx, r.list, id)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Failed to read "+r.list+" entry", err.Error())
		return
	}
	entryToModel(e, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *domainEntryResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state entryModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, err := parseID(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid entry id in state", err.Error())
		return
	}
	e, err := r.client.UpdateEntry(ctx, r.list, id, entryInput(plan))
	if err != nil {
		resp.Diagnostics.AddError("Failed to update "+r.list+" entry", err.Error())
		return
	}
	entryToModel(e, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *domainEntryResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state entryModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, err := parseID(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid entry id in state", err.Error())
		return
	}
	if err := r.client.DeleteEntry(ctx, r.list, id); err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Failed to delete "+r.list+" entry", err.Error())
	}
}

// ImportState accepts a numeric id or "<type>:<domain>" (e.g. "wildcard:*.tracker.io").
func (r *domainEntryResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if _, err := parseID(req.ID); err == nil {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
		return
	}
	entryType, domain, ok := strings.Cut(req.ID, ":")
	if !ok || domain == "" || !validEntryType(entryType) {
		resp.Diagnostics.AddError("Invalid import id",
			fmt.Sprintf("expected a numeric id or <type>:<domain> with type one of %s, got %q", strings.Join(entryTypes, "|"), req.ID))
		return
	}
	if r.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "cannot look up an entry by domain")
		return
	}
	e, err := r.client.FindEntry(ctx, r.list, entryType, domain)
	if err != nil {
		resp.Diagnostics.AddError("Cannot import "+r.list+" entry", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), formatID(e.ID))...)
}

func validEntryType(t string) bool {
	for _, v := range entryTypes {
		if v == t {
			return true
		}
	}
	return false
}
