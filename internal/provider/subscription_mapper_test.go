package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

func sp(s string) *string { return &s }

func TestMatchDatamodel(t *testing.T) {
	dms := []client.DataModelSummary{
		{ID: "dm-orders", SourceSchema: sp("MYLIB"), SourceTable: sp("ORDERS")},
		{ID: "dm-cust-a", SourceSchema: sp("MYLIB"), SourceTable: sp("CUSTOMERS")},
		{ID: "dm-cust-b", SourceSchema: sp("ARCHIVE"), SourceTable: sp("CUSTOMERS")},
		{ID: "dm-mongo", SourceTable: sp("orders_mongo")},
		{ID: "dm-kafka"},
	}

	for _, tc := range []struct{ table, schema, want string }{
		{"ORDERS", "", "dm-orders"},
		{"orders", "", "dm-orders"}, // case-insensitive fallback
		{"CUSTOMERS", "ARCHIVE", "dm-cust-b"},
		{"customers", "mylib", "dm-cust-a"},
		{"orders_mongo", "", "dm-mongo"}, // no schema at all
	} {
		dm, err := matchDatamodel(dms, tc.table, tc.schema)
		if err != nil || dm.ID != tc.want {
			t.Errorf("matchDatamodel(%q, %q) = (%v, %v), want %s", tc.table, tc.schema, dm, err, tc.want)
		}
	}

	if _, err := matchDatamodel(dms, "CUSTOMERS", ""); err == nil || !strings.Contains(err.Error(), "ARCHIVE, MYLIB") {
		t.Errorf("expected an ambiguity error naming the schemas, got %v", err)
	}
	if _, err := matchDatamodel(dms, "INVOICES", ""); err == nil || !strings.Contains(err.Error(), "MYLIB.ORDERS") {
		t.Errorf("expected a not-found error listing the captured tables, got %v", err)
	}
	if _, err := matchDatamodel(nil, "INVOICES", "MYLIB"); err == nil || !strings.Contains(err.Error(), "captures no table") {
		t.Errorf("expected a no-table error, got %v", err)
	}
}

func TestMapperRoundTrip(t *testing.T) {
	cols := []mapperColumnModel{
		{
			Key: types.StringValue("ORDER_ID"), Path: types.StringValue("ORDER_ID"),
			Cast: types.StringValue("long"), PrimaryKey: types.BoolValue(true), Nullable: types.BoolValue(false),
		},
		{
			Key: types.StringValue("EMAIL_HASH"), Path: types.StringValue("EMAIL"),
			HashMethod: types.StringValue("sha256"),
		},
		{
			Key: types.StringValue("FULL_NAME"),
			Concatenate: []concatenateModel{
				{Path: types.StringValue("FIRST"), Static: types.StringNull()},
				{Path: types.StringNull(), Static: types.StringValue(" ")},
			},
		},
		{
			Key: types.StringValue("SSN"), Path: types.StringValue("SSN"),
			EncryptMethod: types.StringValue("aes-256-gcm"), EncryptKey: types.StringValue("s3cret"),
		},
	}
	raw, err := mapperToJSON(mapperFromModel(cols))
	if err != nil {
		t.Fatal(err)
	}
	if raw[0]["key"] != "ORDER_ID" || raw[0]["cast"] != "long" || raw[0]["primary_key"] != true || raw[0]["nullable"] != false {
		t.Errorf("unexpected first column %v", raw[0])
	}
	if _, ok := raw[1]["nullable"]; ok {
		t.Errorf("an unset nullable must be left to the data-plane's default: %v", raw[1])
	}

	// The data-plane reads it back with its defaults filled in and the key redacted.
	stored := []map[string]any{}
	b, _ := json.Marshal(raw)
	_ = json.Unmarshal(b, &stored)
	for _, c := range stored {
		c["static_on"] = "always"
		if _, ok := c["nullable"]; !ok {
			c["nullable"] = true
		}
		c["partition"] = nil
		if c["encrypt_key"] != nil {
			c["encrypt_key"] = client.RedactedSecret
		}
	}
	got, err := mapperFromJSON(stored)
	if err != nil {
		t.Fatal(err)
	}
	if !sameMapper(mapperFromModel(cols), got) {
		t.Fatalf("a mapper read back with defaults and a redacted key must compare equal:\n%+v\n%+v", mapperFromModel(cols), got)
	}

	// Converted back to blocks: defaults dropped, the key taken from the prior config.
	back := mapperToModel(got, cols)
	if !back[1].Nullable.IsNull() || !back[1].StaticOn.IsNull() || !back[1].PrimaryKey.IsNull() {
		t.Errorf("defaults must read back unset: %+v", back[1])
	}
	if back[3].EncryptKey.ValueString() != "s3cret" {
		t.Errorf("expected the configured key kept, got %q", back[3].EncryptKey.ValueString())
	}
	if !sameMapper(mapperFromModel(back), got) {
		t.Error("blocks converted from a stored mapper must compare equal to it")
	}
	// Without prior config (an import), the redacted key is kept: sending it back keeps the stored key.
	if k := mapperToModel(got, nil)[3].EncryptKey.ValueString(); k != client.RedactedSecret {
		t.Errorf("expected %q on import, got %q", client.RedactedSecret, k)
	}
}

func TestRefreshMapperReportsDrift(t *testing.T) {
	model := &subscriptionResourceModel{
		SmtConfig: types.StringNull(),
		Mapper:    []mapperColumnModel{{Key: types.StringValue("ID"), Path: types.StringValue("ID")}},
	}

	// Unchanged on the data-plane: the configured blocks stay as they are.
	refreshMapper(model, &client.SubscriptionRead{SmtConfig: []map[string]any{
		{"key": "ID", "path": "ID", "static": "", "static_on": "always", "primary_key": false, "nullable": true},
	}})
	if len(model.Mapper) != 1 || model.Mapper[0].Key.ValueString() != "ID" {
		t.Fatalf("expected the mapper unchanged, got %+v", model.Mapper)
	}

	// Changed out of band: the state takes the stored mapper, so the plan shows it.
	refreshMapper(model, &client.SubscriptionRead{SmtConfig: []map[string]any{
		{"key": "ID", "path": "ID", "cast": "long"},
	}})
	if model.Mapper[0].Cast.ValueString() != "long" {
		t.Fatalf("expected the drifted cast in state, got %+v", model.Mapper)
	}

	// Cleared out of band.
	refreshMapper(model, &client.SubscriptionRead{SmtConfig: []map[string]any{}})
	if model.Mapper == nil || len(model.Mapper) != 0 {
		t.Fatalf("expected an empty mapper, got %+v", model.Mapper)
	}

	// smt_config: drift replaces the raw JSON.
	raw := &subscriptionResourceModel{SmtConfig: types.StringValue(`[{"key":"ID","path":"ID"}]`)}
	refreshMapper(raw, &client.SubscriptionRead{SmtConfig: []map[string]any{{"key": "ID", "path": "ID", "nullable": true}}})
	if raw.SmtConfig.ValueString() != `[{"key":"ID","path":"ID"}]` {
		t.Errorf("defaults alone are no drift, got %s", raw.SmtConfig.ValueString())
	}
	refreshMapper(raw, &client.SubscriptionRead{SmtConfig: []map[string]any{{"key": "ID", "path": "OTHER"}}})
	if !strings.Contains(raw.SmtConfig.ValueString(), "OTHER") {
		t.Errorf("expected the drifted smt_config, got %s", raw.SmtConfig.ValueString())
	}
}

func TestSubscriptionChanges(t *testing.T) {
	state := &subscriptionResourceModel{
		Name:               types.StringValue("a"),
		SmtConfig:          types.StringNull(),
		Mapper:             []mapperColumnModel{{Key: types.StringValue("ID"), Path: types.StringValue("ID")}},
		ConsumerID:         types.StringNull(),
		ErrorTableEnabled:  types.BoolValue(false),
		ErrorTableName:     types.StringValue(""),
		ErrorTableTargetID: types.StringNull(),
		TargetTableName:    types.StringValue("ORDERS"),
	}
	same := *state
	u, err := subscriptionChanges(&same, state)
	if err != nil || !u.IsEmpty() {
		t.Fatalf("expected no change, got %+v (%v)", u, err)
	}

	plan := *state
	plan.Mapper = nil
	plan.ErrorTableEnabled = types.BoolValue(true)
	plan.ErrorTableName = types.StringValue("ORDERS_ERRORS")
	plan.Iceberg = &icebergModel{MetadataColumns: types.BoolValue(true), FormatVersion: types.Int64Value(3)}
	u, err = subscriptionChanges(&plan, state)
	if err != nil {
		t.Fatal(err)
	}
	if u.MapperConfig == nil || len(*u.MapperConfig) != 0 {
		t.Errorf("removing every mapper block must clear the mapper, got %v", u.MapperConfig)
	}
	if u.ErrorTableEnabled == nil || !*u.ErrorTableEnabled || u.ErrorTableName == nil || *u.ErrorTableName != "ORDERS_ERRORS" {
		t.Errorf("expected the error table change, got %+v", u)
	}
	if u.Iceberg == nil || u.Iceberg.FormatVersion == nil || *u.Iceberg.FormatVersion != 3 {
		t.Errorf("expected the iceberg change, got %+v", u.Iceberg)
	}
	if u.Name != nil || u.TargetTableName != nil {
		t.Errorf("unchanged fields must not be sent: %+v", u)
	}
}

func TestCheckStoredAsPlanned(t *testing.T) {
	plan := &subscriptionResourceModel{
		TargetTableName:    types.StringValue("my orders"),
		ErrorTableName:     types.StringUnknown(),
		ErrorTableTargetID: types.StringValue("target-1"),
	}
	diags := checkStoredAsPlanned(plan, &client.SubscriptionRead{TargetTableName: "my_orders"})
	if len(diags) != 2 {
		t.Fatalf("expected two errors, got %v", diags)
	}
	if !strings.Contains(diags[0].Detail(), `"my_orders"`) || !strings.Contains(diags[1].Detail(), "Iceberg") {
		t.Errorf("unexpected details: %s / %s", diags[0].Detail(), diags[1].Detail())
	}

	ok := &subscriptionResourceModel{TargetTableName: types.StringUnknown(), ErrorTableName: types.StringNull(), ErrorTableTargetID: types.StringNull()}
	if diags := checkStoredAsPlanned(ok, &client.SubscriptionRead{TargetTableName: "ORDERS"}); diags.HasError() {
		t.Errorf("an unset value takes what the data-plane chose: %v", diags)
	}
}

func TestIcebergStateFollowsDataPlane(t *testing.T) {
	r := &subscriptionResource{}
	on := true
	v3 := int64(3)
	sub := &client.SubscriptionRead{ID: "s", Iceberg: &client.IcebergOptions{MetadataColumns: &on, FormatVersion: &v3}}

	// After an apply, an unset metadata_columns takes the data-plane's value.
	model := &subscriptionResourceModel{Iceberg: &icebergModel{MetadataColumns: types.BoolUnknown(), FormatVersion: types.Int64Value(3)}}
	r.mapToState(model, sub, false)
	if !model.Iceberg.MetadataColumns.ValueBool() {
		t.Errorf("expected metadata_columns from the data-plane, got %v", model.Iceberg.MetadataColumns)
	}

	// On a refresh, a changed format version is drift.
	model.Iceberg.FormatVersion = types.Int64Value(2)
	r.mapToState(model, sub, true)
	if model.Iceberg.FormatVersion.ValueInt64() != 3 {
		t.Errorf("expected the stored format version, got %v", model.Iceberg.FormatVersion)
	}

	// Left unset, the data-plane's defaults are not tracked.
	none := &subscriptionResourceModel{}
	r.mapToState(none, sub, true)
	if none.Iceberg != nil {
		t.Errorf("expected no iceberg in state, got %+v", none.Iceberg)
	}
}

// TestReconcileDesiredStateSkipsWhenAlreadyThere checks no start or pause is
// sent (each restarts a running target) when the subscription is already in
// the desired state.
func TestReconcileDesiredStateSkipsWhenAlreadyThere(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(client.SubscriptionRead{ID: "s1", Enabled: strings.HasSuffix(r.URL.Path, "/start")})
	}))
	defer server.Close()
	r := &subscriptionResource{client: client.NewClient(server.URL, "tok", false)}
	ctx := context.Background()

	for _, tc := range []struct {
		desired string
		enabled bool
	}{{desiredStateRunning, true}, {desiredStatePaused, false}} {
		sub, err := r.reconcileDesiredState(ctx, "s1", types.StringValue(tc.desired), tc.enabled)
		if err != nil || sub != nil {
			t.Errorf("%s while enabled=%v: expected nothing done, got (%v, %v)", tc.desired, tc.enabled, sub, err)
		}
	}
	if sub, _ := r.reconcileDesiredState(ctx, "s1", types.StringNull(), true); sub != nil {
		t.Error("an unset desired_state must do nothing")
	}
	if len(calls) != 0 {
		t.Fatalf("expected no call, got %v", calls)
	}

	sub, err := r.reconcileDesiredState(ctx, "s1", types.StringValue(desiredStatePaused), true)
	if err != nil || sub == nil || sub.Enabled {
		t.Fatalf("expected a pause, got (%+v, %v)", sub, err)
	}
	if len(calls) != 1 || calls[0] != "POST /subscriptions/s1/pause" {
		t.Errorf("expected one pause call, got %v", calls)
	}
}
