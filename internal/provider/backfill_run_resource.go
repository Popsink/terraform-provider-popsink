package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

var (
	_ resource.Resource              = &backfillRunResource{}
	_ resource.ResourceWithConfigure = &backfillRunResource{}
)

// NewBackfillRunResource creates a new backfill run resource.
func NewBackfillRunResource() resource.Resource {
	return &backfillRunResource{}
}

// backfillRunResource records in the state that a backfill ran for a trigger
// value. A backfill has nothing to converge: once it ended, reading, updating
// and destroying the resource never call the data-plane.
type backfillRunResource struct {
	client *client.Client
}

type backfillRunResourceModel struct {
	ID                types.String `tfsdk:"id"`
	Trigger           types.String `tfsdk:"trigger"`
	SubscriptionID    types.String `tfsdk:"subscription_id"`
	DatamodelID       types.String `tfsdk:"datamodel_id"`
	TargetConnectorID types.String `tfsdk:"target_connector_id"`
	Mode              types.String `tfsdk:"mode"`
	Timeout           types.String `tfsdk:"timeout"`
	RowsWritten       types.Int64  `tfsdk:"rows_written"`
}

func (r *backfillRunResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_backfill_run"
}

func (r *backfillRunResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "Loads the rows a source table already holds into its destination, once per value of " +
			"`trigger`, and waits for the end of the load. For Terraform before 1.14 and OpenTofu; with a later " +
			"Terraform, prefer the `popsink_backfill` action. Destroying it leaves the loaded rows in place.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "The ID of the data-plane's backfill run. Tables of one source loaded together share a run.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"trigger": schema.StringAttribute{
				Description:   "Any value, such as a date or a ticket number. Changing it starts a new backfill.",
				Required:      true,
				PlanModifiers: replace,
			},
			attrSubscriptionID: schema.StringAttribute{
				Description:   backfillSubscriptionDescription + " Changing it starts a new backfill.",
				Optional:      true,
				PlanModifiers: replace,
				Validators: []validator.String{
					stringvalidator.ExactlyOneOf(path.MatchRoot(attrSubscriptionID), path.MatchRoot(attrDatamodelID)),
				},
			},
			attrDatamodelID: schema.StringAttribute{
				Description:   backfillDatamodelDescription + " Changing it starts a new backfill.",
				Optional:      true,
				PlanModifiers: replace,
			},
			attrTargetConnectorID: schema.StringAttribute{
				Description:   backfillTargetDescription + " Changing it starts a new backfill.",
				Optional:      true,
				PlanModifiers: replace,
				Validators: []validator.String{
					stringvalidator.AlsoRequires(path.MatchRoot(attrDatamodelID)),
				},
			},
			"mode": schema.StringAttribute{
				Description: backfillModeDescription + " Changing it alone starts nothing: it applies to the next backfill.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(backfillModeAppend),
				Validators: []validator.String{
					stringvalidator.OneOf(backfillModeAppend, backfillModeTruncate),
				},
			},
			attrTimeout: schema.StringAttribute{
				Description: backfillTimeoutDescription,
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(defaultBackfillTimeout),
				Validators:  []validator.String{backfillTimeoutValidator{}},
			},
			"rows_written": schema.Int64Attribute{
				Description: "How many rows the backfill wrote; null when the data-plane did not measure it.",
				Computed:    true,
				PlanModifiers: []planmodifier.Int64{
					int64planmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func (r *backfillRunResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *client.Client, got: %T.", req.ProviderData),
		)
		return
	}

	r.client = c
}

// Create runs the backfill. A backfill that is refused, fails or outlasts the
// timeout leaves nothing in the state, so the next apply tries again; a load
// still waiting or running by then is joined, not queued twice.
func (r *backfillRunResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan backfillRunResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	backfill, err := newBackfillRequest(plan.SubscriptionID, plan.DatamodelID, plan.TargetConnectorID, plan.Mode, plan.Timeout)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root(attrTimeout), "Invalid timeout", err.Error())
		return
	}

	runner := &backfillRunner{client: r.client, progress: func(message string) { tflog.Info(ctx, message) }}
	result, diags := runner.run(ctx, backfill)
	resp.Diagnostics.Append(diags...)
	if result == nil {
		return
	}

	plan.ID = types.StringValue(result.RunID)
	plan.RowsWritten = types.Int64PointerValue(result.RowsWritten)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Read keeps the state: a finished run does not change, and the data-plane
// only lists the recent ones.
func (r *backfillRunResource) Read(context.Context, resource.ReadRequest, *resource.ReadResponse) {
}

// Update only records a new mode or timeout, for the next backfill.
func (r *backfillRunResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan backfillRunResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A figure that was not measured is null in the state, so the plan leaves it
	// unknown.
	if plan.RowsWritten.IsUnknown() {
		plan.RowsWritten = types.Int64Null()
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete only forgets the run: the loaded rows stay where they are.
func (r *backfillRunResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}
