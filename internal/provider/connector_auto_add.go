package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

const (
	attrSubscriptionTemplate = "subscription_template"
	attrSmtConfig            = "smt_config"
)

// The "auto add new tables" option of a MySQL or MongoDB source: the
// auto_add_tables block of its configuration (DEV-640).

var autoAddTablesConnectorTypes = []string{"MYSQL_SOURCE", "MONGO_SOURCE"}

var autoAddTablesAttrTypes = autoAddTablesAttribute().GetType().(types.ObjectType).AttrTypes

// autoAddTablesDefaults are the data-plane's defaults, sent for a field removed
// from the configuration: the data-plane merges the block over the stored one,
// so a field left out would keep its previous value. manually_excluded is not
// here: left out, it goes back to being the data-plane's list, and emptying it
// would capture every table removed by hand.
var autoAddTablesDefaults = map[string]any{
	"include_patterns":       []any{"*"},
	"exclude_patterns":       []any{"_*_gho", "_*_ghc", "_*_del", "_*_new", "_*_old"},
	"targets":                []any{},
	attrSubscriptionTemplate: map[string]any{},
	"poll_interval_minutes":  5,
}

func autoAddTablesAttribute() schema.SingleNestedAttribute {
	names := func(description string, validators ...validator.List) schema.ListAttribute {
		return schema.ListAttribute{Description: description, ElementType: types.StringType, Optional: true, Validators: validators}
	}
	return schema.SingleNestedAttribute{
		Description: "MySQL and MongoDB sources only: capture every eligible table the patterns keep, then each " +
			"new one the source creates. Tables the data-plane adds are not drift. Removing the block turns " +
			"the option off; the tables already added stay.",
		Optional: true,
		Attributes: map[string]schema.Attribute{
			"enabled": schema.BoolAttribute{
				Description: "Whether new tables are discovered and added. When true at creation, the data-plane " +
					"must reach the source to list its tables, and configuration may leave out whitelist.",
				Required: true,
			},
			"include_patterns": names("Glob patterns (`*`, `?`, `[abc]`, case-sensitive) on the bare table or "+
				"collection name. Defaults to `[\"*\"]`.", listvalidator.SizeAtLeast(1)),
			"exclude_patterns": names("Glob patterns a table must not match. Defaults to the shadow tables of " +
				"gh-ost and pt-online-schema-change."),
			"manually_excluded": names("Tables never added. The data-plane adds a table here when its datamodel is " +
				"deleted. Left unset, the list is the data-plane's; set, Terraform owns it and reports a change as drift."),
			"targets": names("IDs of the target connectors, of the same team, each added table is subscribed to. " +
				"Empty: the tables are captured but delivered nowhere."),
			"poll_interval_minutes": schema.Int64Attribute{
				Description: "Minutes between two discoveries, from 1 to 1440. Defaults to 5.",
				Optional:    true,
				Validators:  []validator.Int64{int64validator.Between(1, 1440)},
			},
			attrSubscriptionTemplate: schema.SingleNestedAttribute{
				Description: "What the subscriptions created for the added tables share.",
				Optional:    true,
				Attributes: map[string]schema.Attribute{
					"target_table_name": schema.StringAttribute{
						Description: "Destination table; `{table}` stands for the source table's name (`raw_{table}`). " +
							"Defaults to the source table's name.",
						Optional:   true,
						Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
					},
					attrSmtConfig: schema.StringAttribute{
						Description: "Mapper of the subscriptions, as a JSON list of mapper columns (`jsonencode([...])`), " +
							"without encryption key.",
						Optional: true,
					},
					"error_table_enabled": schema.BoolAttribute{
						Description: "Whether records the target refuses go to an error table.", Optional: true,
					},
					"error_table_name": schema.StringAttribute{Description: "Name of the error table.", Optional: true},
					"apply_mapper": schema.BoolAttribute{
						Description: "Whether the mapper is applied.", Optional: true,
					},
					"follow_schema": schema.BoolAttribute{
						Description: "Whether new source columns are delivered too.", Optional: true,
					},
					"excluded_columns": names("Source columns left out of the destination."),
				},
			},
		},
	}
}

// autoAddTablesToJSON returns the block as the data-plane takes it, with only
// the fields the configuration sets; nil when the block is unset.
func autoAddTablesToJSON(ctx context.Context, block types.Object) (map[string]any, error) {
	if block.IsNull() {
		return nil, nil
	}
	value, err := terraformValueToJSON(ctx, block)
	if err != nil {
		return nil, err
	}
	config, _ := dropNulls(value).(map[string]any)
	if template, ok := config[attrSubscriptionTemplate].(map[string]any); ok {
		if raw, ok := template[attrSmtConfig].(string); ok {
			mapper, err := parseSmtConfig(types.StringValue(raw))
			if err != nil {
				return nil, fmt.Errorf("subscription_template.smt_config must be a JSON list of mapper columns: %w", err)
			}
			template[attrSmtConfig] = mapper
		}
	}
	return config, nil
}

// autoAddTablesFromJSON converts a stored block to the attribute; a field it
// lacks, or that the attribute does not cover, is left unset. prior keeps the
// spelling of an unchanged smt_config.
func autoAddTablesFromJSON(ctx context.Context, stored map[string]any, prior types.Object) types.Object {
	config := maps.Clone(stored)
	if template, ok := config[attrSubscriptionTemplate].(map[string]any); ok && template[attrSmtConfig] != nil {
		template = maps.Clone(template)
		config[attrSubscriptionTemplate] = template
		raw, err := json.Marshal(template[attrSmtConfig])
		if err != nil {
			raw = nil
		}
		spelled := string(raw)
		if known, ok := prior.Attributes()[attrSubscriptionTemplate].(basetypes.ObjectValue); ok {
			if configured, ok := known.Attributes()[attrSmtConfig].(basetypes.StringValue); ok {
				if mapper, err := parseSmtConfig(configured); err == nil && hashJSON(mapper) == hashJSON(template[attrSmtConfig]) {
					spelled = configured.ValueString()
				}
			}
		}
		template[attrSmtConfig] = spelled
	}
	block, _ := typedFromJSON(ctx, config, types.ObjectType{AttrTypes: autoAddTablesAttrTypes}).(basetypes.ObjectValue)
	return block
}

// followsNewTables reports whether the data-plane adds tables to the source on
// its own: its table list is then not Terraform's to compare.
func followsNewTables(config map[string]any) bool {
	block, _ := config[configAutoAddTables].(map[string]any)
	return block["enabled"] == true
}

// typedFromJSON converts a decoded JSON value to a value of type typ, null
// where it does not fit.
func typedFromJSON(ctx context.Context, value any, typ attr.Type) attr.Value {
	switch t := typ.(type) {
	case basetypes.ObjectType:
		object, ok := value.(map[string]any)
		if !ok {
			return types.ObjectNull(t.AttrTypes)
		}
		fields := make(map[string]attr.Value, len(t.AttrTypes))
		for name, fieldType := range t.AttrTypes {
			fields[name] = typedFromJSON(ctx, object[name], fieldType)
		}
		return types.ObjectValueMust(t.AttrTypes, fields)
	case basetypes.ListType:
		list, ok := value.([]any)
		if !ok {
			return types.ListNull(t.ElemType)
		}
		elements := make([]attr.Value, len(list))
		for i, element := range list {
			elements[i] = typedFromJSON(ctx, element, t.ElemType)
		}
		return types.ListValueMust(t.ElemType, elements)
	case basetypes.StringType:
		if v, ok := value.(string); ok {
			return types.StringValue(v)
		}
		return types.StringNull()
	case basetypes.BoolType:
		if v, ok := value.(bool); ok {
			return types.BoolValue(v)
		}
		return types.BoolNull()
	default: // Int64Type
		switch v := value.(type) {
		case float64:
			return types.Int64Value(int64(v))
		case int64:
			return types.Int64Value(v)
		}
		return types.Int64Null()
	}
}

func dropNulls(value any) any {
	object, ok := value.(map[string]any)
	if !ok {
		return value
	}
	kept := map[string]any{}
	for key, element := range object {
		if element != nil {
			kept[key] = dropNulls(element)
		}
	}
	return kept
}

// addAutoAddTablesRemovals completes an update's configuration with what the
// data-plane would otherwise keep: it merges the block over the stored one, so
// a removed block is sent as null, and a removed field as its default.
func addAutoAddTablesRemovals(ctx context.Context, config map[string]any, state *connectorResourceModel) {
	previous := autoAddTablesInState(ctx, state)
	if previous == nil {
		return
	}
	block, ok := config[configAutoAddTables].(map[string]any)
	if !ok {
		config[configAutoAddTables] = nil
		return
	}
	for field := range previous {
		if _, set := block[field]; !set {
			if value, known := autoAddTablesDefaults[field]; known {
				block[field] = value
			}
		}
	}
}

// autoAddTablesInState is the block the state holds, in whichever attribute.
func autoAddTablesInState(ctx context.Context, state *connectorResourceModel) map[string]any {
	if block, err := autoAddTablesToJSON(ctx, state.AutoAddTables); err != nil || block != nil {
		return block
	}
	value, ok := configuredValue(ctx, state)
	if !ok {
		return nil
	}
	config, err := terraformValueToJSON(ctx, value)
	if err != nil {
		return nil
	}
	fields, _ := config.(map[string]any)
	block, _ := fields[configAutoAddTables].(map[string]any)
	return block
}

// validateAutoAddTables refuses, at plan time, the block on another type of
// connector, and a mapper that is not a JSON list.
func validateAutoAddTables(ctx context.Context, model *connectorResourceModel, diags *diag.Diagnostics) {
	if model.AutoAddTables.IsNull() || model.AutoAddTables.IsUnknown() {
		return
	}
	root := path.Root(configAutoAddTables)
	if kind := model.ConnectorType; !kind.IsNull() && !kind.IsUnknown() && !slices.Contains(autoAddTablesConnectorTypes, kind.ValueString()) {
		diags.AddAttributeError(root, "Unsupported auto_add_tables", fmt.Sprintf(
			"auto_add_tables applies to %s, not to %s.", strings.Join(autoAddTablesConnectorTypes, " and "), kind.ValueString()))
	}
	template, ok := model.AutoAddTables.Attributes()[attrSubscriptionTemplate].(basetypes.ObjectValue)
	if !ok || template.IsNull() || template.IsUnknown() {
		return
	}
	if raw, ok := template.Attributes()[attrSmtConfig].(basetypes.StringValue); ok && !raw.IsUnknown() {
		if _, err := parseSmtConfig(raw); err != nil {
			diags.AddAttributeError(root.AtName(attrSubscriptionTemplate).AtName(attrSmtConfig), "Invalid smt_config",
				fmt.Sprintf("smt_config must be a JSON list of mapper columns: %s", err))
		}
	}
}
