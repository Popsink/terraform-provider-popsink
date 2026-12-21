package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

const invalidConfigurationSummary = "Invalid Connector Configuration"

// plannedField is one top-level configuration key as far as the plan knows it.
type plannedField struct {
	value any
	// unknown: the key is set, its value is only known at apply.
	unknown bool
	// secret: the value comes from a secret attribute, so nothing is said of it.
	secret bool
}

func (f plannedField) isNull() bool { return !f.unknown && f.value == nil }

// plannedConfiguration is the configuration to check: its top-level keys, and
// whether more of them may only appear at apply.
type plannedConfiguration struct {
	fields map[string]plannedField
	open   bool
}

// has reports whether key is set to something, and whether the plan can tell.
func (c plannedConfiguration) has(key string) (set, known bool) {
	field, ok := c.fields[key]
	if ok && !field.isNull() {
		return true, true
	}
	return false, !c.open
}

// validateAgainstSchema checks a new or changed configuration against what the
// data-plane publishes for the connector type (DEV-1057). Without a schema (an
// older data-plane, a free-form type, a data-plane that does not answer) it
// checks nothing: the apply reports what the data-plane refuses, as before.
func (r *connectorResource) validateAgainstSchema(ctx context.Context, req resource.ModifyPlanRequest, diags *diag.Diagnostics) {
	if r.client == nil {
		return
	}
	var plan connectorResourceModel
	diags.Append(req.Plan.Get(ctx, &plan)...)
	diags.Append(readWriteOnly(ctx, req.Config, &plan)...)
	if diags.HasError() || plan.ConnectorType.IsUnknown() {
		return
	}
	creating := req.State.Raw.IsNull()
	if !creating {
		var state connectorResourceModel
		diags.Append(req.State.Get(ctx, &state)...)
		if diags.HasError() {
			return
		}
		// Changing either replaces the connector.
		creating = !plan.ConnectorType.Equal(state.ConnectorType) || !plan.TeamID.Equal(state.TeamID)
		if !creating && !configurationChanged(&plan, &state) {
			return
		}
	}

	schema, err := r.client.ConnectorConfigSchema(ctx, plan.ConnectorType.ValueString())
	if err != nil {
		tflog.Debug(ctx, "Configuration not checked at plan time: no schema", map[string]any{"error": err.Error()})
	}
	if schema == nil {
		return
	}
	checkConfiguration(&plan, plannedFields(ctx, &plan), schema, creating, diags)
}

// plannedFields reads the configuration keys the plan holds, whichever
// attribute sets them.
func plannedFields(ctx context.Context, model *connectorResourceModel) plannedConfiguration {
	config := plannedConfiguration{fields: map[string]plannedField{}}

	if !model.JsonConfiguration.IsNull() {
		values := map[string]any{}
		if model.JsonConfiguration.IsUnknown() || json.Unmarshal([]byte(model.JsonConfiguration.ValueString()), &values) != nil {
			config.open = true
		}
		for key, value := range values {
			config.fields[key] = plannedField{value: value}
		}
		return config
	}

	var elements map[string]attr.Value
	switch v := model.Configuration.UnderlyingValue().(type) {
	case basetypes.ObjectValue:
		elements, config.open = v.Attributes(), v.IsUnknown()
	case basetypes.MapValue:
		elements, config.open = v.Elements(), v.IsUnknown()
	default:
		config.open = true
	}
	for key, element := range elements {
		// The only errors are an unknown value and a type JSON has no form for.
		value, err := terraformValueToJSON(ctx, element)
		config.fields[key] = plannedField{value: value, unknown: err != nil}
	}
	for _, source := range secretAttributes(model) {
		config.open = config.open || source.value.IsUnknown()
		for key, element := range source.value.Elements() {
			field := plannedField{secret: true, unknown: true}
			if text, ok := element.(basetypes.StringValue); ok && !text.IsUnknown() {
				field.unknown = false
				field.value = text.ValueString()
			}
			config.fields[key] = field
		}
	}
	if !model.AutoAddTables.IsNull() {
		config.fields[configAutoAddTables] = plannedField{unknown: true}
	}
	return config
}

// checkConfiguration reports the fields that are missing, and the values that
// cannot be right. It is lenient where the data-plane is: an unlisted key is
// accepted, as is a number written as a string. It never prints a value, which
// may be sensitive.
func checkConfiguration(model *connectorResourceModel, config plannedConfiguration, schema *client.ConfigSchema, creating bool, diags *diag.Diagnostics) {
	root := path.Root(attrConfiguration)
	if !model.JsonConfiguration.IsNull() {
		root = path.Root(attrJSONConfiguration)
	}
	connectorType := model.ConnectorType.ValueString()
	reported := map[string]bool{}
	require := func(names []string, blankIsMissing bool, reason string) {
		for _, name := range names {
			set, known := config.has(name)
			if set && blankIsMissing {
				set = config.fields[name].value != ""
			}
			property := schema.Properties[name]
			secret := property != nil && property.Secret
			// An update that leaves a secret out keeps the stored one.
			if set || !known || reported[name] || (secret && !creating) {
				continue
			}
			reported[name] = true
			detail := fmt.Sprintf("%q is required for connector type %s%s.", name, connectorType, reason)
			if secret && model.JsonConfiguration.IsNull() {
				detail += fmt.Sprintf(" It is a secret: set it in %s, %s or %s.",
					attrSecretRefs, attrSensitiveConfigurationWO, attrSensitiveConfiguration)
			}
			diags.AddAttributeError(root, invalidConfigurationSummary, detail)
		}
	}

	require(schema.Required, false, "")
	for _, rule := range schema.AllOf {
		if rule == nil || rule.If == nil || rule.Then == nil {
			continue
		}
		if matches, known := conditionMatches(config, rule.If); matches && known {
			require(rule.Then.Required, true, conditionReason(rule.If))
		}
	}

	for _, key := range sortedKeys(config.fields) {
		field, property := config.fields[key], schema.Properties[key]
		if property == nil || property.Secret || field.secret || field.unknown || field.value == nil {
			continue
		}
		if problem := valueProblem(field.value, alternatives(schema, property)); problem != "" {
			diags.AddAttributeError(configurationAttributePath(model, []string{key}), invalidConfigurationSummary,
				fmt.Sprintf("%q of connector type %s %s.", key, connectorType, problem))
		}
	}
}

// conditionMatches evaluates the two shapes of `if` the data-plane writes:
// fields equal to a constant, and a field left out. known is false when the
// answer depends on a value the plan does not have, or on another shape.
func conditionMatches(config plannedConfiguration, condition *client.ConfigSchema) (matches, known bool) {
	if len(condition.Properties) == 0 && len(condition.Required) == 0 && condition.Not == nil {
		return false, false
	}
	matches, known = true, true
	for _, name := range condition.Required {
		set, sure := config.has(name)
		matches, known = matches && set, known && sure
	}
	for name, property := range condition.Properties {
		if property == nil || property.Const == nil {
			return false, false
		}
		field, ok := config.fields[name]
		switch {
		case !ok || field.isNull():
			// Left out, so the default applies.
			known = known && !config.open
		case field.unknown:
			known = false
		default:
			matches = matches && field.value == property.Const
		}
	}
	if condition.Not != nil {
		if len(condition.Not.Properties) > 0 {
			return false, false
		}
		negated, sure := conditionMatches(config, condition.Not)
		matches, known = matches && !negated, known && sure
	}
	return matches, known
}

// conditionReason says in words when a condition applies.
func conditionReason(condition *client.ConfigSchema) string {
	clauses := make([]string, 0, len(condition.Properties))
	for _, name := range sortedKeys(condition.Properties) {
		clauses = append(clauses, fmt.Sprintf("%s is %q", name, fmt.Sprint(condition.Properties[name].Const)))
	}
	if len(clauses) == 0 {
		return ""
	}
	return " when " + strings.Join(clauses, " and ")
}

// alternatives lists the schemas a property's value may match, references
// followed. nil when one of them cannot be read: nothing is checked then.
func alternatives(root, property *client.ConfigSchema) []*client.ConfigSchema {
	if property == nil {
		return nil
	}
	if property.Ref != "" {
		return alternatives(root, root.Defs[strings.TrimPrefix(property.Ref, "#/$defs/")])
	}
	if len(property.AnyOf) == 0 {
		return []*client.ConfigSchema{property}
	}
	var all []*client.ConfigSchema
	for _, choice := range property.AnyOf {
		resolved := alternatives(root, choice)
		if resolved == nil {
			return nil
		}
		all = append(all, resolved...)
	}
	return all
}

// valueProblem says what is wrong with value, or "" when one of the choices may
// take it.
func valueProblem(value any, choices []*client.ConfigSchema) string {
	var allowed []string
	onlyEnums, takesScalar, onlyIntegers := true, false, true
	for _, choice := range choices {
		if choice.Type == "null" {
			continue
		}
		switch choice.Type {
		case "string", "integer", "number", "boolean":
			takesScalar = true
		default:
			// An object, a list, or no type at all: its content is not checked.
			return ""
		}
		onlyIntegers = onlyIntegers && choice.Type == "integer"
		values := choice.Enum
		if choice.Const != nil {
			values = append(slices.Clone(values), choice.Const)
		}
		onlyEnums = onlyEnums && len(values) > 0
		for _, v := range values {
			allowed = append(allowed, fmt.Sprint(v))
		}
	}
	if !takesScalar {
		return ""
	}

	switch value.(type) {
	case map[string]any, []any:
		return "must be a single value, not an object or a list"
	}
	text := fmt.Sprint(value)
	if text == "" {
		return ""
	}
	if onlyEnums && !slices.ContainsFunc(allowed, func(a string) bool { return strings.EqualFold(a, text) }) {
		return "must be one of: " + strings.Join(allowed, ", ")
	}
	if onlyIntegers {
		if number, ok := new(big.Rat).SetString(strings.TrimSpace(text)); !ok || !number.IsInt() {
			return "must be a whole number"
		}
	}
	return ""
}
