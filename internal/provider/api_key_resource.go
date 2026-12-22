package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

var (
	_ resource.Resource                = &apiKeyResource{}
	_ resource.ResourceWithConfigure   = &apiKeyResource{}
	_ resource.ResourceWithImportState = &apiKeyResource{}
)

// NewAPIKeyResource creates a new API key resource.
func NewAPIKeyResource() resource.Resource { return &apiKeyResource{} }

type apiKeyResource struct{ client *client.ControlPlane }

type apiKeyResourceModel struct {
	ID               types.String      `tfsdk:"id"`
	OrganizationID   types.String      `tfsdk:"organization_id"`
	Name             types.String      `tfsdk:"name"`
	EnvironmentRoles map[string]string `tfsdk:"environment_roles"`
	Key              types.String      `tfsdk:"key"`
}

func (r *apiKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_api_key"
}

func (r *apiKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages an organization API key that reaches the environments it is given a role on. It gets no role on the " +
			"organization: a key that manages the organization is created in the console. Requires an organization API key " +
			"created with the organization role `admin`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The API key ID.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			attrOrganizationID: schema.StringAttribute{
				Description:   "The ID of the organization, the one of the API key the provider uses. Changing it replaces the key.",
				Required:      true,
				Validators:    []validator.String{stringvalidator.RegexMatches(uuidPattern, "must be a UUID")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Description:   "The key's display name. Changing it replaces the key.",
				Required:      true,
				Validators:    []validator.String{stringvalidator.LengthAtLeast(1)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"environment_roles": schema.MapAttribute{
				Description: "The key's role, `admin` or `user`, on each environment it reaches, by environment ID. " +
					"`admin` creates and changes resources. Changing it keeps the key.",
				ElementType: types.StringType,
				Optional:    true,
				Computed:    true,
				Default:     mapdefault.StaticValue(basetypes.NewMapValueMust(types.StringType, nil)),
				Validators: []validator.Map{
					mapvalidator.KeysAre(stringvalidator.RegexMatches(uuidPattern, "must be a UUID")),
					mapvalidator.ValueStringsAre(stringvalidator.OneOf("admin", "user")),
				},
			},
			"key": schema.StringAttribute{
				Description: "The key itself. The control plane gives it at creation only, so it is kept in the state. " +
					"Null on an imported key.",
				Computed:      true,
				Sensitive:     true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *apiKeyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = controlPlaneClient(req.ProviderData, &resp.Diagnostics)
}

func (r *apiKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan apiKeyResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	grants := make([]client.EnvironmentGrant, 0, len(plan.EnvironmentRoles))
	for id, role := range plan.EnvironmentRoles {
		grants = append(grants, client.EnvironmentGrant{EnvironmentID: id, Role: role})
	}
	key, err := r.client.CreateAPIKey(ctx, plan.OrganizationID.ValueString(), plan.Name.ValueString(), grants)
	if err != nil {
		resp.Diagnostics.AddError("Error Creating API Key", fmt.Sprintf("Could not create API key %s: %s", plan.Name.ValueString(), err))
		return
	}
	plan.ID = types.StringValue(key.ID)
	plan.Key = types.StringValue(key.Key)
	tflog.Info(ctx, "Created API key", map[string]any{"id": key.ID})
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *apiKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state apiKeyResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	organizationID, id := state.OrganizationID.ValueString(), state.ID.ValueString()
	key, err := r.client.GetAPIKey(ctx, organizationID, id)
	if err != nil {
		resp.Diagnostics.AddError("Error Reading API Key", fmt.Sprintf("Could not read API key %s: %s", id, err))
		return
	}
	if key == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	if key.OrganizationRole != nil {
		resp.Diagnostics.AddError("Unsupported API Key", fmt.Sprintf("API key %s (%s) has the organization role %s. "+
			"popsink_api_key only manages keys without one; manage this one in the console.", key.Name, id, *key.OrganizationRole))
		return
	}
	grants, err := r.client.ListAPIKeyGrants(ctx, organizationID, id)
	if err != nil {
		resp.Diagnostics.AddError("Error Reading API Key", fmt.Sprintf("Could not read the environments of API key %s: %s", id, err))
		return
	}
	state.Name = types.StringValue(key.Name)
	state.EnvironmentRoles = make(map[string]string, len(grants))
	for _, grant := range grants {
		state.EnvironmentRoles[grant.EnvironmentID] = grant.Role
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update changes the environments the key reaches. Each success is recorded, so
// that a failure half-way leaves the state true.
func (r *apiKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state apiKeyResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if state.EnvironmentRoles == nil {
		state.EnvironmentRoles = map[string]string{}
	}
	if environmentID, err := r.reconcile(ctx, &state, plan.EnvironmentRoles); err != nil {
		resp.Diagnostics.AddError("Error Updating API Key", fmt.Sprintf("Could not change the role of API key %s on environment %s: %s",
			state.ID.ValueString(), environmentID, err))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *apiKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state apiKeyResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteAPIKey(ctx, state.OrganizationID.ValueString(), state.ID.ValueString()); err != nil {
		resp.Diagnostics.AddError("Error Deleting API Key", fmt.Sprintf("Could not revoke API key %s: %s", state.ID.ValueString(), err))
	}
}

// ImportState takes "<organization id>/<key id>".
func (r *apiKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importPair(ctx, attrOrganizationID, "id", req, resp)
}

// reconcile brings the key's environments from state to want, keeping state in
// step, and names the environment it stopped at.
func (r *apiKeyResource) reconcile(ctx context.Context, state *apiKeyResourceModel, want map[string]string) (string, error) {
	organizationID, id := state.OrganizationID.ValueString(), state.ID.ValueString()
	for environmentID, role := range want {
		current, has := state.EnvironmentRoles[environmentID]
		if has && current == role {
			continue
		}
		change := r.client.AddAPIKeyGrant
		if has {
			change = r.client.UpdateAPIKeyGrant
		}
		if err := change(ctx, organizationID, id, client.EnvironmentGrant{EnvironmentID: environmentID, Role: role}); err != nil {
			return environmentID, err
		}
		state.EnvironmentRoles[environmentID] = role
	}
	for environmentID := range state.EnvironmentRoles {
		if _, keep := want[environmentID]; keep {
			continue
		}
		if err := r.client.RemoveAPIKeyGrant(ctx, organizationID, id, environmentID); err != nil {
			return environmentID, err
		}
		delete(state.EnvironmentRoles, environmentID)
	}
	return "", nil
}
