package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

var (
	_ datasource.DataSource              = &environmentDataSource{}
	_ datasource.DataSourceWithConfigure = &environmentDataSource{}
)

// NewEnvironmentDataSource creates the popsink_environment data source.
func NewEnvironmentDataSource() datasource.DataSource { return &environmentDataSource{} }

type environmentDataSource struct{ client *client.ControlPlane }

type environmentDataSourceModel struct {
	ID           types.String `tfsdk:"id"`
	DeploymentID types.String `tfsdk:"deployment_id"`
	Name         types.String `tfsdk:"name"`
}

func (d *environmentDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_environment"
}

func (d *environmentDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Looks up an environment of a deployment by name on the control plane, such as the `prod` every deployment starts with.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Description: "The environment ID, the same on the data-plane.", Computed: true},
			attrDeploymentID: schema.StringAttribute{
				Description: "The ID of the deployment.",
				Required:    true,
				Validators:  []validator.String{stringvalidator.RegexMatches(uuidPattern, "must be a UUID")},
			},
			"name": schema.StringAttribute{Description: "The environment name.", Required: true},
		},
	}
}

func (d *environmentDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = controlPlaneClient(req.ProviderData, &resp.Diagnostics)
}

func (d *environmentDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data environmentDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	environment, err := findEnvironment(ctx, d.client, data.DeploymentID.ValueString(), data.Name.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Environment", err.Error())
		return
	}
	data.ID = types.StringValue(environment.ID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
