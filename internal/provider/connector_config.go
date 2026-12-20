package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

const (
	attrConfiguration          = "configuration"
	attrSensitiveConfiguration = "sensitive_configuration"
	attrJSONConfiguration      = "json_configuration"
)

// connectorConfiguration builds the json_configuration the data-plane receives
// from whichever attribute the practitioner set: the configuration object with
// sensitive_configuration merged at its top level, or the deprecated
// json_configuration string.
func connectorConfiguration(ctx context.Context, model *connectorResourceModel) (map[string]any, diag.Diagnostics) {
	var diags diag.Diagnostics

	if !model.JsonConfiguration.IsNull() && !model.JsonConfiguration.IsUnknown() {
		var config map[string]any
		if err := json.Unmarshal([]byte(model.JsonConfiguration.ValueString()), &config); err != nil {
			diags.AddAttributeError(path.Root(attrJSONConfiguration), "Invalid JSON Configuration",
				fmt.Sprintf("Could not parse json_configuration as a JSON object: %s", err))
			return nil, diags
		}
		return config, diags
	}

	config := map[string]any{}
	if !model.Configuration.IsNull() {
		value, err := terraformValueToJSON(ctx, model.Configuration)
		if err != nil {
			diags.AddAttributeError(path.Root(attrConfiguration), "Invalid Connector Configuration", err.Error())
			return nil, diags
		}
		object, ok := value.(map[string]any)
		if !ok {
			diags.AddAttributeError(path.Root(attrConfiguration), "Invalid Connector Configuration",
				"configuration must be an object, e.g. { host = \"...\", port = 446 }.")
			return nil, diags
		}
		config = object
	}

	if !model.SensitiveConfiguration.IsNull() {
		secrets := map[string]string{}
		diags.Append(model.SensitiveConfiguration.ElementsAs(ctx, &secrets, false)...)
		if diags.HasError() {
			return nil, diags
		}
		for key, value := range secrets {
			if _, clash := config[key]; clash {
				diags.AddAttributeError(path.Root(attrSensitiveConfiguration).AtMapKey(key), "Duplicate Configuration Key",
					fmt.Sprintf("%q is set in both configuration and sensitive_configuration; set it in one of them.", key))
				continue
			}
			config[key] = value
		}
	}
	return config, diags
}

// configurationChanged reports whether the plan changes the configuration the
// data-plane holds, whichever attribute carries it.
func configurationChanged(plan, state *connectorResourceModel) bool {
	return !plan.JsonConfiguration.Equal(state.JsonConfiguration) ||
		!plan.Configuration.Equal(state.Configuration) ||
		!plan.SensitiveConfiguration.Equal(state.SensitiveConfiguration)
}

// terraformValueToJSON converts a Terraform value into what encoding/json
// marshals to the same JSON: objects and maps to map[string]any, lists, sets
// and tuples to []any, numbers to json.Number (so 446 stays 446, not 446.0).
func terraformValueToJSON(ctx context.Context, value attr.Value) (any, error) {
	if value == nil || value.IsNull() {
		return nil, nil
	}
	if value.IsUnknown() {
		return nil, errors.New("the configuration holds a value that is not known yet")
	}

	switch v := value.(type) {
	case basetypes.DynamicValue:
		return terraformValueToJSON(ctx, v.UnderlyingValue())
	case basetypes.ObjectValue:
		return attributesToJSON(ctx, v.Attributes())
	case basetypes.MapValue:
		return attributesToJSON(ctx, v.Elements())
	case basetypes.ListValue:
		return elementsToJSON(ctx, v.Elements())
	case basetypes.SetValue:
		return elementsToJSON(ctx, v.Elements())
	case basetypes.TupleValue:
		return elementsToJSON(ctx, v.Elements())
	case basetypes.StringValue:
		return v.ValueString(), nil
	case basetypes.BoolValue:
		return v.ValueBool(), nil
	case basetypes.NumberValue:
		return json.Number(v.ValueBigFloat().Text('g', -1)), nil
	case basetypes.Int64Value:
		return v.ValueInt64(), nil
	case basetypes.Float64Value:
		return v.ValueFloat64(), nil
	default:
		return nil, fmt.Errorf("unsupported value of type %s in the configuration", value.Type(ctx))
	}
}

func attributesToJSON(ctx context.Context, attributes map[string]attr.Value) (map[string]any, error) {
	out := make(map[string]any, len(attributes))
	for key, element := range attributes {
		converted, err := terraformValueToJSON(ctx, element)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		out[key] = converted
	}
	return out, nil
}

func elementsToJSON(ctx context.Context, elements []attr.Value) ([]any, error) {
	out := make([]any, 0, len(elements))
	for i, element := range elements {
		converted, err := terraformValueToJSON(ctx, element)
		if err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		out = append(out, converted)
	}
	return out, nil
}

// validateConfigurationShape refuses, at plan time, a configuration that is
// not an object and a key set in both configuration and
// sensitive_configuration. Values not known yet are left to apply time.
func validateConfigurationShape(ctx context.Context, model *connectorResourceModel, diags *diag.Diagnostics) {
	if model.Configuration.IsNull() || model.Configuration.IsUnknown() || model.Configuration.IsUnderlyingValueUnknown() {
		return
	}
	var keys map[string]attr.Value
	switch v := model.Configuration.UnderlyingValue().(type) {
	case basetypes.ObjectValue:
		keys = v.Attributes()
	case basetypes.MapValue:
		if v.IsUnknown() {
			return
		}
		keys = v.Elements()
	default:
		diags.AddAttributeError(path.Root(attrConfiguration), "Invalid Connector Configuration",
			fmt.Sprintf("configuration must be an object, e.g. { host = \"...\", port = 446 }; got %s.",
				model.Configuration.UnderlyingValue().Type(ctx)))
		return
	}

	if model.SensitiveConfiguration.IsNull() || model.SensitiveConfiguration.IsUnknown() {
		return
	}
	var clashes []string
	for key := range model.SensitiveConfiguration.Elements() {
		if _, ok := keys[key]; ok {
			clashes = append(clashes, key)
		}
	}
	sort.Strings(clashes)
	for _, key := range clashes {
		diags.AddAttributeError(path.Root(attrSensitiveConfiguration).AtMapKey(key), "Duplicate Configuration Key",
			fmt.Sprintf("%q is set in both configuration and sensitive_configuration; set it in one of them.", key))
	}
}

// ValidateConfig checks the configuration's shape at plan time.
func (r *connectorResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var model connectorResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	validateConfigurationShape(ctx, &model, &resp.Diagnostics)
}

// requestBody says what a 422's locations are relative to.
type requestBody int

const (
	// connectorBody is a POST/PATCH /connectors/ body: the configuration sits
	// under json_configuration, beside name, connector_type and team_id.
	connectorBody requestBody = iota
	// configurationBody is a check-credentials body: the configuration itself.
	configurationBody
)

// connectorRootAttributes maps a ConnectorCreate/ConnectorUpdate field to the
// resource attribute it comes from.
var connectorRootAttributes = map[string]string{
	"name":            "name",
	attrConnectorType: attrConnectorType,
	"team_id":         attrTeamID,
}

// addAPIErrorDiagnostics reports err. A 422 the data-plane explains becomes one
// attribute diagnostic per refused value, naming the configuration field; any
// other error is a single diagnostic with the given summary.
func addAPIErrorDiagnostics(diags *diag.Diagnostics, summary, prefix string, err error, model *connectorResourceModel, body requestBody) {
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) {
		diags.AddError(summary, fmt.Sprintf("%s: %s", prefix, err))
		return
	}
	problems := apiErr.ValidationProblems()
	if len(problems) == 0 {
		diags.AddError(summary, fmt.Sprintf("%s: %s", prefix, err))
		return
	}

	for _, problem := range problems {
		location := problem.Location
		if body == connectorBody && len(location) > 0 {
			if attribute, ok := connectorRootAttributes[location[0]]; ok {
				diags.AddAttributeError(path.Root(attribute), fmt.Sprintf("Invalid %s", attribute),
					fmt.Sprintf("The data-plane refused %s: %s", attribute, problem.Message))
				continue
			}
			if location[0] == "json_configuration" {
				location = location[1:]
			}
		}
		field := client.ValidationProblem{Location: location}.Field()
		attributePath := configurationAttributePath(model, location)
		if field == "" {
			diags.AddAttributeError(attributePath, "Invalid Connector Configuration",
				fmt.Sprintf("The data-plane refused the configuration: %s", problem.Message))
			continue
		}
		diags.AddAttributeError(attributePath, fmt.Sprintf("Invalid Connector Configuration Field %q", field),
			fmt.Sprintf("The data-plane refused %s: %s", field, problem.Message))
	}
}

// configurationAttributePath is the attribute a configuration field was set in:
// json_configuration when the deprecated string is used, the key of
// sensitive_configuration that holds it, else configuration.
func configurationAttributePath(model *connectorResourceModel, location []string) path.Path {
	if model == nil {
		return path.Root(attrConfiguration)
	}
	if !model.JsonConfiguration.IsNull() {
		return path.Root(attrJSONConfiguration)
	}
	if len(location) > 0 && !model.SensitiveConfiguration.IsNull() && !model.SensitiveConfiguration.IsUnknown() {
		if _, ok := model.SensitiveConfiguration.Elements()[location[0]]; ok {
			return path.Root(attrSensitiveConfiguration).AtMapKey(location[0])
		}
	}
	return path.Root(attrConfiguration)
}
