package provider

import (
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

// The subscription's mapper, written as `mapper` blocks (one per destination
// column, with its transformation), or as raw JSON in `smt_config`; and its
// Iceberg table options. The data-plane stores the mapper as a list of
// MapperColumnConfig (smt_functions_schemas.py).

type mapperColumnModel struct {
	Key           types.String       `tfsdk:"key"`
	Path          types.String       `tfsdk:"path"`
	Static        types.String       `tfsdk:"static"`
	StaticOn      types.String       `tfsdk:"static_on"`
	Cast          types.String       `tfsdk:"cast"`
	CastFormat    types.String       `tfsdk:"cast_format"`
	PrimaryKey    types.Bool         `tfsdk:"primary_key"`
	Nullable      types.Bool         `tfsdk:"nullable"`
	Partition     types.Bool         `tfsdk:"partition"`
	Concatenate   []concatenateModel `tfsdk:"concatenate"`
	HashMethod    types.String       `tfsdk:"hash_method"`
	EncryptMethod types.String       `tfsdk:"encrypt_method"`
	EncryptKey    types.String       `tfsdk:"encrypt_key"`
}

type concatenateModel struct {
	Path   types.String `tfsdk:"path"`
	Static types.String `tfsdk:"static"`
}

type icebergModel struct {
	MetadataColumns types.Bool              `tfsdk:"metadata_columns"`
	FormatVersion   types.Int64             `tfsdk:"format_version"`
	Partition       []icebergPartitionModel `tfsdk:"partition"`
	TableProperties map[string]string       `tfsdk:"table_properties"`
}

type icebergPartitionModel struct {
	Column    types.String `tfsdk:"column"`
	Transform types.String `tfsdk:"transform"`
}

var mapperCasts = []string{"string", "int", "long", "float", "double", "decimal", "bool", "date", "datetime", "time"}

func mapperBlock() schema.ListNestedBlock {
	return schema.ListNestedBlock{
		Description: "One destination column of the subscription's mapper, in order. Each column takes its " +
			"value from `path` (a field of the source record), a `static` value, or `concatenate`d parts, " +
			"and may transform it on the way (`cast`, `hash_method`, `encrypt_method`). Without any " +
			"`mapper` block the subscription delivers the source columns as they are. Conflicts with " +
			"`smt_config`.",
		NestedObject: schema.NestedBlockObject{
			Attributes: map[string]schema.Attribute{
				"key": schema.StringAttribute{
					Description: "The destination column name.",
					Required:    true,
				},
				"path": schema.StringAttribute{
					Description: "The source field the value is read from, e.g. `ORDER_ID` or `customer.email`.",
					Optional:    true,
				},
				"static": schema.StringAttribute{
					Description: "A constant value, used when neither `path` nor `concatenate` supplies one.",
					Optional:    true,
				},
				"static_on": schema.StringAttribute{
					Description: "When an upsert target writes `static`: `always` (default) or `create` only. " +
						"Honoured by the HubSpot target only.",
					Optional:   true,
					Validators: []validator.String{stringvalidator.OneOf("always", "create")},
				},
				"cast": schema.StringAttribute{
					Description: "Cast the value to one of: string, int, long, float, double, decimal, bool, date, " +
						"datetime, time.",
					Optional:   true,
					Validators: []validator.String{stringvalidator.OneOf(mapperCasts...)},
				},
				"cast_format": schema.StringAttribute{
					Description: "For a date or time cast, its strftime pattern; for a decimal cast, `p,s` " +
						"(default `38,9`).",
					Optional: true,
				},
				"primary_key": schema.BoolAttribute{
					Description: "Whether the column is part of the destination's key. Defaults to false.",
					Optional:    true,
				},
				"nullable": schema.BoolAttribute{
					Description: "Whether the destination column accepts nulls. Defaults to true.",
					Optional:    true,
				},
				"partition": schema.BoolAttribute{
					Description: "BigQuery targets only: partition the created history table on this column.",
					Optional:    true,
				},
				"concatenate": schema.ListNestedAttribute{
					Description: "Build the value by concatenating these parts, each a source `path` or a `static` string.",
					Optional:    true,
					NestedObject: schema.NestedAttributeObject{
						Attributes: map[string]schema.Attribute{
							"path":   schema.StringAttribute{Description: "A source field.", Optional: true},
							"static": schema.StringAttribute{Description: "A constant string.", Optional: true},
						},
					},
				},
				"hash_method": schema.StringAttribute{
					Description: "Hash the value: md5, sha256 or sha512.",
					Optional:    true,
					Validators:  []validator.String{stringvalidator.OneOf("md5", "sha256", "sha512")},
				},
				"encrypt_method": schema.StringAttribute{
					Description: "Encrypt the value: aes-256-gcm. Requires `encrypt_key`.",
					Optional:    true,
					Validators:  []validator.String{stringvalidator.OneOf("aes-256-gcm")},
				},
				"encrypt_key": schema.StringAttribute{
					Description: "The encryption passphrase. The data-plane never reads it back; `<redacted>` keeps the stored key.",
					Optional:    true,
					Sensitive:   true,
				},
			},
		},
	}
}

func icebergAttribute() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Description: "Iceberg targets only: the table's metadata columns and creation options. Creation " +
			"options (`format_version`, `partition`, `table_properties`) only apply to a table the target " +
			"has not created yet. Left unset, the data-plane's defaults apply and are not tracked.",
		Optional: true,
		Attributes: map[string]schema.Attribute{
			"metadata_columns": schema.BoolAttribute{
				Description: "Add __kafka_partition, __kafka_offset, __kafka_timestamp and __ingested_at to every " +
					"row. On for a new subscription.",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
			},
			"format_version": schema.Int64Attribute{
				Description: "Iceberg format version the table is created in: 2 or 3. The target connector's default when unset.",
				Optional:    true,
				Validators:  []validator.Int64{int64validator.OneOf(2, 3)},
			},
			"partition": schema.ListNestedAttribute{
				Description: "The table's partition spec, in order.",
				Optional:    true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"column": schema.StringAttribute{Description: "The source column.", Required: true},
						"transform": schema.StringAttribute{
							Description: "identity, year, month, day, hour, bucket[N] or truncate[W].",
							Required:    true,
						},
					},
				},
			},
			"table_properties": schema.MapAttribute{
				Description: "Table properties, merged over the target connector's defaults when the table is created.",
				Optional:    true,
				ElementType: types.StringType,
			},
		},
	}
}

// mapperFromModel converts the `mapper` blocks to the client shape.
func mapperFromModel(cols []mapperColumnModel) []client.MapperColumn {
	out := make([]client.MapperColumn, 0, len(cols))
	for _, c := range cols {
		col := client.MapperColumn{
			Key:           c.Key.ValueString(),
			Path:          c.Path.ValueString(),
			Static:        c.Static.ValueString(),
			StaticOn:      c.StaticOn.ValueString(),
			Cast:          strPtrOrNil(c.Cast),
			CastFormat:    strPtrOrNil(c.CastFormat),
			PrimaryKey:    c.PrimaryKey.ValueBool(),
			Nullable:      boolPtrOrNil(c.Nullable),
			Partition:     boolPtrOrNil(c.Partition),
			HashMethod:    strPtrOrNil(c.HashMethod),
			EncryptMethod: strPtrOrNil(c.EncryptMethod),
			EncryptKey:    strPtrOrNil(c.EncryptKey),
		}
		for _, part := range c.Concatenate {
			col.ConcatenateFields = append(col.ConcatenateFields, client.ConcatenateField{
				Path:   part.Path.ValueString(),
				Static: part.Static.ValueString(),
			})
		}
		out = append(out, col)
	}
	return out
}

// mapperToModel converts a mapper read from the data-plane to `mapper`
// blocks, leaving every default unset so the blocks read as one would write
// them. An encryption key, which reads back redacted, is taken from prior when
// it has a column of the same key.
func mapperToModel(cols []client.MapperColumn, prior []mapperColumnModel) []mapperColumnModel {
	// An empty list, as Terraform reads a configuration without any mapper block.
	out := make([]mapperColumnModel, 0, len(cols))
	priorKeys := map[string]types.String{}
	for _, p := range prior {
		priorKeys[p.Key.ValueString()] = p.EncryptKey
	}
	for _, c := range cols {
		m := mapperColumnModel{
			Key:           types.StringValue(c.Key),
			Path:          strOrNull(c.Path),
			Static:        strOrNull(c.Static),
			StaticOn:      types.StringNull(),
			Cast:          strPtrOrNull(c.Cast),
			CastFormat:    strPtrOrNull(c.CastFormat),
			PrimaryKey:    types.BoolNull(),
			Nullable:      types.BoolNull(),
			Partition:     types.BoolNull(),
			HashMethod:    strPtrOrNull(c.HashMethod),
			EncryptMethod: strPtrOrNull(c.EncryptMethod),
			EncryptKey:    strPtrOrNull(c.EncryptKey),
		}
		if c.StaticOn != "" && c.StaticOn != "always" {
			m.StaticOn = types.StringValue(c.StaticOn)
		}
		if c.PrimaryKey {
			m.PrimaryKey = types.BoolValue(true)
		}
		if c.Nullable != nil && !*c.Nullable {
			m.Nullable = types.BoolValue(false)
		}
		if c.Partition != nil && *c.Partition {
			m.Partition = types.BoolValue(true)
		}
		for _, part := range c.ConcatenateFields {
			m.Concatenate = append(m.Concatenate, concatenateModel{
				Path:   strOrNull(part.Path),
				Static: strOrNull(part.Static),
			})
		}
		if key, ok := priorKeys[c.Key]; ok && !key.IsNull() && !key.IsUnknown() {
			m.EncryptKey = key
		}
		out = append(out, m)
	}
	return out
}

// mapperToJSON returns the request shape of a mapper.
func mapperToJSON(cols []client.MapperColumn) ([]map[string]any, error) {
	raw, err := json.Marshal(cols)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// mapperFromJSON decodes a mapper as the data-plane reads it back, or as
// smt_config spells it.
func mapperFromJSON(raw []map[string]any) ([]client.MapperColumn, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var out []client.MapperColumn
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("not a list of mapper columns: %w", err)
	}
	return out, nil
}

// sameMapper reports whether two mappers configure the same columns, defaults
// applied and encryption keys left out (the data-plane reads them back
// redacted).
func sameMapper(a, b []client.MapperColumn) bool {
	return reflect.DeepEqual(normalizeMapper(a), normalizeMapper(b))
}

func normalizeMapper(cols []client.MapperColumn) []client.MapperColumn {
	out := make([]client.MapperColumn, 0, len(cols))
	t, f := true, false
	for _, c := range cols {
		if c.StaticOn == "" {
			c.StaticOn = "always"
		}
		if c.Nullable == nil {
			c.Nullable = &t
		}
		if c.Partition == nil {
			c.Partition = &f
		}
		c.Cast = emptyToNil(c.Cast)
		c.CastFormat = emptyToNil(c.CastFormat)
		c.HashMethod = emptyToNil(c.HashMethod)
		c.EncryptMethod = emptyToNil(c.EncryptMethod)
		c.EncryptKey = nil
		if len(c.ConcatenateFields) == 0 {
			c.ConcatenateFields = nil
		}
		out = append(out, c)
	}
	return out
}

// icebergFromModel returns the PATCH body of the `iceberg` attribute.
func icebergFromModel(m *icebergModel) *client.IcebergOptions {
	if m == nil {
		return nil
	}
	opts := &client.IcebergOptions{
		MetadataColumns: boolPtrOrNil(m.MetadataColumns),
		PartitionSpec:   []client.IcebergPartitionField{},
		TableProperties: map[string]string{},
	}
	if !m.FormatVersion.IsNull() && !m.FormatVersion.IsUnknown() {
		v := m.FormatVersion.ValueInt64()
		opts.FormatVersion = &v
	}
	for _, p := range m.Partition {
		opts.PartitionSpec = append(opts.PartitionSpec, client.IcebergPartitionField{
			Column:    p.Column.ValueString(),
			Transform: p.Transform.ValueString(),
		})
	}
	for k, v := range m.TableProperties {
		opts.TableProperties[k] = v
	}
	return opts
}

// sameIceberg reports whether the configured options match what the
// data-plane stores. An unknown metadata_columns matches anything.
func sameIceberg(m *icebergModel, got *client.IcebergOptions) bool {
	want := icebergFromModel(m)
	if got == nil {
		got = &client.IcebergOptions{}
	}
	if want.MetadataColumns != nil && (got.MetadataColumns == nil || *got.MetadataColumns != *want.MetadataColumns) {
		return false
	}
	if !reflect.DeepEqual(want.FormatVersion, got.FormatVersion) {
		return false
	}
	if len(want.PartitionSpec) != len(got.PartitionSpec) || len(want.TableProperties) != len(got.TableProperties) {
		return false
	}
	for i := range want.PartitionSpec {
		if want.PartitionSpec[i] != got.PartitionSpec[i] {
			return false
		}
	}
	for k, v := range want.TableProperties {
		if got.TableProperties[k] != v {
			return false
		}
	}
	return true
}

// icebergToModel returns the `iceberg` attribute as the data-plane stores it.
// prior keeps an empty list or map spelled as configured ([] or {} rather
// than null).
func icebergToModel(got *client.IcebergOptions, prior *icebergModel) *icebergModel {
	m := &icebergModel{MetadataColumns: types.BoolValue(false), FormatVersion: types.Int64Null()}
	if got == nil {
		return m
	}
	if got.MetadataColumns != nil {
		m.MetadataColumns = types.BoolValue(*got.MetadataColumns)
	}
	if got.FormatVersion != nil {
		m.FormatVersion = types.Int64Value(*got.FormatVersion)
	}
	for _, p := range got.PartitionSpec {
		m.Partition = append(m.Partition, icebergPartitionModel{
			Column:    types.StringValue(p.Column),
			Transform: types.StringValue(p.Transform),
		})
	}
	if len(got.TableProperties) > 0 {
		m.TableProperties = got.TableProperties
	}
	if prior != nil {
		if m.Partition == nil && prior.Partition != nil {
			m.Partition = []icebergPartitionModel{}
		}
		if m.TableProperties == nil && prior.TableProperties != nil {
			m.TableProperties = map[string]string{}
		}
	}
	return m
}

func strPtrOrNil(s types.String) *string {
	if s.IsNull() || s.IsUnknown() {
		return nil
	}
	v := s.ValueString()
	return &v
}

func boolPtrOrNil(b types.Bool) *bool {
	if b.IsNull() || b.IsUnknown() {
		return nil
	}
	v := b.ValueBool()
	return &v
}

func strOrNull(s string) types.String {
	if s == "" {
		return types.StringNull()
	}
	return types.StringValue(s)
}

func strPtrOrNull(s *string) types.String {
	if s == nil || *s == "" {
		return types.StringNull()
	}
	return types.StringValue(*s)
}

func emptyToNil(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return s
}
