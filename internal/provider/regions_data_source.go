package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

var (
	_ datasource.DataSource              = &regionsDataSource{}
	_ datasource.DataSourceWithConfigure = &regionsDataSource{}
)

// NewRegionsDataSource creates the popsink_regions data source.
func NewRegionsDataSource() datasource.DataSource { return &regionsDataSource{} }

type regionsDataSource struct{ client *client.ControlPlane }

type regionsDataSourceModel struct {
	Regions []regionModel `tfsdk:"regions"`
}

type regionModel struct {
	Code     types.String `tfsdk:"code"`
	Name     types.String `tfsdk:"name"`
	Location types.String `tfsdk:"location"`
	Cloud    types.String `tfsdk:"cloud"`
	Country  types.String `tfsdk:"country"`
	Active   types.Bool   `tfsdk:"active"`
}

func (d *regionsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_regions"
}

func (d *regionsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Lists the regions Popsink hosts deployments in, from the control plane.",
		Attributes: map[string]schema.Attribute{
			"regions": schema.ListNestedAttribute{
				Description: "The SaaS regions, closed ones included.",
				Computed:    true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"code":     schema.StringAttribute{Description: "The region's code, for example `EU_PARIS`.", Computed: true},
						"name":     schema.StringAttribute{Description: "The region's display name.", Computed: true},
						"location": schema.StringAttribute{Description: "Where the region is.", Computed: true},
						"cloud":    schema.StringAttribute{Description: "The cloud provider the region runs on; empty when not published.", Computed: true},
						"country":  schema.StringAttribute{Description: "The region's ISO 3166-1 alpha-2 country code; empty when not published.", Computed: true},
						"active":   schema.BoolAttribute{Description: "Whether the region takes new deployments.", Computed: true},
					},
				},
			},
		},
	}
}

func (d *regionsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = controlPlaneClient(req.ProviderData, &resp.Diagnostics)
}

func (d *regionsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	regions, err := d.client.ListRegions(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Regions", "Could not list the regions: "+err.Error())
		return
	}

	state := regionsDataSourceModel{Regions: make([]regionModel, 0, len(regions))}
	for _, r := range regions {
		state.Regions = append(state.Regions, regionModel{
			Code:     types.StringValue(r.Code),
			Name:     types.StringValue(r.Name),
			Location: types.StringValue(r.Location),
			Cloud:    types.StringValue(r.Cloud),
			Country:  types.StringValue(r.Flag),
			Active:   types.BoolValue(r.IsActive),
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
