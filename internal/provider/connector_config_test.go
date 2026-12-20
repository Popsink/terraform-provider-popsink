package provider

import (
	"context"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

func connectorSchema(t *testing.T) resource.SchemaResponse {
	t.Helper()
	var resp resource.SchemaResponse
	NewConnectorResource().Schema(context.Background(), resource.SchemaRequest{}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("schema: %v", resp.Diagnostics)
	}
	return resp
}

// connectorPlan builds a plan as Terraform would send it, with configuration
// holding the given (already typed) object value.
func connectorPlan(t *testing.T, connectorType string, configuration tftypes.Value, secrets map[string]string) tfsdk.Plan {
	t.Helper()
	s := connectorSchema(t).Schema
	objectType := s.Type().TerraformType(context.Background()).(tftypes.Object)

	values := map[string]tftypes.Value{}
	for name, typ := range objectType.AttributeTypes {
		values[name] = tftypes.NewValue(typ, nil)
	}
	values["name"] = tftypes.NewValue(tftypes.String, "c")
	values["connector_type"] = tftypes.NewValue(tftypes.String, connectorType)
	values["team_id"] = tftypes.NewValue(tftypes.String, "team-1")
	values["id"] = tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	values["items_count"] = tftypes.NewValue(tftypes.Number, tftypes.UnknownValue)
	values["status"] = tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	values["desired_state"] = tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	values["state_timeout"] = tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	values["configuration"] = configuration
	if secrets != nil {
		m := map[string]tftypes.Value{}
		for k, v := range secrets {
			m[k] = tftypes.NewValue(tftypes.String, v)
		}
		values["sensitive_configuration"] = tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, m)
	}
	return tfsdk.Plan{Schema: s, Raw: tftypes.NewValue(objectType, values)}
}

// ibmiConfiguration is { host = "ibmi.invalid", port = 446, schemas = ["MYLIB"], incremental_load = true }
// as HCL types it: an object with a number, a tuple and a bool.
func ibmiConfiguration() tftypes.Value {
	schemasType := tftypes.Tuple{ElementTypes: []tftypes.Type{tftypes.String}}
	objectType := tftypes.Object{AttributeTypes: map[string]tftypes.Type{
		"host": tftypes.String, "port": tftypes.Number, "schemas": schemasType, "incremental_load": tftypes.Bool,
	}}
	return tftypes.NewValue(objectType, map[string]tftypes.Value{
		"host":             tftypes.NewValue(tftypes.String, "ibmi.invalid"),
		"port":             tftypes.NewValue(tftypes.Number, 446),
		"schemas":          tftypes.NewValue(schemasType, []tftypes.Value{tftypes.NewValue(tftypes.String, "MYLIB")}),
		"incremental_load": tftypes.NewValue(tftypes.Bool, true),
	})
}

// TestConnectorCreateSendsConfiguration drives Create through the framework:
// configuration and sensitive_configuration reach the data-plane as one JSON
// object, numbers as numbers, and the planned values are what state keeps.
func TestConnectorCreateSendsConfiguration(t *testing.T) {
	var sent map[string]json.RawMessage
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/connectors/":
			body, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(body, &sent); err != nil {
				t.Errorf("body: %v", err)
			}
			_ = json.NewEncoder(w).Encode(client.ConnectorRead{
				ID: "c1", Name: "c", ConnectorType: "IBMI_SOURCE", TeamID: "team-1", Status: "paused",
				JsonConfiguration: map[string]any{"password": "<redacted>"},
			})
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	r := newConnectorResourceWithServer(server.URL)
	plan := connectorPlan(t, "IBMI_SOURCE", ibmiConfiguration(), map[string]string{"password": "s3cret"})
	resp := resource.CreateResponse{State: tfsdk.State(plan)}
	r.Create(context.Background(), resource.CreateRequest{Plan: plan}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("create: %v", resp.Diagnostics)
	}

	var config map[string]any
	if err := json.Unmarshal(sent["json_configuration"], &config); err != nil {
		t.Fatalf("json_configuration: %v", err)
	}
	want := `{"host":"ibmi.invalid","incremental_load":true,"password":"s3cret","port":446,"schemas":["MYLIB"]}`
	if got, _ := json.Marshal(config); string(got) != want {
		t.Errorf("sent %s, want %s", got, want)
	}

	var state connectorResourceModel
	resp.Diagnostics.Append(resp.State.Get(context.Background(), &state)...)
	if resp.Diagnostics.HasError() {
		t.Fatalf("state: %v", resp.Diagnostics)
	}
	if state.ID.ValueString() != "c1" || state.DesiredState.ValueString() != connectorStateStopped {
		t.Errorf("unexpected state id=%s desired_state=%s", state.ID, state.DesiredState)
	}
	if state.Configuration.IsNull() {
		t.Error("expected the planned configuration to be kept in state")
	}
	if got := state.SensitiveConfiguration.Elements()["password"]; !got.Equal(types.StringValue("s3cret")) {
		t.Errorf("expected the planned secret kept in state, not the redacted read, got %v", got)
	}
}

// TestConnectorCreateRefusalNamesTheField is DEV-1050's acceptance at unit
// level: a 422 from the data-plane becomes an error on the configuration
// attribute whose summary names the refused field.
func TestConnectorCreateRefusalNamesTheField(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"detail":[{"type":"int_parsing","loc":["body","json_configuration","port"],"msg":"Input should be a valid integer"}]}`))
	}))
	defer server.Close()

	plan := connectorPlan(t, "IBMI_SOURCE", ibmiConfiguration(), nil)
	resp := resource.CreateResponse{State: tfsdk.State(plan)}
	newConnectorResourceWithServer(server.URL).Create(context.Background(), resource.CreateRequest{Plan: plan}, &resp)

	if len(resp.Diagnostics.Errors()) != 1 {
		t.Fatalf("expected one error, got %v", resp.Diagnostics)
	}
	d := resp.Diagnostics.Errors()[0]
	if !strings.Contains(d.Summary(), `"port"`) || !strings.Contains(d.Detail(), "valid integer") {
		t.Errorf("expected the error to name port, got %q / %q", d.Summary(), d.Detail())
	}
	withPath, ok := d.(diag.DiagnosticWithPath)
	if !ok || !withPath.Path().Equal(path.Root("configuration")) {
		t.Errorf("expected an attribute error on configuration, got %#v", d)
	}
}

func TestAddAPIErrorDiagnostics(t *testing.T) {
	withSecret := connectorModel("ICEBERG_TARGET")
	withSecret.SensitiveConfiguration = types.MapValueMust(types.StringType, map[string]attr.Value{
		"oauth2_client_secret": types.StringValue("x"),
	})
	withJSON := connectorModel("IBMI_SOURCE")
	withJSON.JsonConfiguration = types.StringValue(`{}`)

	cases := map[string]struct {
		model       *connectorResourceModel
		body        requestBody
		detail      string
		wantPath    path.Path
		wantSummary string
	}{
		"create body field": {
			model: connectorModel("IBMI_SOURCE"), body: connectorBody,
			detail:   `[{"loc":["body","json_configuration","schemas"],"msg":"Field required"}]`,
			wantPath: path.Root("configuration"), wantSummary: `Invalid Connector Configuration Field "schemas"`,
		},
		"root attribute": {
			model: connectorModel("IBMI_SOURCE"), body: connectorBody,
			detail:   `[{"loc":["body","connector_type"],"msg":"Input should be 'KAFKA_SOURCE', ..."}]`,
			wantPath: path.Root("connector_type"), wantSummary: "Invalid connector_type",
		},
		"check-credentials body, secret key": {
			model: withSecret, body: configurationBody,
			detail:      `[{"loc":["body","oauth2_client_secret"],"msg":"Input should be a valid string"}]`,
			wantPath:    path.Root("sensitive_configuration").AtMapKey("oauth2_client_secret"),
			wantSummary: `Invalid Connector Configuration Field "oauth2_client_secret"`,
		},
		"model-level refusal": {
			model: connectorModel("ICEBERG_TARGET"), body: configurationBody,
			detail:   `[{"loc":["body"],"msg":"Value error, a rest catalog needs: oauth2_client_secret"}]`,
			wantPath: path.Root("configuration"), wantSummary: "Invalid Connector Configuration",
		},
		"string detail on the deprecated attribute": {
			model: withJSON, body: connectorBody,
			detail:   `"'schemas' must be a list of IBM i library names"`,
			wantPath: path.Root("json_configuration"), wantSummary: "Invalid Connector Configuration",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var diags diag.Diagnostics
			err := &client.APIError{StatusCode: 422, Body: []byte(`{"detail":` + tc.detail + `}`)}
			addAPIErrorDiagnostics(&diags, "Error", "Could not", err, tc.model, tc.body)
			if len(diags) != 1 {
				t.Fatalf("expected one diagnostic, got %v", diags)
			}
			withPath, ok := diags[0].(diag.DiagnosticWithPath)
			if !ok || !withPath.Path().Equal(tc.wantPath) {
				t.Errorf("path: got %#v, want %s", diags[0], tc.wantPath)
			}
			if diags[0].Summary() != tc.wantSummary {
				t.Errorf("summary: got %q, want %q", diags[0].Summary(), tc.wantSummary)
			}
		})
	}

	t.Run("other errors keep the plain message", func(t *testing.T) {
		var diags diag.Diagnostics
		err := &client.APIError{StatusCode: 500, Request: "POST /connectors/", Body: []byte("boom")}
		addAPIErrorDiagnostics(&diags, "Error Creating Connector", "Could not create connector", err, connectorModel("X"), connectorBody)
		if len(diags) != 1 || diags[0].Summary() != "Error Creating Connector" || !strings.Contains(diags[0].Detail(), "boom") {
			t.Errorf("unexpected %v", diags)
		}
	})
}

func TestConnectorConfigurationClash(t *testing.T) {
	model := connectorModel("IBMI_SOURCE")
	model.Configuration = types.DynamicValue(types.ObjectValueMust(
		map[string]attr.Type{"password": types.StringType},
		map[string]attr.Value{"password": types.StringValue("inline")},
	))
	model.SensitiveConfiguration = types.MapValueMust(types.StringType, map[string]attr.Value{"password": types.StringValue("s")})

	if _, diags := connectorConfiguration(context.Background(), model); !diags.HasError() {
		t.Error("expected a key set twice to be refused at apply")
	}
	var diags diag.Diagnostics
	validateConfigurationShape(context.Background(), model, &diags)
	if !diags.HasError() {
		t.Error("expected a key set twice to be refused at plan")
	}
}

func TestConnectorConfigurationMustBeAnObject(t *testing.T) {
	model := connectorModel("IBMI_SOURCE")
	model.Configuration = types.DynamicValue(types.StringValue(`{"host":"x"}`))

	var diags diag.Diagnostics
	validateConfigurationShape(context.Background(), model, &diags)
	if !diags.HasError() {
		t.Fatal("expected a string configuration to be refused at plan")
	}
	if !strings.Contains(diags.Errors()[0].Detail(), "must be an object") {
		t.Errorf("unexpected detail %q", diags.Errors()[0].Detail())
	}
}

func TestConnectorConfigurationDeprecatedJSON(t *testing.T) {
	model := connectorModel("KAFKA_SOURCE")
	model.JsonConfiguration = types.StringValue(`{"topic":"orders","port":9092}`)
	config, diags := connectorConfiguration(context.Background(), model)
	if diags.HasError() {
		t.Fatalf("unexpected %v", diags)
	}
	if config["topic"] != "orders" {
		t.Errorf("unexpected %v", config)
	}

	model.JsonConfiguration = types.StringValue(`not json`)
	if _, diags := connectorConfiguration(context.Background(), model); !diags.HasError() {
		t.Error("expected invalid JSON to be refused")
	}
}

func TestTerraformValueToJSONNested(t *testing.T) {
	// collection_schemas = { orders = { _id = "objectid", total = "double" } }, a map of maps,
	// plus a fractional number and a null.
	value := types.DynamicValue(types.ObjectValueMust(
		map[string]attr.Type{
			"collection_schemas": types.MapType{ElemType: types.MapType{ElemType: types.StringType}},
			"ratio":              types.NumberType,
			"whitelist":          types.StringType,
		},
		map[string]attr.Value{
			"collection_schemas": types.MapValueMust(types.MapType{ElemType: types.StringType}, map[string]attr.Value{
				"orders": types.MapValueMust(types.StringType, map[string]attr.Value{
					"_id": types.StringValue("objectid"), "total": types.StringValue("double"),
				}),
			}),
			"ratio":     types.NumberValue(mustBigFloat(t, "0.25")),
			"whitelist": types.StringNull(),
		},
	))
	got, err := terraformValueToJSON(context.Background(), value)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(got)
	if want := `{"collection_schemas":{"orders":{"_id":"objectid","total":"double"}},"ratio":0.25,"whitelist":null}`; string(encoded) != want {
		t.Errorf("got %s, want %s", encoded, want)
	}

	if _, err := terraformValueToJSON(context.Background(), types.DynamicUnknown()); err == nil {
		t.Error("expected an unknown value to be refused")
	}
}

func mustBigFloat(t *testing.T, s string) *big.Float {
	t.Helper()
	f, _, err := big.ParseFloat(s, 10, 512, big.ToNearestEven)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// TestConnectorModifyPlanStatusUnknownOnUpdate locks in the fix for the
// acceptance run where starting an existing connector failed with "Provider
// produced inconsistent result after apply": status was planned as "paused"
// and came back "error".
func TestConnectorModifyPlanStatusUnknownOnUpdate(t *testing.T) {
	ctx := context.Background()
	stateValue := func(desired, status string) tftypes.Value {
		plan := connectorPlan(t, "IBMI_SOURCE", ibmiConfiguration(), nil) //nolint:contextcheck // test helper, builds its own schema
		var m connectorResourceModel
		if d := plan.Get(ctx, &m); d.HasError() {
			t.Fatal(d)
		}
		m.ID = types.StringValue("c1")
		m.ItemsCount = types.Int64Value(0)
		m.Status = types.StringValue(status)
		m.DesiredState = types.StringValue(desired)
		m.StateTimeout = types.StringValue("5m")
		if d := plan.Set(ctx, &m); d.HasError() {
			t.Fatal(d)
		}
		return plan.Raw
	}
	s := connectorSchema(t).Schema
	run := func(prior, planned tftypes.Value) connectorResourceModel {
		resp := resource.ModifyPlanResponse{Plan: tfsdk.Plan{Schema: s, Raw: planned}}
		NewConnectorResource().(*connectorResource).ModifyPlan(ctx, resource.ModifyPlanRequest{
			State: tfsdk.State{Schema: s, Raw: prior},
			Plan:  tfsdk.Plan{Schema: s, Raw: planned},
		}, &resp)
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		var m connectorResourceModel
		if d := resp.Plan.Get(ctx, &m); d.HasError() {
			t.Fatal(d)
		}
		return m
	}

	prior := stateValue(connectorStateStopped, connectorStatusPaused)
	started := run(prior, stateValue(connectorStateRunning, connectorStatusPaused))
	if !started.Status.IsUnknown() || !started.ItemsCount.IsUnknown() {
		t.Errorf("expected status and items_count unknown on update, got %s / %s", started.Status, started.ItemsCount)
	}

	unchanged := run(prior, prior)
	if unchanged.Status.ValueString() != connectorStatusPaused {
		t.Errorf("expected status kept when nothing changes, got %s", unchanged.Status)
	}
}
