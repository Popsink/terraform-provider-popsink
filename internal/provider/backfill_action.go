package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

var (
	_ action.Action              = &backfillAction{}
	_ action.ActionWithConfigure = &backfillAction{}
)

// NewBackfillAction creates a new backfill action.
func NewBackfillAction() action.Action {
	return &backfillAction{}
}

type backfillAction struct {
	client *client.Client
}

type backfillActionModel struct {
	SubscriptionID    types.String `tfsdk:"subscription_id"`
	DatamodelID       types.String `tfsdk:"datamodel_id"`
	TargetConnectorID types.String `tfsdk:"target_connector_id"`
	Mode              types.String `tfsdk:"mode"`
	Timeout           types.String `tfsdk:"timeout"`
}

func (a *backfillAction) Metadata(ctx context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_backfill"
}

func (a *backfillAction) Schema(ctx context.Context, req action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Loads the rows a source table already holds into its destination, and waits for the end of " +
			"the load. Needs Terraform 1.14 or later; use the `popsink_backfill_run` resource with an older " +
			"Terraform or with OpenTofu.",
		Attributes: map[string]schema.Attribute{
			attrSubscriptionID: schema.StringAttribute{
				Description: backfillSubscriptionDescription,
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.ExactlyOneOf(path.MatchRoot(attrSubscriptionID), path.MatchRoot(attrDatamodelID)),
				},
			},
			attrDatamodelID: schema.StringAttribute{
				Description: backfillDatamodelDescription,
				Optional:    true,
			},
			attrTargetConnectorID: schema.StringAttribute{
				Description: backfillTargetDescription,
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.AlsoRequires(path.MatchRoot(attrDatamodelID)),
				},
			},
			"mode": schema.StringAttribute{
				Description: backfillModeDescription,
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.OneOf(backfillModeAppend, backfillModeTruncate),
				},
			},
			attrTimeout: schema.StringAttribute{
				Description: backfillTimeoutDescription,
				Optional:    true,
				Validators:  []validator.String{backfillTimeoutValidator{}},
			},
		},
	}
}

func (a *backfillAction) Configure(ctx context.Context, req action.ConfigureRequest, resp *action.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Action Configure Type",
			fmt.Sprintf("Expected *client.Client, got: %T.", req.ProviderData),
		)
		return
	}

	a.client = c
}

func (a *backfillAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var config backfillActionModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	backfill, err := newBackfillRequest(config.SubscriptionID, config.DatamodelID, config.TargetConnectorID, config.Mode, config.Timeout)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root(attrTimeout), "Invalid timeout", err.Error())
		return
	}

	report := func(message string) { resp.SendProgress(action.InvokeProgressEvent{Message: message}) }
	runner := &backfillRunner{client: a.client, progress: report}
	result, diags := runner.run(ctx, backfill)
	resp.Diagnostics.Append(diags...)
	if result == nil {
		return
	}
	if result.RowsWritten != nil {
		report(fmt.Sprintf("Backfill run %s finished: %d rows written", result.RunID, *result.RowsWritten))
	} else {
		report(fmt.Sprintf("Backfill run %s finished", result.RunID))
	}
}
