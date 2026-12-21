package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

// Drift of a connector's configuration.
//
// The data-plane's answer cannot be compared with the configuration: it fills
// in defaults, adds keys of its own and redacts credentials. It is compared
// with what the data-plane itself answered right after Terraform last wrote the
// configuration, kept (as hashes) in the resource's private state. A field that
// moved since then was changed outside Terraform, and only that field is
// written into the state, where the next plan shows it.

const (
	// connectorBaselineKey is the private state key of the connectorBaseline.
	connectorBaselineKey = "connector_configuration_baseline"

	// redactedValue is what the data-plane answers in place of a credential.
	redactedValue = "<redacted>"

	configAutoAddTables = "auto_add_tables"
)

// connectorBaseline is the configuration the data-plane held when Terraform
// last wrote or refreshed it.
type connectorBaseline struct {
	// ConfigHash is the data-plane's config_hash: unchanged, nothing drifted.
	ConfigHash string `json:"config_hash,omitempty"`
	// Fields maps the path of each configuration field to the hash of its value.
	Fields map[string]string `json:"fields"`
	// Tables is the source's table list, compared as a set.
	Tables []string `json:"tables,omitempty"`
	// WriteOnlyKeys are the keys sent through sensitive_configuration_wo, which
	// neither plan nor state holds: they must never be read into the state.
	WriteOnlyKeys []string `json:"write_only_keys,omitempty"`
}

// privateState is the part of the framework's private state used here (its
// type is internal to the framework).
type privateState interface {
	GetKey(ctx context.Context, key string) ([]byte, diag.Diagnostics)
	SetKey(ctx context.Context, key string, value []byte) diag.Diagnostics
}

func newConnectorBaseline(connector *client.ConnectorRead, writeOnlyKeys []string) *connectorBaseline {
	fields := map[string]string{}
	for fieldPath, value := range configurationFields(connector.JsonConfiguration) {
		fields[fieldPath] = hashJSON(value)
	}
	return &connectorBaseline{
		ConfigHash:    connector.ConfigHash,
		Fields:        fields,
		Tables:        splitTables(connector.JsonConfiguration[tablesKey(connector)]),
		WriteOnlyKeys: writeOnlyKeys,
	}
}

func (b *connectorBaseline) save(ctx context.Context, private privateState) diag.Diagnostics {
	raw, err := json.Marshal(b)
	if err != nil {
		var diags diag.Diagnostics
		diags.AddError("Error Saving Connector Baseline", err.Error())
		return diags
	}
	return private.SetKey(ctx, connectorBaselineKey, raw)
}

// loadConnectorBaseline returns nil when there is no usable baseline: after an
// import, or for a state written by a provider version that kept none.
func loadConnectorBaseline(ctx context.Context, private privateState) (*connectorBaseline, diag.Diagnostics) {
	raw, diags := private.GetKey(ctx, connectorBaselineKey)
	if diags.HasError() || len(raw) == 0 {
		return nil, diags
	}
	var baseline connectorBaseline
	if err := json.Unmarshal(raw, &baseline); err != nil || baseline.Fields == nil {
		return nil, diags
	}
	return &baseline, diags
}

// fieldChange is one configuration field changed outside Terraform.
type fieldChange struct {
	path    []string
	value   any
	removed bool
}

// refreshConfiguration writes into model the configuration fields changed on
// the data-plane since baseline, and leaves everything else as configured.
func refreshConfiguration(ctx context.Context, model *connectorResourceModel, connector *client.ConnectorRead, baseline *connectorBaseline) diag.Diagnostics {
	var diags diag.Diagnostics
	if baseline.ConfigHash != "" && baseline.ConfigHash == connector.ConfigHash {
		return diags
	}

	configured, ok := configuredValue(ctx, model)
	if !ok {
		return diags
	}
	configuredJSON, err := terraformValueToJSON(ctx, configured)
	if err != nil {
		return diags
	}
	configuredFields, ok := configuredJSON.(map[string]any)
	if !ok {
		return diags
	}

	// auto_add_tables is compared like the rest, then written to its own
	// attribute unless the configuration object holds it.
	_, inConfiguration := configuredFields[configAutoAddTables]
	ownAttribute := !inConfiguration && model.JsonConfiguration.IsNull()
	block, err := autoAddTablesToJSON(ctx, model.AutoAddTables)
	if err != nil {
		return diags
	}
	if block != nil {
		configuredFields[configAutoAddTables] = block
	}

	changes := configurationChanges(model, configuredFields, connector, baseline)
	if len(changes) == 0 {
		return diags
	}
	names := make([]string, 0, len(changes))
	stored := jsonToTerraform(ctx, map[string]any{configAutoAddTables: block}, nil)
	blockChanged := false
	for _, change := range changes {
		names = append(names, strings.Join(change.path, "."))
		if ownAttribute && change.path[0] == configAutoAddTables {
			blockChanged = true
			if change.removed {
				stored = removeField(ctx, stored, change.path)
			} else {
				stored = setField(ctx, stored, change.path, change.value)
			}
			continue
		}
		if change.removed {
			configured = removeField(ctx, configured, change.path)
		} else {
			configured = setField(ctx, configured, change.path, change.value)
		}
	}
	tflog.Info(ctx, "Connector configuration changed outside Terraform",
		map[string]any{"id": connector.ID, "fields": names})

	if blockChanged {
		value, err := terraformValueToJSON(ctx, stored)
		if err != nil {
			diags.AddError("Error Reading Connector Configuration", err.Error())
			return diags
		}
		root, _ := value.(map[string]any)
		current, ok := root[configAutoAddTables].(map[string]any)
		if ok && !isBlank(connector.JsonConfiguration[configAutoAddTables]) {
			model.AutoAddTables = autoAddTablesFromJSON(ctx, current, model.AutoAddTables)
		} else {
			model.AutoAddTables = types.ObjectNull(autoAddTablesAttrTypes)
		}
	}
	if model.JsonConfiguration.IsNull() {
		model.Configuration = types.DynamicValue(configured)
		return diags
	}
	value, err := terraformValueToJSON(ctx, configured)
	if err == nil {
		var raw []byte
		if raw, err = json.Marshal(value); err == nil {
			model.JsonConfiguration = types.StringValue(string(raw))
		}
	}
	if err != nil {
		diags.AddError("Error Reading Connector Configuration", err.Error())
	}
	return diags
}

// configuredValue is the configuration held in the state, as an object or map,
// whichever attribute carries it.
func configuredValue(ctx context.Context, model *connectorResourceModel) (attr.Value, bool) {
	if !model.JsonConfiguration.IsNull() {
		var config map[string]any
		if err := json.Unmarshal([]byte(model.JsonConfiguration.ValueString()), &config); err != nil {
			return nil, false
		}
		return jsonToTerraform(ctx, config, nil), true
	}
	if model.Configuration.IsNull() || model.Configuration.UnderlyingValue() == nil {
		return nil, false
	}
	return model.Configuration.UnderlyingValue(), true
}

// configurationChanges lists the fields that moved since baseline: removals
// first, so a field that became an object is dropped before its parts are set.
func configurationChanges(model *connectorResourceModel, configured map[string]any, connector *client.ConnectorRead, baseline *connectorBaseline) []fieldChange {
	current := configurationFields(connector.JsonConfiguration)
	configuredPaths := configurationFields(configured)
	tables := tablesKey(connector)

	ignoredKeys := map[string]bool{tables: true}
	for _, source := range secretAttributes(model) {
		for key := range source.value.Elements() {
			ignoredKeys[key] = true
		}
	}
	for _, key := range baseline.WriteOnlyKeys {
		ignoredKeys[key] = true
	}
	// A baseline adopted from the server does not know the write-only keys: only
	// what the configuration itself sets is then safe to read back.
	configuredOnly := !model.SensitiveConfigurationWOVersion.IsNull() && len(baseline.WriteOnlyKeys) == 0

	ignored := func(fieldPath string) bool {
		segments := splitFieldPath(fieldPath)
		root := segments[0]
		if ignoredKeys[root] {
			return true
		}
		if _, ok := configured[root]; ok {
			_, set := configuredPaths[fieldPath]
			return !set && isServerManaged(segments)
		}
		return configuredOnly || isServerManaged(segments)
	}

	var removed, set []fieldChange
	for fieldPath := range baseline.Fields {
		if _, still := current[fieldPath]; !still && !ignored(fieldPath) {
			removed = append(removed, fieldChange{path: splitFieldPath(fieldPath), removed: true})
		}
	}
	for fieldPath, value := range current {
		known, existed := baseline.Fields[fieldPath]
		if (existed && known == hashJSON(value)) || value == redactedValue || ignored(fieldPath) {
			continue
		}
		configuredValue, isConfigured := configuredPaths[fieldPath]
		if isConfigured && hashJSON(configuredValue) == hashJSON(value) {
			continue
		}
		// The UI's form saves the options left blank: not a change.
		if !isConfigured && !existed && isBlank(value) {
			continue
		}
		set = append(set, fieldChange{path: splitFieldPath(fieldPath), value: value})
	}
	if !followsNewTables(connector.JsonConfiguration) {
		if change := tablesChange(configured, tables, splitTables(connector.JsonConfiguration[tables]), baseline.Tables); change != nil {
			set = append(set, *change)
		}
	}

	for _, changes := range [][]fieldChange{removed, set} {
		sort.Slice(changes, func(i, j int) bool {
			return joinFieldPath(changes[i].path) < joinFieldPath(changes[j].path)
		})
	}
	return append(removed, set...)
}

// tablesChange reports the configured tables removed on the data-plane. A
// table added there is not drift: the data-plane never drops a table on update
// (removing one means deleting its datamodel), so no apply could undo it.
func tablesChange(configured map[string]any, key string, current, baseline []string) *fieldChange {
	listed, ok := configured[key].(string)
	if !ok {
		return nil
	}
	currentSet, baselineSet := stringSet(current), stringSet(baseline)
	var kept []string
	lost := false
	for _, table := range splitTables(listed) {
		if baselineSet[table] && !currentSet[table] {
			lost = true
			continue
		}
		kept = append(kept, table)
	}
	if !lost {
		return nil
	}
	return &fieldChange{path: []string{key}, value: strings.Join(kept, ",")}
}

// isServerManaged reports a field the data-plane writes on its own, which is
// drift only when the configuration sets it.
func isServerManaged(segments []string) bool {
	switch segments[0] {
	case "type", "configuration":
		// Derived from the other fields by the data-plane for DLT-based sources.
		return true
	case configAutoAddTables:
		return len(segments) > 1 && segments[1] == "manually_excluded"
	}
	return strings.HasPrefix(segments[0], "_")
}

// tablesKey is the configuration key holding a source's comma-separated table
// (or topic) list.
func tablesKey(connector *client.ConnectorRead) string {
	if connector.TopicsConfigKey != "" {
		return connector.TopicsConfigKey
	}
	return "whitelist"
}

func splitTables(value any) []string {
	list, _ := value.(string)
	var tables []string
	for _, table := range strings.Split(list, ",") {
		if table = strings.TrimSpace(table); table != "" {
			tables = append(tables, table)
		}
	}
	return tables
}

func stringSet(values []string) map[string]bool {
	set := make(map[string]bool, len(values))
	for _, value := range values {
		set[value] = true
	}
	return set
}

func isBlank(value any) bool {
	switch v := value.(type) {
	case nil:
		return true
	case string:
		return v == ""
	case []any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	}
	return false
}

// configurationFields flattens a configuration to its fields, keyed by JSON
// pointer. Nested objects are walked; a list, or an empty object, is one field.
func configurationFields(config map[string]any) map[string]any {
	fields := map[string]any{}
	var walk func(prefix []string, object map[string]any)
	walk = func(prefix []string, object map[string]any) {
		for key, value := range object {
			fieldPath := append(append([]string{}, prefix...), key)
			if nested, ok := value.(map[string]any); ok && len(nested) > 0 {
				walk(fieldPath, nested)
				continue
			}
			fields[joinFieldPath(fieldPath)] = value
		}
	}
	walk(nil, config)
	return fields
}

var (
	fieldPathEscaper   = strings.NewReplacer("~", "~0", "/", "~1")
	fieldPathUnescaper = strings.NewReplacer("~1", "/", "~0", "~")
)

func joinFieldPath(segments []string) string {
	escaped := make([]string, len(segments))
	for i, segment := range segments {
		escaped[i] = fieldPathEscaper.Replace(segment)
	}
	return strings.Join(escaped, "/")
}

func splitFieldPath(fieldPath string) []string {
	segments := strings.Split(fieldPath, "/")
	for i, segment := range segments {
		segments[i] = fieldPathUnescaper.Replace(segment)
	}
	return segments
}

// hashJSON hashes a value by its JSON meaning: key order and the spelling of a
// number (446, 446.0) do not count.
func hashJSON(value any) string {
	raw, err := json.Marshal(value)
	if err == nil {
		var plain any
		if err = json.Unmarshal(raw, &plain); err == nil {
			if canonical, err := json.Marshal(plain); err == nil {
				raw = canonical
			}
		}
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// setField returns container (an object or map) with the field at fieldPath
// set to value, creating the objects on the way. Every other field keeps its
// Terraform type, so it does not show in the plan.
func setField(ctx context.Context, container attr.Value, fieldPath []string, value any) attr.Value {
	fields := containerFields(container)
	child := fields[fieldPath[0]]
	if len(fieldPath) == 1 {
		fields[fieldPath[0]] = jsonToTerraform(ctx, value, child)
	} else {
		fields[fieldPath[0]] = setField(ctx, child, fieldPath[1:], value)
	}
	return rebuildContainer(ctx, container, fields)
}

// removeField returns container without the field at fieldPath, nor the
// objects that removal leaves empty.
func removeField(ctx context.Context, container attr.Value, fieldPath []string) attr.Value {
	fields := containerFields(container)
	child, ok := fields[fieldPath[0]]
	if !ok {
		return container
	}
	if len(fieldPath) > 1 {
		if len(containerFields(child)) == 0 {
			return container
		}
		child = removeField(ctx, child, fieldPath[1:])
		if len(containerFields(child)) > 0 {
			fields[fieldPath[0]] = child
			return rebuildContainer(ctx, container, fields)
		}
	}
	delete(fields, fieldPath[0])
	return rebuildContainer(ctx, container, fields)
}

// containerFields copies the fields of an object or map; empty for any other value.
func containerFields(value attr.Value) map[string]attr.Value {
	var elements map[string]attr.Value
	switch v := value.(type) {
	case basetypes.DynamicValue:
		return containerFields(v.UnderlyingValue())
	case basetypes.ObjectValue:
		elements = v.Attributes()
	case basetypes.MapValue:
		elements = v.Elements()
	}
	fields := make(map[string]attr.Value, len(elements))
	for key, element := range elements {
		fields[key] = element
	}
	return fields
}

// rebuildContainer keeps a map a map when its elements still share its type.
func rebuildContainer(ctx context.Context, original attr.Value, fields map[string]attr.Value) attr.Value {
	if m, ok := original.(basetypes.MapValue); ok {
		if rebuilt, diags := types.MapValue(m.ElementType(ctx), fields); !diags.HasError() {
			return rebuilt
		}
	}
	return objectOf(ctx, fields)
}

func objectOf(ctx context.Context, fields map[string]attr.Value) attr.Value {
	attributeTypes := make(map[string]attr.Type, len(fields))
	for key, field := range fields {
		attributeTypes[key] = field.Type(ctx)
	}
	return types.ObjectValueMust(attributeTypes, fields)
}

// jsonToTerraform converts a decoded JSON value to the Terraform value HCL
// writes for it (objects, tuples, numbers). like, when set, is the value it
// replaces: its collection types are kept where the new value fits them, so a
// value set back to what it was compares equal.
func jsonToTerraform(ctx context.Context, value any, like attr.Value) attr.Value {
	if dynamic, ok := like.(basetypes.DynamicValue); ok {
		like = dynamic.UnderlyingValue()
	}
	switch v := value.(type) {
	case nil:
		return types.StringNull()
	case string:
		return types.StringValue(v)
	case bool:
		return types.BoolValue(v)
	case float64:
		// From its decimal spelling, at Terraform's precision: 0.1 as a float64
		// is not the 0.1 of the configuration.
		number, _, err := big.ParseFloat(strconv.FormatFloat(v, 'g', -1, 64), 10, 512, big.ToNearestEven)
		if err != nil {
			number = big.NewFloat(v)
		}
		return types.NumberValue(number)
	case map[string]any:
		previous := containerFields(like)
		fields := make(map[string]attr.Value, len(v))
		for key, element := range v {
			fields[key] = jsonToTerraform(ctx, element, previous[key])
		}
		return rebuildContainer(ctx, like, fields)
	case []any:
		elements := make([]attr.Value, len(v))
		elementTypes := make([]attr.Type, len(v))
		for i, element := range v {
			elements[i] = jsonToTerraform(ctx, element, nil)
			elementTypes[i] = elements[i].Type(ctx)
		}
		switch collection := like.(type) {
		case basetypes.ListValue:
			if list, diags := types.ListValue(collection.ElementType(ctx), elements); !diags.HasError() {
				return list
			}
		case basetypes.SetValue:
			if set, diags := types.SetValue(collection.ElementType(ctx), elements); !diags.HasError() {
				return set
			}
		}
		return types.TupleValueMust(elementTypes, elements)
	default:
		return types.StringNull()
	}
}
