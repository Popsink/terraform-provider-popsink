package provider

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

var (
	_ resource.Resource                = &environmentResource{}
	_ resource.ResourceWithConfigure   = &environmentResource{}
	_ resource.ResourceWithImportState = &environmentResource{}
	_ resource.ResourceWithModifyPlan  = &environmentResource{}
)

// environmentNamePattern is the control plane's rule.
var environmentNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// NewEnvironmentResource creates a new environment resource.
func NewEnvironmentResource() resource.Resource { return &environmentResource{} }

type environmentResource struct{ client *client.ControlPlane }

type environmentResourceModel struct {
	ID                 types.String `tfsdk:"id"`
	DeploymentID       types.String `tfsdk:"deployment_id"`
	Name               types.String `tfsdk:"name"`
	DeletionProtection types.Bool   `tfsdk:"deletion_protection"`
}

func (r *environmentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_environment"
}

func (r *environmentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages an environment of a Popsink deployment on the control plane. The data-plane mirrors it, under " +
			"the same id, the next time it fetches its configuration. Requires an organization API key created with the " +
			"organization role `admin`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The environment ID, the same on the data-plane.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			attrDeploymentID: schema.StringAttribute{
				Description:   "The ID of the deployment the environment belongs to. Changing it replaces the environment.",
				Required:      true,
				Validators:    []validator.String{stringvalidator.RegexMatches(uuidPattern, "must be a UUID")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Description: "The environment name, unique in the deployment: 3 to 100 letters, digits, hyphens and underscores.",
				Required:    true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(3, 100),
					stringvalidator.RegexMatches(environmentNamePattern, "must hold only letters, digits, hyphens and underscores"),
				},
			},
			attrDeletionProtection: schema.BoolAttribute{
				Description: "Refuse to destroy the environment while true, the default: the data-plane deletes everything it holds " +
					"with it. Set it to `false` and apply before a destroy.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(true),
			},
		},
	}
}

func (r *environmentResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = controlPlaneClient(req.ProviderData, &resp.Diagnostics)
}

// ModifyPlan refuses a protected destroy before anything is applied.
func (r *environmentResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if !req.Plan.Raw.IsNull() {
		return
	}
	var state environmentResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if !resp.Diagnostics.HasError() && state.DeletionProtection.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root(attrDeletionProtection), "Environment Protected", state.protectedDetail())
	}
}

func (r *environmentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan environmentResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	environment, err := r.client.CreateEnvironment(ctx, plan.DeploymentID.ValueString(), plan.Name.ValueString())
	if err != nil {
		detail := fmt.Sprintf("Could not create the environment: %s", err)
		if isStatus(err, http.StatusConflict) {
			detail += fmt.Sprintf("\n\nTo manage an environment that exists, such as the \"prod\" every deployment starts with, "+
				"import it as %q.", plan.DeploymentID.ValueString()+"/"+plan.Name.ValueString())
		}
		resp.Diagnostics.AddError("Error Creating Environment", detail)
		return
	}
	plan.ID = types.StringValue(environment.ID)
	tflog.Info(ctx, "Created control-plane environment", map[string]any{"id": environment.ID})
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *environmentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state environmentResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	environment, err := r.client.GetEnvironment(ctx, id)
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Environment", fmt.Sprintf("Could not read environment %s: %s", id, err))
		return
	}
	if environment == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	if !strings.EqualFold(state.DeploymentID.ValueString(), environment.DeploymentID) {
		state.DeploymentID = types.StringValue(environment.DeploymentID)
	}
	state.Name = types.StringValue(environment.Name)
	if state.DeletionProtection.IsNull() { // just imported
		state.DeletionProtection = types.BoolValue(true)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *environmentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state environmentResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Name.Equal(state.Name) {
		if _, err := r.client.RenameEnvironment(ctx, state.ID.ValueString(), plan.Name.ValueString()); err != nil {
			resp.Diagnostics.AddError("Error Updating Environment",
				fmt.Sprintf("Could not rename environment %s: %s", state.ID.ValueString(), err))
			return
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *environmentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state environmentResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Again, for a replacement: its plan is not a destroy.
	if state.DeletionProtection.ValueBool() {
		resp.Diagnostics.AddError("Environment Protected", state.protectedDetail())
		return
	}
	if err := r.client.DeleteEnvironment(ctx, state.ID.ValueString()); err != nil {
		resp.Diagnostics.AddError("Error Deleting Environment",
			fmt.Sprintf("Could not delete environment %s: %s", state.ID.ValueString(), err))
	}
}

// ImportState takes the environment's id, or "<deployment id>/<name>".
func (r *environmentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := req.ID
	if deploymentID, name, found := strings.Cut(req.ID, "/"); found && uuidPattern.MatchString(deploymentID) {
		environment, err := findEnvironment(ctx, r.client, deploymentID, name)
		if err != nil {
			resp.Diagnostics.AddError("Error Importing Environment", err.Error())
			return
		}
		id = environment.ID
	}
	if !uuidPattern.MatchString(id) {
		resp.Diagnostics.AddError("Invalid Import ID",
			fmt.Sprintf("Expected an environment id (a UUID) or \"<deployment_id>/<name>\", got %q.", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

func (m *environmentResourceModel) protectedDetail() string {
	return protectedDetail("Environment", m.Name.ValueString(), m.ID.ValueString())
}

// findEnvironment looks an environment up by its name, unique in a deployment.
func findEnvironment(ctx context.Context, c *client.ControlPlane, deploymentID, name string) (*client.Environment, error) {
	environments, err := c.ListEnvironments(ctx, deploymentID)
	if err != nil {
		return nil, fmt.Errorf("could not list the environments of deployment %s: %w", deploymentID, err)
	}
	names := make([]string, 0, len(environments))
	for i := range environments {
		if environments[i].Name == name {
			return &environments[i], nil
		}
		names = append(names, environments[i].Name)
	}
	return nil, fmt.Errorf("deployment %s has no environment named %q, only: %s", deploymentID, name, strings.Join(names, ", "))
}
