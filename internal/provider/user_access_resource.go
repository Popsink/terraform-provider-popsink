package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

var (
	_ resource.Resource                = &userAccessResource{}
	_ resource.ResourceWithConfigure   = &userAccessResource{}
	_ resource.ResourceWithImportState = &userAccessResource{}
)

// The statuses of a popsink_user_access.
const (
	accessActive  = "active"
	accessWaiting = "waiting"
)

// NewUserAccessResource creates a new user access resource.
func NewUserAccessResource() resource.Resource { return &userAccessResource{} }

type userAccessResource struct{ client *client.ControlPlane }

type userAccessResourceModel struct {
	ID            types.String `tfsdk:"id"`
	EnvironmentID types.String `tfsdk:"environment_id"`
	Email         types.String `tfsdk:"email"`
	Role          types.String `tfsdk:"role"`
	Status        types.String `tfsdk:"status"`
	UserID        types.String `tfsdk:"user_id"`
}

func (r *userAccessResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_user_access"
}

func (r *userAccessResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Gives a member of the organization a role on an environment. For someone invited who has not joined yet, " +
			"it waits: the first apply after they join gives the role. Requires an organization API key created with the " +
			"organization role `admin`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "`<environment_id>/<email>`.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			attrEnvironmentID: schema.StringAttribute{
				Description:   "The ID of the environment. Changing it replaces the access.",
				Required:      true,
				Validators:    []validator.String{stringvalidator.RegexMatches(uuidPattern, "must be a UUID")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			attrEmail: schema.StringAttribute{
				Description:   "The user's email address, in lowercase: `popsink_user.<name>.email`. Changing it replaces the access.",
				Required:      true,
				Validators:    []validator.String{stringvalidator.RegexMatches(emailPattern, "must be an email address in lowercase")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"role": schema.StringAttribute{
				Description: "`admin`, `user`, or `reader`, which sees everything in the environment and changes nothing. " +
					"`reader` is refused until the data-plane has reported in and supports it.",
				Required:   true,
				Validators: []validator.String{stringvalidator.OneOf("admin", "user", "reader")},
			},
			attrStatus: schema.StringAttribute{
				Description:   "`active`, or `waiting` until the user joins the organization.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			attrUserID: schema.StringAttribute{
				Description:   "The user's ID, null while waiting.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *userAccessResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = controlPlaneClient(req.ProviderData, &resp.Diagnostics)
}

func (r *userAccessResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan userAccessResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	environmentID, email := plan.EnvironmentID.ValueString(), plan.Email.ValueString()
	plan.ID = types.StringValue(environmentID + "/" + email)

	member, err := r.memberOrInvitee(ctx, environmentID, email)
	if err != nil {
		resp.Diagnostics.AddError("Error Giving Access", fmt.Sprintf("Could not give %s access to environment %s: %s", email, environmentID, err))
		return
	}
	if member == nil {
		plan.Status = types.StringValue(accessWaiting)
		plan.UserID = types.StringNull()
		resp.Diagnostics.AddWarning("Access Waiting", fmt.Sprintf(
			"%s is invited but has not joined the organization, so they have no access to environment %s yet. "+
				"The first apply after they join gives it.", email, environmentID))
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}

	if err := r.client.AddEnvironmentMember(ctx, environmentID, member.MemberID, plan.Role.ValueString()); err != nil {
		detail := fmt.Sprintf("Could not give %s access to environment %s: %s", email, environmentID, err)
		if isStatus(err, http.StatusBadRequest) {
			detail += fmt.Sprintf("\n\nTo manage an access that exists, import it as %q.", plan.ID.ValueString())
		}
		resp.Diagnostics.AddError("Error Giving Access", detail)
		return
	}
	plan.Status = types.StringValue(accessActive)
	plan.UserID = types.StringValue(member.User.ID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Read drops from the state an access that is gone, and one that waited for a
// user who has joined since: the plan then gives it.
func (r *userAccessResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state userAccessResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	member := r.find(ctx, &state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if member != nil {
		state.Role = types.StringValue(member.Role)
		state.Status = types.StringValue(accessActive)
		state.UserID = types.StringValue(member.User.ID)
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
		return
	}
	if state.Status.ValueString() == accessWaiting {
		joined, err := r.memberOrInvitee(ctx, state.EnvironmentID.ValueString(), state.Email.ValueString())
		if err != nil && !errors.Is(err, errNotInvited) && !errors.Is(err, errNoEnvironment) {
			resp.Diagnostics.AddError("Error Reading Access", err.Error())
			return
		}
		if err == nil && joined == nil {
			return // still waiting
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *userAccessResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state userAccessResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A waiting access has nothing to change on the control plane yet.
	if state.Status.ValueString() == accessActive {
		member := r.find(ctx, &state, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
		if member == nil {
			resp.Diagnostics.AddError("Error Updating Access", fmt.Sprintf("%s lost access to environment %s since the plan: "+
				"plan again to give it back.", state.Email.ValueString(), state.EnvironmentID.ValueString()))
			return
		}
		if err := r.client.UpdateEnvironmentMember(ctx, state.EnvironmentID.ValueString(), member.MemberID, plan.Role.ValueString()); err != nil {
			resp.Diagnostics.AddError("Error Updating Access", fmt.Sprintf("Could not change the role of %s on environment %s: %s",
				state.Email.ValueString(), state.EnvironmentID.ValueString(), err))
			return
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *userAccessResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state userAccessResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	member := r.find(ctx, &state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || member == nil {
		return
	}
	if err := r.client.RemoveEnvironmentMember(ctx, state.EnvironmentID.ValueString(), member.MemberID); err != nil {
		resp.Diagnostics.AddError("Error Removing Access", fmt.Sprintf("Could not remove the access of %s to environment %s: %s",
			state.Email.ValueString(), state.EnvironmentID.ValueString(), err))
	}
}

func (r *userAccessResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importPair(ctx, attrEnvironmentID, attrEmail, req, resp)
}

// find returns the user's access to the environment, nil when either is gone.
func (r *userAccessResource) find(ctx context.Context, m *userAccessResourceModel, diags *diag.Diagnostics) *client.Member {
	id := m.EnvironmentID.ValueString()
	environment, err := r.client.GetEnvironment(ctx, id)
	if err == nil && environment == nil {
		return nil
	}
	var member *client.Member
	if err == nil {
		member, err = r.client.FindEnvironmentMember(ctx, id, m.UserID.ValueString(), m.Email.ValueString())
	}
	if err != nil {
		diags.AddError("Error Reading Access", fmt.Sprintf("Could not read who accesses environment %s: %s", id, err))
	}
	return member
}

var (
	errNotInvited    = errors.New("they are neither a member of the organization nor invited: add a popsink_user first")
	errNoEnvironment = errors.New("the environment does not exist")
)

// memberOrInvitee returns the organization membership of the user, in the
// organization the environment belongs to, or nil while they are only invited.
func (r *userAccessResource) memberOrInvitee(ctx context.Context, environmentID, email string) (*client.Member, error) {
	environment, err := r.client.GetEnvironment(ctx, environmentID)
	if err != nil {
		return nil, err
	}
	if environment == nil {
		return nil, errNoEnvironment
	}
	deployment, err := r.client.GetDeployment(ctx, environment.DeploymentID)
	if err != nil {
		return nil, err
	}
	if deployment == nil {
		return nil, errNoEnvironment
	}
	member, err := r.client.FindOrganizationMember(ctx, deployment.OrganizationID, "", email)
	if member != nil || err != nil {
		return member, err
	}
	invitation, err := r.client.FindOpenInvitation(ctx, deployment.OrganizationID, email)
	if err != nil {
		return nil, err
	}
	if invitation == nil {
		return nil, errNotInvited
	}
	return nil, nil
}
