package provider

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

// importConfiguration fills the configuration attributes of a connector that
// was just imported from what the data-plane stores, so that `terraform plan
// -generate-config-out` writes a configuration that plans no change.
//
// References to Kubernetes Secrets become secret_refs. An inline credential
// cannot be read back: "<redacted>" stands for it in configuration, which the
// data-plane takes as "keep the stored value".
func importConfiguration(ctx context.Context, model *connectorResourceModel, connector *client.ConnectorRead) diag.Diagnostics {
	var diags diag.Diagnostics
	fields := map[string]any{}
	refs := map[string]attr.Value{}
	for key, value := range connector.JsonConfiguration {
		if isServerManaged([]string{key}) && !isGenericDLT(connector, key) {
			continue
		}
		if key == tablesKey(connector) && followsNewTables(connector.JsonConfiguration) {
			continue // grows on its own: listing it would only freeze today's tables
		}
		if ref, ok := secretRefFromJSON(value); ok {
			refs[key] = ref
			continue
		}
		if value, keep := withoutBlanks(key, value); keep {
			if block, ok := value.(map[string]any); ok && key == configAutoAddTables {
				model.AutoAddTables = autoAddTablesFromJSON(ctx, block, model.AutoAddTables)
				continue
			}
			fields[key] = value
		}
	}

	model.Configuration = types.DynamicValue(jsonToTerraform(ctx, fields, nil))
	if len(refs) > 0 {
		var d diag.Diagnostics
		model.SecretRefs, d = types.MapValue(types.ObjectType{AttrTypes: secretRefAttrTypes}, refs)
		diags.Append(d...)
	}

	if secrets := redactedFields(fields); len(secrets) > 0 {
		diags.AddWarning("Connector Credentials Not Imported", fmt.Sprintf(
			"The data-plane does not read back the credentials of connector %q: %s. They are imported as %q in "+
				"configuration, which keeps the stored value. To manage them in Terraform, or to create this "+
				"connector elsewhere, remove them from configuration and set them in secret_refs, "+
				"sensitive_configuration_wo or sensitive_configuration.",
			connector.Name, strings.Join(secrets, ", "), redactedValue))
	}
	return diags
}

// isGenericDLT reports the keys a DLT_SOURCE takes from its user, which the
// data-plane derives for every other DLT-based type.
func isGenericDLT(connector *client.ConnectorRead, key string) bool {
	return connector.ConnectorType == "DLT_SOURCE" && !strings.HasPrefix(key, "_")
}

// secretRefFromJSON reads a {"valueFrom": {"secretName": ..., "key": ...}} block.
func secretRefFromJSON(value any) (attr.Value, bool) {
	block, ok := value.(map[string]any)
	if !ok || len(block) != 1 {
		return nil, false
	}
	from, ok := block["valueFrom"].(map[string]any)
	if !ok || len(from) != 2 {
		return nil, false
	}
	name, hasName := from["secretName"].(string)
	key, hasKey := from["key"].(string)
	if !hasName || !hasKey {
		return nil, false
	}
	return types.ObjectValueMust(secretRefAttrTypes, map[string]attr.Value{
		"name": types.StringValue(name), "key": types.StringValue(key),
	}), true
}

// withoutBlanks drops the options stored blank (null, "", [] or {}), which the
// UI's form saves for every field left empty, and the server-managed part of
// auto_add_tables.
func withoutBlanks(key string, value any) (any, bool) {
	if isBlank(value) {
		return nil, false
	}
	object, ok := value.(map[string]any)
	if !ok {
		return value, true
	}
	kept := map[string]any{}
	for name, element := range object {
		if isServerManaged([]string{key, name}) {
			continue
		}
		if element, keep := withoutBlanks("", element); keep {
			kept[name] = element
		}
	}
	return kept, len(kept) > 0
}

// redactedFields lists the fields holding a redacted credential.
func redactedFields(config map[string]any) []string {
	var names []string
	for fieldPath, value := range configurationFields(config) {
		if value == redactedValue {
			names = append(names, strings.Join(splitFieldPath(fieldPath), "."))
		}
	}
	sort.Strings(names)
	return names
}
