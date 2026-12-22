package provider

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

var (
	_ resource.Resource                = &connectorResource{}
	_ resource.ResourceWithConfigure   = &connectorResource{}
	_ resource.ResourceWithImportState = &connectorResource{}

	_ resource.ResourceWithConfigValidators = &connectorResource{}
	_ resource.ResourceWithValidateConfig   = &connectorResource{}
	_ resource.ResourceWithModifyPlan       = &connectorResource{}
)

// connectorTypes lists every connector type accepted by the Popsink data-plane.
//
// This mirrors the data-plane ConnectorType enum
// (data-plane/back/domains/entities/connector_entity.py). It is maintained by
// hand: when the data-plane adds a type, add it here. To catch drift, run
// `make check-connector-types` against a live data-plane (see CONTRIBUTING.md,
// "Keeping connector_type in sync").
//
// It is not read from GET /connector-types/: that listing is the UI's curated
// catalogue and leaves out types the data-plane accepts. The long-term fix is
// generating the list from a versioned OpenAPI spec (data-plane#2530).
var connectorTypes = []string{
	// sources
	"KAFKA_SOURCE",
	"IBMI_SOURCE",
	"ORACLE_SOURCE",
	"POSTGRES_SOURCE",
	"MSSQL_SOURCE",
	"MSSQL_LOG_SOURCE",
	"MSSQL_CT_SOURCE",
	"MYSQL_SOURCE",
	"MARIADB_SOURCE",
	"DB2_SOURCE",
	"DB2_LOG_SOURCE",
	"MONGO_SOURCE",
	"POSTGRES_DLT_SOURCE",
	"MYSQL_DLT_SOURCE",
	"MSSQL_DLT_SOURCE",
	"ORACLE_DLT_SOURCE",
	"IBMI_DLT_SOURCE",
	"DB2_DLT_SOURCE",
	"FILESYSTEM_DLT_SOURCE",
	"DLT_SOURCE",
	"ZENDESK_SOURCE",
	"SHOPIFY_SOURCE",
	"PIPEDRIVE_SOURCE",
	"HUBSPOT_SOURCE",
	"GOOGLE_ADS_SOURCE",
	"FACEBOOK_ADS_SOURCE",
	"SHAREPOINT_SOURCE",
	"SALESFORCE_SOURCE",
	"POPSINK_SOURCE",
	"DATAGEN_SOURCE",
	"BIGQUERY_SOURCE",
	"SNOWFLAKE_SOURCE",
	// targets
	"ORACLE_TARGET",
	"KAFKA_TARGET",
	"ICEBERG_TARGET",
	"PARQUET_TARGET",
	"UNITY_CATALOG_TARGET",
	"SNOWFLAKE_TARGET",
	"POSTGRES_TARGET",
	"MSSQL_TARGET",
	"MARIADB_TARGET",
	"ELASTICSEARCH_TARGET",
	"BIGQUERY_TARGET",
	"WEBHOOK_TARGET",
	"HUBSPOT_TARGET",
}

func NewConnectorResource() resource.Resource {
	return &connectorResource{}
}

type connectorResource struct {
	client *client.Client
	// pollInterval overrides the status-poll cadence; zero uses the default.
	// Exposed for tests to avoid real-time waits.
	pollInterval time.Duration
}

type connectorResourceModel struct {
	ID                     types.String  `tfsdk:"id"`
	Name                   types.String  `tfsdk:"name"`
	ConnectorType          types.String  `tfsdk:"connector_type"`
	JsonConfiguration      types.String  `tfsdk:"json_configuration"`
	Configuration          types.Dynamic `tfsdk:"configuration"`
	SensitiveConfiguration types.Map     `tfsdk:"sensitive_configuration"`
	// SensitiveConfigurationWO is write-only: null in plan and state, read from
	// the request's configuration on create and update.
	SensitiveConfigurationWO        types.Map    `tfsdk:"sensitive_configuration_wo"`
	SensitiveConfigurationWOVersion types.Int64  `tfsdk:"sensitive_configuration_wo_version"`
	SecretRefs                      types.Map    `tfsdk:"secret_refs"`
	AutoAddTables                   types.Object `tfsdk:"auto_add_tables"`
	TeamID                          types.String `tfsdk:"team_id"`
	ItemsCount                      types.Int64  `tfsdk:"items_count"`
	Status                          types.String `tfsdk:"status"`
	DesiredState                    types.String `tfsdk:"desired_state"`
	StateTimeout                    types.String `tfsdk:"state_timeout"`
	ValidateCredentials             types.Bool   `tfsdk:"validate_credentials"`
}

const (
	connectorStateRunning = "running"
	connectorStateStopped = "stopped"

	// Worker status values reported by the data-plane.
	connectorStatusPaused = "paused"
	connectorStatusLive   = "live"
	connectorStatusError  = "error"

	// defaultConnectorStateTimeout bounds how long the provider waits for a
	// connector worker to converge to its desired state.
	defaultConnectorStateTimeout = 5 * time.Minute
	connectorStatePollInterval   = 5 * time.Second
)

func (r *connectorResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_connector"
}

func (r *connectorResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a Popsink connector (source or target).",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "The unique identifier of the connector.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Description: "The name of the connector.",
				Required:    true,
			},
			attrConnectorType: schema.StringAttribute{
				Description: "The type of connector. Must be one of the Popsink data-plane connector " +
					"types (sources and targets). See the resource documentation for the full list " +
					"and per-type configuration examples.",
				Required: true,
				Validators: []validator.String{
					stringvalidator.OneOf(connectorTypes...),
				},
			},
			attrConfiguration: schema.DynamicAttribute{
				Description: "The connector configuration, as an object whose keys are the data-plane's " +
					"json_configuration fields for connector_type (e.g. { host = \"...\", schemas = [\"MYLIB\"] }). " +
					"Not sensitive, so the plan shows which field changes: put passwords and keys in " +
					"sensitive_configuration, sensitive_configuration_wo or secret_refs. " +
					"Exactly one of configuration and json_configuration must be set.",
				Optional: true,
			},
			attrSensitiveConfiguration: schema.MapAttribute{
				Description: "Secret configuration fields (passwords, client secrets, access keys), merged " +
					"into configuration at its top level before the connector is sent to the data-plane. " +
					"Marked sensitive, so values are redacted from plan output and logs; they are still " +
					"persisted in Terraform state. A key may not also be set in configuration.",
				ElementType: types.StringType,
				Optional:    true,
				Sensitive:   true,
			},
			attrSensitiveConfigurationWO: schema.MapAttribute{
				Description: "Write-only secret configuration fields, merged into configuration at its top " +
					"level like sensitive_configuration, but never stored in the plan or the state. Requires " +
					"Terraform 1.11 or later. Terraform cannot see a change to a write-only value: bump " +
					"sensitive_configuration_wo_version to send new values (rotation). A key may not also be " +
					"set in configuration, sensitive_configuration or secret_refs.",
				ElementType: types.StringType,
				Optional:    true,
				Sensitive:   true,
				WriteOnly:   true,
			},
			attrSensitiveConfigurationVersion: schema.Int64Attribute{
				Description: "Version of sensitive_configuration_wo. Change it (e.g. increment it) to send " +
					"the current sensitive_configuration_wo values to the data-plane; required with " +
					"sensitive_configuration_wo.",
				Optional: true,
			},
			attrSecretRefs: schema.MapNestedAttribute{
				Description: "Secret configuration fields read from Kubernetes Secrets in the connector " +
					"worker's namespace, keyed by configuration field (e.g. password). Each is sent to the " +
					"data-plane as a valueFrom reference: the secret value never goes through Terraform or " +
					"the Popsink API, the kubelet resolves it on the worker pod. The data-plane checks that " +
					"the secret and the key exist when the connector is saved. A key may not also be set in " +
					"configuration, sensitive_configuration or sensitive_configuration_wo.",
				Optional: true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"name": schema.StringAttribute{
							Description: "Name of the Kubernetes Secret.",
							Required:    true,
							Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
						},
						"key": schema.StringAttribute{
							Description: "Key inside the Secret whose value is the field's value.",
							Required:    true,
							Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
						},
					},
				},
			},
			attrJSONConfiguration: schema.StringAttribute{
				Description: "Deprecated: use configuration and sensitive_configuration. The connector " +
					"configuration as a JSON string, marked sensitive as a whole.",
				DeprecationMessage: "Use configuration (and sensitive_configuration for secrets) instead: the plan " +
					"then shows which configuration field changes.",
				Optional:  true,
				Sensitive: true,
			},
			configAutoAddTables: autoAddTablesAttribute(),
			attrTeamID: schema.StringAttribute{
				Description: "The ID of the team that owns this connector.",
				Required:    true,
			},
			"items_count": schema.Int64Attribute{
				Description: "The number of items associated with this connector.",
				Computed:    true,
				PlanModifiers: []planmodifier.Int64{
					int64planmodifier.UseStateForUnknown(),
				},
			},
			"status": schema.StringAttribute{
				Description: "The current status of the connector.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			attrDesiredState: schema.StringAttribute{
				Description: "Desired lifecycle state of the connector worker: \"running\" or \"stopped\". " +
					"When set, the provider starts/stops the worker and waits for the status to converge. " +
					"Omit to leave the worker in whatever state the API defaults to. Applicable to " +
					"connector types with a controllable worker (e.g. Kafka sources configured for retention).",
				Optional: true,
				Computed: true,
				Validators: []validator.String{
					stringvalidator.OneOf(connectorStateRunning, connectorStateStopped),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"state_timeout": schema.StringAttribute{
				Description: "Maximum time to wait for the connector worker to reach desired_state, as a Go " +
					"duration (e.g. \"5m\", \"90s\"). Defaults to \"5m\".",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"validate_credentials": schema.BoolAttribute{
				Description: "When true, the provider validates the connector's credentials against the " +
					"data-plane's per-type check-credentials endpoint before creating the connector (and " +
					"before updating when the configuration changes), failing the apply on invalid " +
					"credentials. Defaults to false because validation requires the data-plane to reach the " +
					"source/target system at apply time, which is not always possible from CI.",
				Optional: true,
			},
		},
	}
}

func (r *connectorResource) ConfigValidators(ctx context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{
		resourcevalidator.ExactlyOneOf(
			path.MatchRoot(attrConfiguration),
			path.MatchRoot(attrJSONConfiguration),
		),
		resourcevalidator.Conflicting(
			path.MatchRoot(attrSensitiveConfiguration),
			path.MatchRoot(attrJSONConfiguration),
		),
		resourcevalidator.Conflicting(
			path.MatchRoot(attrSensitiveConfigurationWO),
			path.MatchRoot(attrJSONConfiguration),
		),
		resourcevalidator.Conflicting(
			path.MatchRoot(attrSecretRefs),
			path.MatchRoot(attrJSONConfiguration),
		),
		resourcevalidator.Conflicting(
			path.MatchRoot(configAutoAddTables),
			path.MatchRoot(attrJSONConfiguration),
		),
		resourcevalidator.RequiredTogether(
			path.MatchRoot(attrSensitiveConfigurationWO),
			path.MatchRoot(attrSensitiveConfigurationVersion),
		),
	}
}

// ModifyPlan checks the configuration against its connector type's schema, then
// marks status and items_count unknown when the connector is updated. Both are
// read back from the data-plane after the update, and a start or stop moves
// status (paused to live or error), so planning the prior value, as
// UseStateForUnknown does, makes Terraform refuse the apply's result as
// inconsistent. On create and when nothing changes these two are left alone.
func (r *connectorResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.Plan.Raw.Equal(req.State.Raw) {
		return
	}
	r.validateAgainstSchema(ctx, req, &resp.Diagnostics)
	if req.State.Raw.IsNull() {
		return
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("status"), types.StringUnknown())...)
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("items_count"), types.Int64Unknown())...)
}

func (r *connectorResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *connectorResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan connectorResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(readWriteOnly(ctx, req.Config, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	jsonConfig, diags := connectorConfiguration(ctx, &plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Checked again by applyDesiredState, but by then the connector exists.
	if _, err := resolveStateTimeout(plan.StateTimeout); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("state_timeout"), "Invalid state_timeout",
			fmt.Sprintf("Could not parse state_timeout as a Go duration: %s", err))
		return
	}

	if plan.ValidateCredentials.ValueBool() {
		r.validateCredentials(ctx, &plan, jsonConfig, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	createReq := &client.ConnectorCreate{
		Name:              plan.Name.ValueString(),
		ConnectorType:     plan.ConnectorType.ValueString(),
		JsonConfiguration: jsonConfig,
		TeamID:            plan.TeamID.ValueString(),
	}

	connector, err := r.client.CreateConnector(ctx, createReq)
	if err != nil {
		addAPIErrorDiagnostics(&resp.Diagnostics, "Error Creating Connector", "Could not create connector", err, &plan, connectorBody)
		return
	}

	// The configuration attributes keep the planned value: the data-plane
	// redacts secrets and adds its own keys on read. What it answers is kept as
	// the baseline Read finds drift against.
	r.mapToState(&plan, connector)
	if resp.Private != nil {
		resp.Diagnostics.Append(newConnectorBaseline(connector, sortedKeys(plan.SensitiveConfigurationWO.Elements())).save(ctx, resp.Private)...)
	}

	tflog.Info(ctx, "Created connector", map[string]any{"id": connector.ID})

	// On failure the connector exists all the same: keep it in state (tainted)
	// rather than orphan it.
	r.applyDesiredState(ctx, &plan, connector.ID, resp.Diagnostics.AddError, resp.Diagnostics.AddWarning)
	plan.SensitiveConfigurationWO = types.MapNull(types.StringType)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *connectorResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state connectorResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	connector, err := r.client.GetConnector(ctx, state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Connector", fmt.Sprintf("Could not read connector %s: %s", state.ID.ValueString(), err))
		return
	}

	if connector == nil {
		resp.State.RemoveResource(ctx)
		return
	}

	imported := state.ConnectorType.IsNull() // an import only sets the id
	r.mapToState(&state, connector)

	// The configuration attributes keep their state value, except for the fields
	// changed on the data-plane since the last write or refresh.
	if req.Private != nil && resp.Private != nil {
		baseline, diags := loadConnectorBaseline(ctx, req.Private)
		resp.Diagnostics.Append(diags...)
		var writeOnlyKeys []string
		switch {
		case baseline != nil:
			writeOnlyKeys = baseline.WriteOnlyKeys
			resp.Diagnostics.Append(refreshConfiguration(ctx, &state, connector, baseline)...)
		case imported:
			resp.Diagnostics.Append(importConfiguration(ctx, &state, connector)...)
		}
		if resp.Diagnostics.HasError() {
			return
		}
		resp.Diagnostics.Append(newConnectorBaseline(connector, writeOnlyKeys).save(ctx, resp.Private)...)
	}

	// desired_state reflects the observed worker state so out-of-band drift is
	// detected on the next plan.
	state.DesiredState = types.StringValue(deriveDesiredState(connector.Status))
	state.StateTimeout = normalizeStateTimeout(state.StateTimeout)

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *connectorResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan connectorResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(readWriteOnly(ctx, req.Config, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var state connectorResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	updateReq := &client.ConnectorUpdate{}

	if !plan.Name.Equal(state.Name) {
		name := plan.Name.ValueString()
		updateReq.Name = &name
	}

	if !plan.ConnectorType.Equal(state.ConnectorType) {
		ct := plan.ConnectorType.ValueString()
		updateReq.ConnectorType = &ct
	}

	if configurationChanged(&plan, &state) {
		jsonConfig, diags := connectorConfiguration(ctx, &plan)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		addAutoAddTablesRemovals(ctx, jsonConfig, &state)
		if plan.ValidateCredentials.ValueBool() {
			r.validateCredentials(ctx, &plan, jsonConfig, &resp.Diagnostics)
			if resp.Diagnostics.HasError() {
				return
			}
		}
		updateReq.JsonConfiguration = &jsonConfig
	}

	if !plan.TeamID.Equal(state.TeamID) {
		teamID := plan.TeamID.ValueString()
		updateReq.TeamID = &teamID
	}

	connector, err := r.client.UpdateConnector(ctx, state.ID.ValueString(), updateReq)
	if err != nil {
		addAPIErrorDiagnostics(&resp.Diagnostics, "Error Updating Connector",
			fmt.Sprintf("Could not update connector %s", state.ID.ValueString()), err, &plan, connectorBody)
		return
	}

	r.mapToState(&plan, connector)
	// Only a write of the configuration moves the baseline: after any other
	// update, a change made meanwhile on the data-plane must still show.
	if updateReq.JsonConfiguration != nil && resp.Private != nil {
		resp.Diagnostics.Append(newConnectorBaseline(connector, sortedKeys(plan.SensitiveConfigurationWO.Elements())).save(ctx, resp.Private)...)
	}

	if !r.applyDesiredState(ctx, &plan, connector.ID, resp.Diagnostics.AddError, resp.Diagnostics.AddWarning) {
		return
	}

	tflog.Info(ctx, "Updated connector", map[string]any{"id": connector.ID})
	plan.SensitiveConfigurationWO = types.MapNull(types.StringType)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *connectorResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state connectorResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.DeleteConnector(ctx, state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error Deleting Connector", fmt.Sprintf("Could not delete connector %s: %s", state.ID.ValueString(), err))
		return
	}

	tflog.Info(ctx, "Deleted connector", map[string]any{"id": state.ID.ValueString()})
}

func (r *connectorResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, ok := importID(ctx, r.client, "connector", req.ID, connectorIDsByName(r.client), &resp.Diagnostics)
	if !ok {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

// readWriteOnly copies sensitive_configuration_wo from the request's
// configuration into model: Terraform leaves write-only values out of the plan,
// so the configuration is the only place they can be read. The caller must set
// it back to null before saving the state (the framework nulls it too).
func readWriteOnly(ctx context.Context, config tfsdk.Config, model *connectorResourceModel) diag.Diagnostics {
	model.SensitiveConfigurationWO = types.MapNull(types.StringType)
	if config.Raw.IsNull() {
		return nil
	}
	return config.GetAttribute(ctx, path.Root(attrSensitiveConfigurationWO), &model.SensitiveConfigurationWO)
}

// mapToState maps a ConnectorRead to the terraform state model.
// Note: the configuration attributes are NOT set here — callers keep the planned
// or stored value, since the data-plane redacts secrets on read; Read then
// writes the fields that drifted (refreshConfiguration).
// desired_state/state_timeout are handled by the caller (applyDesiredState / Read).
func (r *connectorResource) mapToState(model *connectorResourceModel, connector *client.ConnectorRead) {
	model.ID = types.StringValue(connector.ID)
	model.Name = types.StringValue(connector.Name)
	model.ConnectorType = types.StringValue(connector.ConnectorType)
	model.TeamID = types.StringValue(connector.TeamID)
	model.ItemsCount = types.Int64Value(int64(connector.ItemsCount))
	model.Status = types.StringValue(connector.Status)
}

// applyDesiredState reconciles the connector worker to model.DesiredState (when
// set) and normalizes state_timeout on the model. It reports failures through
// the supplied diagnostic callbacks and returns false when the caller should
// abort (leaving diagnostics populated).
func (r *connectorResource) applyDesiredState(
	ctx context.Context,
	model *connectorResourceModel,
	connectorID string,
	addError func(string, string),
	addWarning func(string, string),
) bool {
	timeout, err := resolveStateTimeout(model.StateTimeout)
	if err != nil {
		addError("Invalid state_timeout", fmt.Sprintf("Could not parse state_timeout as a Go duration: %s", err))
		return false
	}
	model.StateTimeout = normalizeStateTimeout(model.StateTimeout)

	if model.DesiredState.IsNull() || model.DesiredState.IsUnknown() {
		// No declarative intent: mirror the observed state so a value is stored.
		model.DesiredState = types.StringValue(deriveDesiredState(model.Status.ValueString()))
		return true
	}

	desired := model.DesiredState.ValueString()
	finalStatus, err := r.reconcileConnectorState(ctx, connectorID, desired, timeout)
	if err != nil {
		addError("Error Setting Connector State", fmt.Sprintf("Could not converge connector %s to %q: %s", connectorID, desired, err))
		return false
	}
	model.Status = types.StringValue(finalStatus)

	if desired == connectorStateRunning && finalStatus == connectorStatusError {
		addWarning(
			"Connector Worker In Error State",
			fmt.Sprintf("Connector %s was started but its worker reported status %q. Check the worker logs.", connectorID, finalStatus),
		)
	}
	return true
}

// reconcileConnectorState starts or stops the connector worker as needed and
// waits for convergence. It is a no-op when the worker already matches the
// desired state.
func (r *connectorResource) reconcileConnectorState(ctx context.Context, connectorID, desired string, timeout time.Duration) (string, error) {
	cur, err := r.client.GetConnector(ctx, connectorID)
	if err != nil {
		return "", err
	}
	if cur == nil {
		return "", fmt.Errorf("connector %s not found", connectorID)
	}

	switch desired {
	case connectorStateRunning:
		switch cur.Status {
		case "live":
			return cur.Status, nil
		case "building":
			// Already converging — just wait.
		default:
			if err := r.client.StartConnectorWorker(ctx, connectorID); err != nil {
				return "", err
			}
		}
		return r.pollConnectorStatus(ctx, connectorID, timeout, func(s string) bool {
			return s == connectorStatusLive || s == connectorStatusError
		})
	case connectorStateStopped:
		if cur.Status == connectorStatusPaused {
			return cur.Status, nil
		}
		if err := r.client.StopConnectorWorker(ctx, connectorID); err != nil {
			return "", err
		}
		return r.pollConnectorStatus(ctx, connectorID, timeout, func(s string) bool {
			return s == connectorStatusPaused
		})
	default:
		return cur.Status, nil
	}
}

// pollConnectorStatus polls GetConnector until done(status) is true or the
// timeout elapses.
func (r *connectorResource) pollConnectorStatus(ctx context.Context, connectorID string, timeout time.Duration, done func(string) bool) (string, error) {
	interval := r.pollInterval
	if interval <= 0 {
		interval = connectorStatePollInterval
	}
	deadline := time.Now().Add(timeout)
	for {
		cur, err := r.client.GetConnector(ctx, connectorID)
		if err != nil {
			return "", err
		}
		if cur == nil {
			return "", fmt.Errorf("connector %s disappeared while waiting for convergence", connectorID)
		}
		if done(cur.Status) {
			return cur.Status, nil
		}
		if time.Now().After(deadline) {
			return cur.Status, fmt.Errorf("timed out after %s waiting for convergence (last status: %q)", timeout, cur.Status)
		}
		select {
		case <-ctx.Done():
			return cur.Status, ctx.Err()
		case <-time.After(interval):
		}
	}
}

// validateCredentials calls the data-plane per-type check-credentials endpoint
// and records a diagnostic when the credentials are rejected, the type has no
// validation endpoint, or the request fails.
func (r *connectorResource) validateCredentials(ctx context.Context, model *connectorResourceModel, config map[string]any, diags *diag.Diagnostics) {
	connectorType := model.ConnectorType.ValueString()
	check, err := r.client.CheckConnectorCredentials(ctx, connectorType, config)
	if errors.Is(err, client.ErrCheckUnsupportedType) {
		diags.AddError(
			"Credential Validation Unsupported",
			fmt.Sprintf("Connector type %q has no credential-validation endpoint. Set validate_credentials = false for this connector.", connectorType),
		)
		return
	}
	if err != nil {
		addAPIErrorDiagnostics(diags, "Error Validating Credentials",
			fmt.Sprintf("Could not validate credentials for connector type %q", connectorType), err, model, configurationBody)
		return
	}
	if !check.IsSuccess {
		diags.AddError("Credential Validation Failed", check.Message)
	}
}

// deriveDesiredState maps an observed worker status onto the declarative
// desired_state domain (running/stopped).
func deriveDesiredState(status string) string {
	if status == connectorStatusPaused {
		return connectorStateStopped
	}
	return connectorStateRunning
}

// resolveStateTimeout parses the state_timeout attribute, defaulting when unset.
func resolveStateTimeout(v types.String) (time.Duration, error) {
	if v.IsNull() || v.IsUnknown() || v.ValueString() == "" {
		return defaultConnectorStateTimeout, nil
	}
	return time.ParseDuration(v.ValueString())
}

// normalizeStateTimeout returns the concrete default when unset and preserves
// the user's literal value otherwise (so "300s" is not rewritten to "5m0s").
func normalizeStateTimeout(v types.String) types.String {
	if v.IsNull() || v.IsUnknown() || v.ValueString() == "" {
		return types.StringValue("5m")
	}
	return v
}
