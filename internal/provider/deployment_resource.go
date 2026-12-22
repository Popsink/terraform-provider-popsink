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
	_ resource.Resource                = &deploymentResource{}
	_ resource.ResourceWithConfigure   = &deploymentResource{}
	_ resource.ResourceWithImportState = &deploymentResource{}
	_ resource.ResourceWithModifyPlan  = &deploymentResource{}
)

// deploymentTypeSelfHosted is the one deployment type the provider creates so far.
const deploymentTypeSelfHosted = "self_hosted"

var (
	// deploymentNamePattern is the control plane's rule, plus no space at either
	// end: it trims them, and the state would differ from the configuration.
	deploymentNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]([A-Za-z0-9 _-]*[A-Za-z0-9_-])?$`)
	// deploymentURLPattern refuses what the control plane would drop silently.
	deploymentURLPattern = regexp.MustCompile(`^(https://)?[^\s/:?#]+(:[0-9]+)?/?$`)
)

// NewDeploymentResource creates a new deployment resource.
func NewDeploymentResource() resource.Resource {
	return &deploymentResource{}
}

type deploymentResource struct {
	client *client.ControlPlane
}

type deploymentResourceModel struct {
	ID                 types.String `tfsdk:"id"`
	OrganizationID     types.String `tfsdk:"organization_id"`
	Name               types.String `tfsdk:"name"`
	Type               types.String `tfsdk:"type"`
	URL                types.String `tfsdk:"url"`
	DeletionProtection types.Bool   `tfsdk:"deletion_protection"`
	APIURL             types.String `tfsdk:"api_url"`
	DeploymentToken    types.String `tfsdk:"deployment_token"`
	Status             types.String `tfsdk:"status"`
}

func (r *deploymentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_deployment"
}

func (r *deploymentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Registers a self-hosted Popsink deployment (a data-plane you install) on the control plane, " +
			"and exports what its Helm chart needs. Requires an organization API key created with the " +
			"organization role `admin`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The deployment ID: the chart's `deploymentId`.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			attrOrganizationID: schema.StringAttribute{
				Description: "The ID of the organization the deployment belongs to, the API key's own. Changing it replaces the deployment.",
				Required:    true,
				Validators:  []validator.String{stringvalidator.RegexMatches(uuidPattern, "must be a UUID")},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"name": schema.StringAttribute{
				Description: "The deployment name, unique in the organization: 3 to 100 letters, digits, spaces, hyphens and underscores.",
				Required:    true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(3, 100),
					stringvalidator.RegexMatches(deploymentNamePattern,
						"must hold only letters, digits, spaces, hyphens and underscores, with no space at either end"),
				},
			},
			"type": schema.StringAttribute{
				Description: "The deployment type. Only `self_hosted` is available. Changing it replaces the deployment.",
				Required:    true,
				Validators:  []validator.String{stringvalidator.OneOf(deploymentTypeSelfHosted)},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"url": schema.StringAttribute{
				Description: "The address the data-plane is served on, such as `https://popsink.example.com`: https, and no path. " +
					"Once the data-plane reports in, its own `ingressUrl` decides, and a different value here is refused.",
				Required: true,
				Validators: []validator.String{
					stringvalidator.RegexMatches(deploymentURLPattern, "must be a hostname, with or without https://, and no path"),
				},
			},
			attrDeletionProtection: schema.BoolAttribute{
				Description: "Refuse to destroy the deployment while true, the default. Set it to `false` and apply before a destroy.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
			},
			"api_url": schema.StringAttribute{
				Description: "The data-plane's API, for the `base_url` of a provider block that manages what runs on it.",
				Computed:    true,
			},
			"deployment_token": schema.StringAttribute{
				Description: "The token that authenticates the data-plane to the control plane: the chart's `deploymentJwtToken`. " +
					"It does not expire, and the control plane gives it at creation only, so it is kept in the state. " +
					"Null on an imported deployment.",
				Computed:      true,
				Sensitive:     true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			attrStatus: schema.StringAttribute{
				Description: "The status when last read: `offline` until the data-plane reports in, then `live`.",
				Computed:    true,
			},
		},
	}
}

func (r *deploymentResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = controlPlaneClient(req.ProviderData, &resp.Diagnostics)
}

// ModifyPlan refuses a protected destroy before anything is applied, and plans
// api_url, which the configuration alone determines, so that a provider block
// can use it.
func (r *deploymentResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		var state deploymentResourceModel
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
		if !resp.Diagnostics.HasError() && state.DeletionProtection.ValueBool() {
			resp.Diagnostics.AddAttributeError(path.Root(attrDeletionProtection), "Deployment Protected", state.protectedDetail())
		}
		return
	}

	var url types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("url"), &url)...)
	if resp.Diagnostics.HasError() || url.IsUnknown() || url.IsNull() {
		return
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("api_url"), deploymentAPIURL(url.ValueString()))...)
}

func (r *deploymentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan deploymentResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	deployment, err := r.client.CreateDeployment(ctx, &client.DeploymentCreate{
		OrganizationID: plan.OrganizationID.ValueString(),
		Name:           plan.Name.ValueString(),
		Region:         client.SelfHostedRegion,
		URL:            plan.URL.ValueString(),
	})
	if err != nil {
		detail := fmt.Sprintf("Could not register the deployment: %s", err)
		if isStatus(err, http.StatusConflict) {
			detail += "\n\nA deployment being deleted keeps its name and URL until its countdown ends. " +
				"To manage an existing deployment, import it by its id."
		}
		resp.Diagnostics.AddError("Error Creating Deployment", detail)
		return
	}

	plan.ID = types.StringValue(deployment.ID)
	plan.DeploymentToken = nullableStr(deployment.JWTToken)
	plan.apply(deployment)
	tflog.Info(ctx, "Registered deployment", map[string]any{"id": deployment.ID})
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if deployment.JWTToken == nil || *deployment.JWTToken == "" {
		resp.Diagnostics.AddWarning("No Deployment Token",
			"The control plane registered the deployment without returning its token: read it in the console to install the chart.")
	}
}

func (r *deploymentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state deploymentResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	id := state.ID.ValueString()
	deployment, err := r.client.GetDeployment(ctx, id)
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Deployment", fmt.Sprintf("Could not read deployment %s: %s", id, err))
		return
	}
	if deployment == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	if deployment.Region != client.SelfHostedRegion {
		resp.Diagnostics.AddError("Unsupported Deployment",
			fmt.Sprintf("Deployment %s runs in the SaaS region %s; popsink_deployment only manages self-hosted ones.", id, deployment.Region))
		return
	}
	if deployment.DeletionScheduledAt != nil {
		resp.Diagnostics.AddWarning("Deployment Being Deleted",
			fmt.Sprintf("Deployment %s (%s) is scheduled for deletion on %s. It refuses changes until then; "+
				"cancel the deletion in the console to keep it.", deployment.Name, id, *deployment.DeletionScheduledAt))
	}

	state.apply(deployment)
	if state.DeletionProtection.IsNull() { // just imported
		state.DeletionProtection = types.BoolValue(true)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *deploymentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state deploymentResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	plan.Status = state.Status
	plan.DeploymentToken = state.DeploymentToken

	urlChanged := deploymentHost(plan.URL.ValueString()) != deploymentHost(state.URL.ValueString())
	// deletion_protection is the provider's own: alone, it asks nothing of the API,
	// which would refuse any write on a deployment being deleted.
	if urlChanged || !plan.Name.Equal(state.Name) {
		update := &client.DeploymentUpdate{Name: plan.Name.ValueString()}
		if urlChanged {
			update.URL = stringPtrOrNil(plan.URL)
		}
		deployment, err := r.client.UpdateDeployment(ctx, state.ID.ValueString(), update)
		if err != nil {
			resp.Diagnostics.AddError("Error Updating Deployment",
				fmt.Sprintf("Could not update deployment %s: %s", state.ID.ValueString(), err))
			return
		}
		plan.apply(deployment)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *deploymentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state deploymentResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Again, for a replacement: its plan is not a destroy.
	if state.DeletionProtection.ValueBool() {
		resp.Diagnostics.AddError("Deployment Protected", state.protectedDetail())
		return
	}
	id := state.ID.ValueString()
	if err := r.client.ScheduleDeploymentDeletion(ctx, id); err != nil {
		resp.Diagnostics.AddError("Error Deleting Deployment", fmt.Sprintf("Could not schedule the deletion of deployment %s: %s", id, err))
		return
	}
	tflog.Info(ctx, "Scheduled deployment deletion", map[string]any{"id": id})
}

func (r *deploymentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !uuidPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid Import ID", fmt.Sprintf("A deployment is imported by its id (a UUID), got %q.", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// apply refreshes the model from the API, all but the token, which only a
// creation returns. The url keeps its spelling when it names the same host.
func (m *deploymentResourceModel) apply(d *client.Deployment) {
	if !strings.EqualFold(m.OrganizationID.ValueString(), d.OrganizationID) {
		m.OrganizationID = types.StringValue(d.OrganizationID)
	}
	m.Name = types.StringValue(d.Name)
	m.Type = types.StringValue(deploymentTypeSelfHosted)
	if deploymentHost(m.URL.ValueString()) != d.URL {
		m.URL = types.StringValue("https://" + d.URL)
	}
	m.APIURL = types.StringValue(deploymentAPIURL(d.URL))
	m.Status = types.StringValue(d.Status)
}

// deploymentHost is what the control plane stores of a URL.
func deploymentHost(url string) string {
	host, _, _ := strings.Cut(strings.TrimPrefix(url, "https://"), "/")
	return host
}

func deploymentAPIURL(url string) string {
	return "https://" + deploymentHost(url) + "/api"
}

func (m *deploymentResourceModel) protectedDetail() string {
	return protectedDetail("Deployment", m.Name.ValueString(), m.ID.ValueString())
}

// protectedDetail says how to destroy an object that deletion_protection keeps.
func protectedDetail(kind, name, id string) string {
	return fmt.Sprintf("%s %s (%s) has deletion_protection = true. To destroy it, set deletion_protection = false, "+
		"apply, then destroy.", kind, name, id)
}
