package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

func TestSubscriptionResourceSchema(t *testing.T) {
	var resp resource.SchemaResponse
	NewSubscriptionResource().Schema(context.Background(), resource.SchemaRequest{}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("unexpected schema diagnostics: %v", resp.Diagnostics)
	}
	for _, attr := range []string{"datamodel_id", "target_connector_id", "desired_state", "smt_config", "config_hash"} {
		if _, ok := resp.Schema.Attributes[attr]; !ok {
			t.Errorf("expected %s attribute in subscription schema", attr)
		}
	}
}

func TestParseSmtConfig(t *testing.T) {
	// Null / empty -> nil, no error.
	if out, err := parseSmtConfig(types.StringNull()); err != nil || out != nil {
		t.Errorf("expected (nil,nil) for null, got (%v,%v)", out, err)
	}
	if out, err := parseSmtConfig(types.StringValue("")); err != nil || out != nil {
		t.Errorf("expected (nil,nil) for empty, got (%v,%v)", out, err)
	}
	// Valid JSON array of mapper columns.
	out, err := parseSmtConfig(types.StringValue(`[{"key":"id","path":"ID","cast":"long"}]`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 1 || out[0]["cast"] != "long" {
		t.Errorf("unexpected parse result: %v", out)
	}
	// Invalid JSON -> error.
	if _, err := parseSmtConfig(types.StringValue("{not json")); err == nil {
		t.Error("expected error for invalid JSON")
	}
}

// TestMapToStateDerivesDesiredStateFromEnabled verifies desired_state tracks the
// server-side enabled flag (enabled -> running, disabled -> paused) and that
// smt_config is left untouched by the read mapping.
func TestMapToStateDerivesDesiredStateFromEnabled(t *testing.T) {
	r := &subscriptionResource{}

	dm, target := "dm-1", "conn-1"
	base := client.SubscriptionRead{
		ID:              "sub-123",
		Name:            "orders",
		Status:          "live",
		DatamodelID:     &dm,
		TargetID:        &target,
		TargetTableName: "root",
		ConfigHash:      "hash-1",
	}

	running := base
	running.Enabled = true
	model := &subscriptionResourceModel{SmtConfig: types.StringValue(`[{"a":1}]`)}
	r.mapToState(model, &running, false)
	if model.DesiredState.ValueString() != desiredStateRunning {
		t.Errorf("expected desired_state running, got %s", model.DesiredState.ValueString())
	}
	if model.TargetConnectorID.ValueString() != "conn-1" {
		t.Errorf("expected target_connector_id from targetId, got %s", model.TargetConnectorID.ValueString())
	}
	if model.SmtConfig.ValueString() != `[{"a":1}]` {
		t.Errorf("expected smt_config preserved, got %s", model.SmtConfig.ValueString())
	}

	paused := base
	paused.Enabled = false
	model2 := &subscriptionResourceModel{}
	r.mapToState(model2, &paused, false)
	if model2.DesiredState.ValueString() != desiredStatePaused {
		t.Errorf("expected desired_state paused, got %s", model2.DesiredState.ValueString())
	}
}

// TestSubscriptionStateWithBackfill checks a state written before the backfill
// attribute was removed still loads.
func TestSubscriptionStateWithBackfill(t *testing.T) {
	server, err := testAccProtoV6ProviderFactories["popsink"]()
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.UpgradeResourceState(context.Background(), &tfprotov6.UpgradeResourceStateRequest{
		TypeName: "popsink_subscription",
		RawState: &tfprotov6.RawState{JSON: []byte(`{"id":"sub-1","name":"orders","backfill":false}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Diagnostics {
		t.Errorf("unexpected diagnostic: %s: %s", d.Summary, d.Detail)
	}
	if resp.UpgradedState == nil {
		t.Error("expected the state to be kept")
	}
}
