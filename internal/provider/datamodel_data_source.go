package provider

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

// ---------------------------------------------------------------------------
// popsink_datamodel
// ---------------------------------------------------------------------------

var (
	_ datasource.DataSource              = &datamodelDataSource{}
	_ datasource.DataSourceWithConfigure = &datamodelDataSource{}
)

// NewDatamodelDataSource creates the popsink_datamodel data source.
func NewDatamodelDataSource() datasource.DataSource { return &datamodelDataSource{} }

type datamodelDataSource struct{ client *client.Client }

type datamodelDataSourceModel struct {
	SourceConnectorID  types.String `tfsdk:"source_connector_id"`
	Table              types.String `tfsdk:"table"`
	Schema             types.String `tfsdk:"schema"`
	ID                 types.String `tfsdk:"id"`
	Name               types.String `tfsdk:"name"`
	Label              types.String `tfsdk:"label"`
	SourceTopic        types.String `tfsdk:"source_topic"`
	DefaultTargetTable types.String `tfsdk:"default_target_table"`
}

func (d *datamodelDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_datamodel"
}

func (d *datamodelDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Look up the datamodel a source connector derived for one of its tables (or MongoDB " +
			"collections). Datamodels have no create endpoint: the data-plane creates one per table the " +
			"source captures, when the source is created or a table is added to it. Use this data source " +
			"to give a `popsink_subscription` its `datamodel_id`.",
		Attributes: map[string]schema.Attribute{
			"source_connector_id": schema.StringAttribute{
				Description: "The ID of the source connector that captures the table.",
				Required:    true,
			},
			"table": schema.StringAttribute{
				Description: "The source table (or MongoDB collection), spelled as in the source's whitelist, " +
					"without its schema or library: `ORDERS` for `MYLIB.ORDERS`. Matched exactly, then " +
					"case-insensitively when that is unambiguous.",
				Required: true,
			},
			"schema": schema.StringAttribute{
				Description: "The schema or library the table belongs to (`MYLIB` for `MYLIB.ORDERS`). Only " +
					"needed when the source captures tables of the same name in two schemas. Left unset, it is " +
					"read back from the datamodel; null for a source with no schemas, such as MongoDB.",
				Optional: true,
				Computed: true,
			},
			"id": schema.StringAttribute{
				Description: "The datamodel ID.",
				Computed:    true,
			},
			"name": schema.StringAttribute{
				Description: "The datamodel name.",
				Computed:    true,
			},
			"label": schema.StringAttribute{
				Description: "What the Popsink UI calls the datamodel.",
				Computed:    true,
			},
			"source_topic": schema.StringAttribute{
				Description: "The Kafka topic the source publishes the table on.",
				Computed:    true,
			},
			"default_target_table": schema.StringAttribute{
				Description: "The destination name a subscription takes when it sets no `target_table_name`.",
				Computed:    true,
			},
		},
	}
}

func (d *datamodelDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = configureDataSourceClient(req, resp)
}

func (d *datamodelDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg datamodelDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}

	sourceID := cfg.SourceConnectorID.ValueString()
	envID, err := d.sourceEnv(ctx, sourceID)
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Datamodel", err.Error())
		return
	}

	datamodels, err := d.client.ListDataModels(ctx, envID, sourceID)
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Datamodel", fmt.Sprintf("Could not list the datamodels of source connector %s: %s", sourceID, err))
		return
	}

	schemaName := ""
	if !cfg.Schema.IsNull() && !cfg.Schema.IsUnknown() {
		schemaName = cfg.Schema.ValueString()
	}
	dm, err := matchDatamodel(datamodels, cfg.Table.ValueString(), schemaName)
	if err != nil {
		resp.Diagnostics.AddError("Datamodel Not Found", fmt.Sprintf("Source connector %s: %s", sourceID, err))
		return
	}

	cfg.ID = types.StringValue(dm.ID)
	cfg.Name = types.StringValue(dm.Name)
	cfg.Label = types.StringValue(dm.Label)
	cfg.Schema = nullableStr(dm.SourceSchema)
	cfg.SourceTopic = nullableStr(dm.SourceTopic)
	cfg.DefaultTargetTable = nullableStr(dm.DefaultTargetTable)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}

// sourceEnv returns the environment of a source connector, through its team:
// the datamodel listing is scoped to one environment.
func (d *datamodelDataSource) sourceEnv(ctx context.Context, sourceID string) (string, error) {
	conn, err := d.client.GetConnector(ctx, sourceID)
	if err != nil {
		return "", fmt.Errorf("could not read source connector %s: %w", sourceID, err)
	}
	if conn == nil {
		return "", fmt.Errorf("source connector %s does not exist", sourceID)
	}
	team, err := d.client.GetTeam(ctx, conn.TeamID)
	if err != nil {
		return "", fmt.Errorf("could not read team %s of source connector %s: %w", conn.TeamID, sourceID, err)
	}
	if team == nil || team.EnvID == nil || *team.EnvID == "" {
		return "", fmt.Errorf("team %s of source connector %s belongs to no environment", conn.TeamID, sourceID)
	}
	return *team.EnvID, nil
}

// matchDatamodel picks the datamodel of table (in schema, when given) among a
// source's datamodels: an exact match first, then a case-insensitive one. More
// than one candidate is an error naming their schemas; none is an error naming
// the tables the source does capture.
func matchDatamodel(datamodels []client.DataModelSummary, table, schemaName string) (*client.DataModelSummary, error) {
	for _, fold := range []bool{false, true} {
		eq := func(a, b string) bool {
			if fold {
				return strings.EqualFold(a, b)
			}
			return a == b
		}
		var found []*client.DataModelSummary
		for i := range datamodels {
			dm := &datamodels[i]
			if dm.SourceTable == nil || !eq(*dm.SourceTable, table) {
				continue
			}
			if schemaName != "" && (dm.SourceSchema == nil || !eq(*dm.SourceSchema, schemaName)) {
				continue
			}
			found = append(found, dm)
		}
		switch {
		case len(found) == 1:
			return found[0], nil
		case len(found) > 1:
			schemas := make([]string, 0, len(found))
			for _, dm := range found {
				schemas = append(schemas, deref(dm.SourceSchema))
			}
			sort.Strings(schemas)
			return nil, fmt.Errorf("table %q is captured in more than one schema (%s): set schema", table, strings.Join(schemas, ", "))
		}
	}

	captured := make([]string, 0, len(datamodels))
	for _, dm := range datamodels {
		if dm.SourceTable == nil {
			continue
		}
		name := *dm.SourceTable
		if dm.SourceSchema != nil && *dm.SourceSchema != "" {
			name = *dm.SourceSchema + "." + name
		}
		captured = append(captured, name)
	}
	sort.Strings(captured)
	want := table
	if schemaName != "" {
		want = schemaName + "." + table
	}
	if len(captured) == 0 {
		return nil, fmt.Errorf("no datamodel for %q: the source captures no table yet (add it to the source's whitelist)", want)
	}
	return nil, fmt.Errorf("no datamodel for %q; the source captures: %s", want, strings.Join(captured, ", "))
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
