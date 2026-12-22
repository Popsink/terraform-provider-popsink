package provider

import (
	"context"
	"fmt"
	"net/http"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

var (
	_ resource.Resource                = &userResource{}
	_ resource.ResourceWithConfigure   = &userResource{}
	_ resource.ResourceWithImportState = &userResource{}
)

// The statuses of a popsink_user.
const (
	userInvited = "invited"
	userMember  = "member"
)

// emailPattern refuses capitals: the control plane lowers them, and the state
// would differ from the configuration.
var emailPattern = regexp.MustCompile(`^[^\s@A-Z/]+@[^\s@A-Z/]+$`)

// waitingReasons words what the API answers when someone who has an account did
// not join at once.
var waitingReasons = map[string]string{
	"email_unverified":  "they have not verified that email address on their Popsink account",
	"email_not_primary": "that email address is not the primary one of their Popsink account",
	"unverifiable":      "the control plane could not check their email address",
}

// NewUserResource creates a new user resource.
func NewUserResource() resource.Resource { return &userResource{} }

type userResource struct{ client *client.ControlPlane }

type userResourceModel struct {
	ID             types.String `tfsdk:"id"`
	OrganizationID types.String `tfsdk:"organization_id"`
	Email          types.String `tfsdk:"email"`
	Role           types.String `tfsdk:"role"`
	Status         types.String `tfsdk:"status"`
	WaitingReason  types.String `tfsdk:"waiting_reason"`
	UserID         types.String `tfsdk:"user_id"`
}

func (r *userResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_user"
}

func (r *userResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages someone's membership of a Popsink organization, by invitation, with the organization role `user`. " +
			"They join once they sign in with that email address, verified. Requires an organization API key created with the " +
			"organization role `admin`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "`<organization_id>/<email>`.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			attrOrganizationID: schema.StringAttribute{
				Description:   "The ID of the organization, the API key's own. Changing it replaces the user.",
				Required:      true,
				Validators:    []validator.String{stringvalidator.RegexMatches(uuidPattern, "must be a UUID")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			attrEmail: schema.StringAttribute{
				Description:   "The email address to invite, in lowercase. Changing it replaces the user.",
				Required:      true,
				Validators:    []validator.String{stringvalidator.RegexMatches(emailPattern, "must be an email address in lowercase")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"role": schema.StringAttribute{
				Description: "The role on the organization. An API key only invites a `user`: an `admin` is made in the console.",
				Computed:    true,
			},
			attrStatus: schema.StringAttribute{
				Description: "`invited` until they join, then `member`.",
				Computed:    true,
			},
			"waiting_reason": schema.StringAttribute{
				Description: "Why someone who already had an account did not join at once: `email_unverified`, `email_not_primary` " +
					"or `unverifiable`. Null otherwise.",
				Computed: true,
			},
			attrUserID: schema.StringAttribute{
				Description: "The user's ID, null until they join.",
				Computed:    true,
			},
		},
	}
}

func (r *userResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = controlPlaneClient(req.ProviderData, &resp.Diagnostics)
}

func (r *userResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan userResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	organizationID, email := plan.OrganizationID.ValueString(), plan.Email.ValueString()
	invitation, err := r.client.SendInvitation(ctx, organizationID, email)
	if err != nil {
		detail := fmt.Sprintf("Could not invite %s: %s", email, err)
		if isStatus(err, http.StatusConflict) || isStatus(err, http.StatusBadRequest) {
			detail += fmt.Sprintf("\n\nTo manage someone already invited or already a member, import them as %q.", organizationID+"/"+email)
		}
		resp.Diagnostics.AddError("Error Inviting User", detail)
		return
	}

	plan.ID = types.StringValue(organizationID + "/" + email)
	plan.invited(invitation)
	if invitation.Status == client.InvitationAccepted {
		member, err := r.client.FindOrganizationMember(ctx, organizationID, "", email)
		switch {
		case err != nil: // they are in: the next refresh fills the state
			resp.Diagnostics.AddWarning("User Not Read Back", fmt.Sprintf("%s joined, but could not be read back: %s", email, err))
		case member != nil:
			plan.joined(member)
		}
	} else if reason, waiting := waitingReasons[plan.WaitingReason.ValueString()]; waiting {
		resp.Diagnostics.AddWarning("Invitation Waiting",
			fmt.Sprintf("%s is invited but has not joined: %s. Nothing to change here: they join when that is settled.", email, reason))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *userResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state userResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	member, invitation, err := r.find(ctx, &state)
	switch {
	case err != nil:
		resp.Diagnostics.AddError("Error Reading User", fmt.Sprintf("Could not read user %s: %s", state.Email.ValueString(), err))
		return
	case member != nil:
		state.joined(member)
	case invitation != nil:
		reason := state.WaitingReason
		state.invited(invitation)
		state.WaitingReason = reason // the API gives it once
	default:
		if state.Status.ValueString() == userInvited {
			resp.Diagnostics.AddWarning("Invitation Closed",
				fmt.Sprintf("The invitation of %s ran out, was declined or was revoked: the next apply sends a new one.", state.Email.ValueString()))
		}
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update has nothing to send: every argument replaces the resource.
func (r *userResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var state userResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *userResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state userResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Looked up again: an invited user may have joined since the last refresh.
	member, invitation, err := r.find(ctx, &state)
	if err == nil {
		switch {
		case member != nil:
			err = r.client.RemoveOrganizationMember(ctx, state.OrganizationID.ValueString(), member.User.ID)
		case invitation != nil:
			err = r.client.RemoveOrganizationMember(ctx, state.OrganizationID.ValueString(), invitation.ID)
		}
	}
	if err != nil {
		resp.Diagnostics.AddError("Error Removing User", fmt.Sprintf("Could not remove %s: %s", state.Email.ValueString(), err))
	}
}

func (r *userResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importPair(ctx, attrOrganizationID, attrEmail, req, resp)
}

// find returns the user's membership or, failing that, their open invitation.
func (r *userResource) find(ctx context.Context, m *userResourceModel) (*client.Member, *client.Invitation, error) {
	organizationID, email := m.OrganizationID.ValueString(), m.Email.ValueString()
	member, err := r.client.FindOrganizationMember(ctx, organizationID, m.UserID.ValueString(), email)
	if member != nil || err != nil {
		return member, nil, err
	}
	invitation, err := r.client.FindOpenInvitation(ctx, organizationID, email)
	return nil, invitation, err
}

func (m *userResourceModel) invited(invitation *client.Invitation) {
	m.Status = types.StringValue(userInvited)
	m.Role = types.StringValue(invitation.Role)
	m.WaitingReason = nullableStr(invitation.WaitingReason)
	m.UserID = types.StringNull()
}

func (m *userResourceModel) joined(member *client.Member) {
	m.Status = types.StringValue(userMember)
	m.Role = types.StringValue(member.Role)
	m.WaitingReason = types.StringNull()
	m.UserID = types.StringValue(member.User.ID)
}
