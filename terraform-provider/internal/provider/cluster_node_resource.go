package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/orby-tech/eli-hole/terraform-provider/internal/client"
)

var (
	_ resource.Resource                = (*clusterNodeResource)(nil)
	_ resource.ResourceWithConfigure   = (*clusterNodeResource)(nil)
	_ resource.ResourceWithImportState = (*clusterNodeResource)(nil)
)

// NewClusterNodeResource is elihole_cluster_node.
func NewClusterNodeResource() resource.Resource { return &clusterNodeResource{} }

type clusterNodeResource struct {
	client *client.Client
}

type clusterNodeModel struct {
	ID     types.String `tfsdk:"id"`
	Name   types.String `tfsdk:"name"`
	URL    types.String `tfsdk:"url"`
	APIKey types.String `tfsdk:"api_key"`
}

func (r *clusterNodeResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_cluster_node"
}

func (r *clusterNodeResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A slave registered on the cluster master: the master pushes its config to `url` " +
			"with `api_key`. Master only (a slave or standalone instance answers 409). " +
			"Destroy removes the registration only; a running slave registers itself again on its next start.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Numeric node id.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required: true,
				Description: "Unique node name; must equal the slave's INSTANCE_NAME, which is the key " +
					"the slave registers itself under. Renaming updates in place.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1), notBlank{}},
			},
			"url": schema.StringAttribute{
				Required: true,
				Description: "Base URL the master pushes config to (http/https, unique). Keep it equal to the " +
					"slave's INSTANCE_URL, or every slave restart re-registers it and the next plan reverts it.",
				Validators: []validator.String{httpURLValidator{attr: "node URL"}},
			},
			"api_key": schema.StringAttribute{
				Required:  true,
				Sensitive: true,
				Description: "Key the master sends as x-cluster-key (the slave's CLUSTER_API_KEY). Write-only: " +
					"the API never returns it, so state keeps the configured value and a change made " +
					"outside Terraform is not detected.",
				Validators: []validator.String{notBlank{}},
			},
		},
	}
}

func (r *clusterNodeResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req, &resp.Diagnostics)
}

func nodeInput(m clusterNodeModel) client.NodeInput {
	return client.NodeInput{Name: m.Name.ValueString(), URL: m.URL.ValueString(), APIKey: m.APIKey.ValueString()}
}

// nodeToModel copies server fields; api_key is never read back.
func nodeToModel(n *client.Node, m *clusterNodeModel) {
	m.ID = formatID(n.ID)
	m.Name = types.StringValue(n.Name)
	m.URL = types.StringValue(n.URL)
}

func (r *clusterNodeResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan clusterNodeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	n, err := r.client.CreateNode(ctx, nodeInput(plan))
	if client.IsConflict(err) {
		resp.Diagnostics.AddError("Cluster node already registered",
			err.Error()+"\n\nThe slave probably registered itself on startup. Adopt it with "+
				"`tofu import <resource address> "+plan.Name.ValueString()+"` (the next apply then sets url/api_key from config).")
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Failed to create cluster node", err.Error())
		return
	}
	nodeToModel(n, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Read follows the node by id; if the id is gone but a node with the same name
// exists (deleted in the UI and re-registered by the slave), it rebinds to it,
// since the name is what a slave registers under.
func (r *clusterNodeResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state clusterNodeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, err := parseID(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid node id in state", err.Error())
		return
	}
	n, err := r.client.GetNode(ctx, id)
	if client.IsNotFound(err) && state.Name.ValueString() != "" {
		n, err = r.client.FindNodeByName(ctx, state.Name.ValueString())
	}
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Failed to read cluster node", err.Error())
		return
	}
	nodeToModel(n, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *clusterNodeResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state clusterNodeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, err := parseID(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid node id in state", err.Error())
		return
	}
	n, err := r.client.UpdateNode(ctx, id, nodeInput(plan))
	if err != nil {
		resp.Diagnostics.AddError("Failed to update cluster node", err.Error())
		return
	}
	nodeToModel(n, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *clusterNodeResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state clusterNodeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, err := parseID(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid node id in state", err.Error())
		return
	}
	if err := r.client.DeleteNode(ctx, id); err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Failed to delete cluster node", err.Error())
	}
}

// ImportState accepts a numeric id or a node name (a purely numeric name must be
// imported by id). api_key cannot be read: the first plan after import shows it
// as an in-place update that sends the configured key.
func (r *clusterNodeResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if _, err := parseID(req.ID); err == nil {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
		return
	}
	if req.ID == "" {
		resp.Diagnostics.AddError("Invalid import id", "expected a numeric node id or a node name")
		return
	}
	if r.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "cannot look up a node by name")
		return
	}
	n, err := r.client.FindNodeByName(ctx, req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Cannot import cluster node", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), formatID(n.ID))...)
}
