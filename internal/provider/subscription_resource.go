package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

const (
	desiredStateRunning = "running"
	desiredStatePaused  = "paused"
)

var (
	_ resource.Resource                   = &subscriptionResource{}
	_ resource.ResourceWithConfigure      = &subscriptionResource{}
	_ resource.ResourceWithImportState    = &subscriptionResource{}
	_ resource.ResourceWithValidateConfig = &subscriptionResource{}
)

// NewSubscriptionResource creates a new subscription resource.
func NewSubscriptionResource() resource.Resource {
	return &subscriptionResource{}
}

type subscriptionResource struct {
	client *client.Client
}

type subscriptionResourceModel struct {
	ID                 types.String        `tfsdk:"id"`
	Name               types.String        `tfsdk:"name"`
	DatamodelID        types.String        `tfsdk:"datamodel_id"`
	TargetConnectorID  types.String        `tfsdk:"target_connector_id"`
	Mapper             []mapperColumnModel `tfsdk:"mapper"`
	SmtConfig          types.String        `tfsdk:"smt_config"`
	Iceberg            *icebergModel       `tfsdk:"iceberg"`
	ConsumerID         types.String        `tfsdk:"consumer_id"`
	ErrorTableEnabled  types.Bool          `tfsdk:"error_table_enabled"`
	ErrorTableName     types.String        `tfsdk:"error_table_name"`
	ErrorTableTargetID types.String        `tfsdk:"error_table_target_id"`
	TargetTableName    types.String        `tfsdk:"target_table_name"`
	DesiredState       types.String        `tfsdk:"desired_state"`
	Status             types.String        `tfsdk:"status"`
	ConfigHash         types.String        `tfsdk:"config_hash"`
}

func (r *subscriptionResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_subscription"
}

func (r *subscriptionResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a Popsink subscription: one source table (a datamodel) delivered to a target " +
			"connector, optionally through a mapper. Find the datamodel of a source table with the " +
			"`popsink_datamodel` data source. Creating, changing, starting or pausing a subscription restarts " +
			"its target connector's worker when that worker is running; it never restarts the source.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "The unique identifier of the subscription.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Description: "The name of the subscription.",
				Required:    true,
			},
			attrDatamodelID: schema.StringAttribute{
				Description: "The ID of the datamodel (source table) this subscription reads from: " +
					"`data.popsink_datamodel.<name>.id`. Changing this forces a new subscription.",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			attrTargetConnectorID: schema.StringAttribute{
				Description: "The ID of the target connector this subscription delivers to. Changing this forces a new subscription.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"smt_config": schema.StringAttribute{
				Description: "The mapper as raw JSON (`jsonencode([...])`): a list of the data-plane's mapper " +
					"columns (`key`, `path`, `cast`, ...). An escape hatch for a field the `mapper` blocks do not " +
					"cover yet; conflicts with them.",
				Optional: true,
			},
			"iceberg": icebergAttribute(),
			"consumer_id": schema.StringAttribute{
				Description: "Optional consumer ID for the subscription.",
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"error_table_enabled": schema.BoolAttribute{
				Description: "Whether records the target refuses are written to an error table instead of blocking delivery.",
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
			},
			"error_table_name": schema.StringAttribute{
				Description: "Name of the error table (when enabled). The data-plane refuses a name its target " +
					"cannot carry, or one a subscription of the same target already delivers into.",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"error_table_target_id": schema.StringAttribute{
				Description: "Another target connector that receives the error-table rows. Leave unset on a " +
					"target that keeps its error tables itself, such as Iceberg.",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"target_table_name": schema.StringAttribute{
				Description: "The destination table. Left unset, the data-plane names it after the source table " +
					"(with its schema when two schemas of the source hold the same table). On an Iceberg target " +
					"it is created in the target connector's namespace. A name the target cannot carry is " +
					"rewritten by the data-plane, which the provider reports as an error naming both spellings.",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			attrDesiredState: schema.StringAttribute{
				Description: "Desired lifecycle state: \"running\" (enabled) or \"paused\" (disabled). " +
					"A new subscription runs unless this says otherwise.",
				Optional: true,
				Computed: true,
				Validators: []validator.String{
					stringvalidator.OneOf(desiredStateRunning, desiredStatePaused),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"status": schema.StringAttribute{
				Description: "The current runtime status of the subscription.",
				Computed:    true,
			},
			"config_hash": schema.StringAttribute{
				Description: "Server-computed stable hash of the subscription configuration, for drift detection.",
				Computed:    true,
			},
		},
		Blocks: map[string]schema.Block{
			"mapper": mapperBlock(),
		},
	}
}

func (r *subscriptionResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// ValidateConfig refuses a mapper given both as blocks and as raw JSON, and
// raw JSON that is not a list of mapper columns.
func (r *subscriptionResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var mapper types.List
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("mapper"), &mapper)...)
	var smt types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("smt_config"), &smt)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !mapper.IsNull() && !mapper.IsUnknown() && len(mapper.Elements()) > 0 && !smt.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("smt_config"), "Conflicting Mapper",
			"Set the mapper either as mapper blocks or as smt_config, not both.")
		return
	}
	if smt.IsNull() || smt.IsUnknown() {
		return
	}
	if _, err := parseSmtConfig(smt); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("smt_config"), "Invalid smt_config",
			fmt.Sprintf("smt_config must be a JSON list of mapper columns: %s", err))
	}
}

func (r *subscriptionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan subscriptionResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	mapper, err := desiredMapper(&plan)
	if err != nil {
		resp.Diagnostics.AddError("Invalid smt_config", err.Error())
		return
	}

	createReq := &client.SubscriptionCreate{
		Name:              plan.Name.ValueString(),
		DatamodelID:       plan.DatamodelID.ValueString(),
		TargetConnectorID: plan.TargetConnectorID.ValueString(),
		ConsumerID:        subStrPtr(plan.ConsumerID),
		ErrorTableEnabled: plan.ErrorTableEnabled.ValueBool(),
		ErrorTableName:    subStrOrEmpty(plan.ErrorTableName),
		TargetTableName:   subStrPtr(plan.TargetTableName),
	}
	if len(mapper) > 0 {
		createReq.SmtConfig = mapper
	}

	id, err := r.client.CreateSubscription(ctx, createReq)
	if err != nil {
		resp.Diagnostics.AddError("Error Creating Subscription", fmt.Sprintf("Could not create subscription: %s", err))
		return
	}
	tflog.Info(ctx, "Created subscription", map[string]any{"id": id})

	// What the create body cannot carry goes in one PATCH, so a running
	// target restarts once more at most.
	followUp := &client.SubscriptionUpdate{
		ErrorTableTargetID: subStrPtr(plan.ErrorTableTargetID),
		Iceberg:            icebergFromModel(plan.Iceberg),
	}
	var stepErr error
	if !followUp.IsEmpty() {
		if err := r.client.UpdateSubscription(ctx, id, followUp); err != nil {
			stepErr = fmt.Errorf("could not apply error_table_target_id / iceberg: %w", err)
		}
	}

	var sub *client.SubscriptionRead
	if stepErr == nil {
		sub, stepErr = r.client.GetSubscription(ctx, id)
		if stepErr == nil && sub == nil {
			stepErr = fmt.Errorf("subscription %s disappeared right after its creation", id)
		}
	}
	if stepErr == nil {
		var changed *client.SubscriptionRead
		changed, stepErr = r.reconcileDesiredState(ctx, id, plan.DesiredState, sub.Enabled)
		if changed != nil {
			sub = changed
		}
	}

	if stepErr != nil {
		resp.Diagnostics.AddError("Error Creating Subscription", fmt.Sprintf("Subscription %s was created, but: %s", id, stepErr))
		// Keep the subscription in state (tainted) rather than orphan it.
		if sub == nil {
			if sub, _ = r.client.GetSubscription(ctx, id); sub == nil {
				return
			}
		}
	}

	resp.Diagnostics.Append(checkStoredAsPlanned(&plan, sub)...)
	r.mapToState(&plan, sub, false)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *subscriptionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state subscriptionResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	sub, err := r.client.GetSubscription(ctx, state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Subscription", fmt.Sprintf("Could not read subscription %s: %s", state.ID.ValueString(), err))
		return
	}
	if sub == nil {
		resp.State.RemoveResource(ctx)
		return
	}

	imported := state.DatamodelID.IsNull() // an import only sets the id
	r.mapToState(&state, sub, true)
	if imported {
		importSubscriptionOptions(&state, sub)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *subscriptionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan subscriptionResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var state subscriptionResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	id := state.ID.ValueString()
	updateReq, err := subscriptionChanges(&plan, &state)
	if err != nil {
		resp.Diagnostics.AddError("Invalid smt_config", err.Error())
		return
	}

	// One PATCH for every changed field: each restarts a running target.
	if !updateReq.IsEmpty() {
		if err := r.client.UpdateSubscription(ctx, id, updateReq); err != nil {
			resp.Diagnostics.AddError("Error Updating Subscription", fmt.Sprintf("Could not update subscription %s: %s", id, err))
			return
		}
	}

	sub, err := r.client.GetSubscription(ctx, id)
	if err != nil || sub == nil {
		resp.Diagnostics.AddError("Error Reading Subscription", fmt.Sprintf("Could not read subscription %s after update: %v", id, err))
		return
	}
	if changed, err := r.reconcileDesiredState(ctx, id, plan.DesiredState, sub.Enabled); err != nil {
		resp.Diagnostics.AddError("Error Setting Subscription State", fmt.Sprintf("Could not set desired_state on subscription %s: %s", id, err))
		return
	} else if changed != nil {
		sub = changed
	}

	resp.Diagnostics.Append(checkStoredAsPlanned(&plan, sub)...)
	r.mapToState(&plan, sub, false)
	tflog.Info(ctx, "Updated subscription", map[string]any{"id": id})
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *subscriptionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state subscriptionResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.client.DeleteSubscription(ctx, state.ID.ValueString()); err != nil {
		resp.Diagnostics.AddError("Error Deleting Subscription", fmt.Sprintf("Could not delete subscription %s: %s", state.ID.ValueString(), err))
		return
	}
	tflog.Info(ctx, "Deleted subscription", map[string]any{"id": state.ID.ValueString()})
}

func (r *subscriptionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, ok := importID(ctx, r.client, "subscription", req.ID, subscriptionIDsByName(r.client), &resp.Diagnostics)
	if !ok {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

// subscriptionChanges returns the PATCH body for what differs between plan
// and state.
func subscriptionChanges(plan, state *subscriptionResourceModel) (*client.SubscriptionUpdate, error) {
	u := &client.SubscriptionUpdate{}

	if !plan.Name.Equal(state.Name) {
		v := plan.Name.ValueString()
		u.Name = &v
	}

	want, err := desiredMapper(plan)
	if err != nil {
		return nil, err
	}
	// Encryption keys included: a new key is a change to send.
	had, _ := desiredMapper(state)
	if !jsonEqual(want, had) {
		u.MapperConfig = &want
	}

	if !plan.ConsumerID.Equal(state.ConsumerID) {
		u.ConsumerID = subStrPtr(plan.ConsumerID)
	}
	if !plan.ErrorTableEnabled.Equal(state.ErrorTableEnabled) {
		v := plan.ErrorTableEnabled.ValueBool()
		u.ErrorTableEnabled = &v
	}
	if !plan.ErrorTableName.Equal(state.ErrorTableName) {
		v := plan.ErrorTableName.ValueString()
		u.ErrorTableName = &v
	}
	if !plan.ErrorTableTargetID.Equal(state.ErrorTableTargetID) {
		u.ErrorTableTargetID = subStrPtr(plan.ErrorTableTargetID)
	}
	if !plan.TargetTableName.Equal(state.TargetTableName) {
		u.TargetTableName = subStrPtr(plan.TargetTableName)
	}
	if plan.Iceberg != nil && (state.Iceberg == nil || !jsonEqual(icebergFromModel(plan.Iceberg), icebergFromModel(state.Iceberg))) {
		u.Iceberg = icebergFromModel(plan.Iceberg)
	}
	return u, nil
}

// desiredMapper returns the mapper a model configures, in the request shape:
// smt_config when set, else the mapper blocks (an empty list for none).
func desiredMapper(m *subscriptionResourceModel) ([]map[string]any, error) {
	if !m.SmtConfig.IsNull() && !m.SmtConfig.IsUnknown() && m.SmtConfig.ValueString() != "" {
		out, err := parseSmtConfig(m.SmtConfig)
		if err != nil {
			return nil, fmt.Errorf("could not parse smt_config as a JSON list: %w", err)
		}
		return out, nil
	}
	return mapperToJSON(mapperFromModel(m.Mapper))
}

// reconcileDesiredState starts or pauses the subscription when its enabled
// flag differs from the desired state, and returns the refreshed subscription;
// nil when nothing had to change, so no target restart is spent on it.
func (r *subscriptionResource) reconcileDesiredState(ctx context.Context, id string, desired types.String, enabled bool) (*client.SubscriptionRead, error) {
	if desired.IsNull() || desired.IsUnknown() {
		return nil, nil
	}
	switch desired.ValueString() {
	case desiredStatePaused:
		if !enabled {
			return nil, nil
		}
		return r.client.PauseSubscription(ctx, id)
	case desiredStateRunning:
		if enabled {
			return nil, nil
		}
		return r.client.StartSubscription(ctx, id)
	default:
		return nil, nil
	}
}

// checkStoredAsPlanned reports a configured value the data-plane stored under
// another spelling (a sanitized table name, an error table moved onto its own
// target): Terraform would otherwise fail with a bare "inconsistent result".
func checkStoredAsPlanned(plan *subscriptionResourceModel, sub *client.SubscriptionRead) diag.Diagnostics {
	var diags diag.Diagnostics
	check := func(attr string, planned types.String, got string) {
		if planned.IsNull() || planned.IsUnknown() || planned.ValueString() == got {
			return
		}
		diags.AddAttributeError(path.Root(attr), "Value Rewritten by the Data-Plane",
			fmt.Sprintf("The data-plane stored %s as %q, not %q as configured: it rewrites a value its "+
				"target cannot use. Set %s = %q (or leave it unset) to match.", attr, got, planned.ValueString(), attr, got))
	}
	check("target_table_name", plan.TargetTableName, sub.TargetTableName)
	check("error_table_name", plan.ErrorTableName, sub.ErrorTableName)
	got := ""
	if sub.ErrorTableTargetID != nil {
		got = *sub.ErrorTableTargetID
	}
	if !plan.ErrorTableTargetID.IsNull() && !plan.ErrorTableTargetID.IsUnknown() && plan.ErrorTableTargetID.ValueString() != got {
		diags.AddAttributeError(path.Root("error_table_target_id"), "Value Rewritten by the Data-Plane",
			fmt.Sprintf("The data-plane stored error_table_target_id as %q, not %q as configured. A target "+
				"that keeps its error tables itself (Iceberg among them) takes no error_table_target_id: leave it unset.",
				got, plan.ErrorTableTargetID.ValueString()))
	}
	return diags
}

// parseSmtConfig parses the smt_config JSON list. An unset value yields nil.
func parseSmtConfig(v types.String) ([]map[string]any, error) {
	if v.IsNull() || v.IsUnknown() || v.ValueString() == "" {
		return nil, nil
	}
	var out []map[string]any
	if err := json.Unmarshal([]byte(v.ValueString()), &out); err != nil {
		return nil, err
	}
	if _, err := mapperFromJSON(out); err != nil {
		return nil, err
	}
	return out, nil
}

// mapToState refreshes the model from a read response. After an apply
// (refresh false) the mapper and Iceberg options keep their planned values,
// which the data-plane only echoes; on a refresh they are compared with what
// the data-plane stores, and replaced when they differ so the plan shows the
// drift. An imported subscription takes its mapper as mapper blocks.
func (r *subscriptionResource) mapToState(model *subscriptionResourceModel, sub *client.SubscriptionRead, refresh bool) {
	model.ID = types.StringValue(sub.ID)
	model.Name = types.StringValue(sub.Name)
	model.Status = types.StringValue(sub.Status)
	model.ConfigHash = types.StringValue(sub.ConfigHash)

	if sub.DatamodelID != nil {
		model.DatamodelID = types.StringValue(*sub.DatamodelID)
	}
	if sub.TargetID != nil {
		model.TargetConnectorID = types.StringValue(*sub.TargetID)
	}

	model.TargetTableName = types.StringValue(sub.TargetTableName)
	model.ErrorTableEnabled = types.BoolValue(sub.ErrorTableEnabled)
	model.ErrorTableName = types.StringValue(sub.ErrorTableName)
	model.ConsumerID = nullableString(sub.ConsumerID)
	model.ErrorTableTargetID = nullableString(sub.ErrorTableTargetID)

	if sub.Enabled {
		model.DesiredState = types.StringValue(desiredStateRunning)
	} else {
		model.DesiredState = types.StringValue(desiredStatePaused)
	}

	if refresh {
		refreshMapper(model, sub)
	}
	switch {
	case model.Iceberg == nil:
	case refresh && !sameIceberg(model.Iceberg, sub.Iceberg):
		model.Iceberg = icebergToModel(sub.Iceberg, model.Iceberg)
	case model.Iceberg.MetadataColumns.IsUnknown() || model.Iceberg.MetadataColumns.IsNull():
		model.Iceberg.MetadataColumns = icebergToModel(sub.Iceberg, nil).MetadataColumns
	}
}

// importSubscriptionOptions completes an imported subscription with what
// mapToState leaves to the configuration.
func importSubscriptionOptions(model *subscriptionResourceModel, sub *client.SubscriptionRead) {
	// The key is not readable: left unset, as the generated configuration has it.
	for i := range model.Mapper {
		model.Mapper[i].EncryptKey = types.StringNull()
	}
	iceberg := sub.Iceberg
	if iceberg == nil || sub.TargetType == nil || !strings.HasPrefix(strings.ToUpper(*sub.TargetType), "ICEBERG") {
		return
	}
	withoutMetadata := iceberg.MetadataColumns != nil && !*iceberg.MetadataColumns
	if withoutMetadata || iceberg.FormatVersion != nil || len(iceberg.PartitionSpec) > 0 || len(iceberg.TableProperties) > 0 {
		model.Iceberg = icebergToModel(iceberg, nil)
	}
}

// refreshMapper replaces the configured mapper with the stored one when they
// differ, in the form it was configured in.
func refreshMapper(model *subscriptionResourceModel, sub *client.SubscriptionRead) {
	stored, err := mapperFromJSON(sub.SmtConfig)
	if err != nil {
		return
	}
	if !model.SmtConfig.IsNull() && model.SmtConfig.ValueString() != "" {
		raw, err := parseSmtConfig(model.SmtConfig)
		if err != nil {
			return
		}
		configured, _ := mapperFromJSON(raw)
		if !sameMapper(configured, stored) {
			// Decoded from JSON a moment ago, so it encodes again; if it ever
			// did not, keeping the configured value only hides the drift.
			if b, err := json.Marshal(sub.SmtConfig); err == nil {
				model.SmtConfig = types.StringValue(string(b))
			}
		}
		return
	}
	if !sameMapper(mapperFromModel(model.Mapper), stored) {
		model.Mapper = mapperToModel(stored, model.Mapper)
	}
}

func jsonEqual(a, b any) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(ja) == string(jb)
}

func nullableString(s *string) types.String {
	if s == nil {
		return types.StringNull()
	}
	return types.StringValue(*s)
}

func subStrOrEmpty(s types.String) string {
	if s.IsNull() || s.IsUnknown() {
		return ""
	}
	return s.ValueString()
}

func subStrPtr(s types.String) *string {
	if s.IsNull() || s.IsUnknown() {
		return nil
	}
	v := s.ValueString()
	return &v
}
