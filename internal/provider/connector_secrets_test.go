package provider

import (
	"context"
	"encoding/json"
	"io"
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

// The three ways of supplying a connector secret (DEV-1051):
// sensitive_configuration (in state, redacted from plans),
// sensitive_configuration_wo (write-only, never in state) and secret_refs
// (Kubernetes Secret references, the value never reaches Terraform).

func TestConnectorSchemaSecretAttributes(t *testing.T) {
	resp := connectorSchema(t)
	if d := resp.Schema.ValidateImplementation(context.Background()); d.HasError() {
		t.Fatalf("schema implementation: %v", d)
	}
	wo := resp.Schema.Attributes[attrSensitiveConfigurationWO]
	if wo == nil || !wo.IsWriteOnly() || !wo.IsSensitive() {
		t.Errorf("expected %s write-only and sensitive, got %#v", attrSensitiveConfigurationWO, wo)
	}
	if refs := resp.Schema.Attributes[attrSecretRefs]; refs == nil || refs.IsSensitive() {
		t.Errorf("expected %s present and not sensitive (it holds no secret)", attrSecretRefs)
	}
}

// withAttribute returns plan with one more attribute set, e.g. to build the
// configuration Terraform sends beside a plan that leaves write-only values out.
func withAttribute(t *testing.T, plan tfsdk.Plan, name string, value attr.Value) tfsdk.Plan {
	t.Helper()
	out := tfsdk.Plan{Schema: plan.Schema, Raw: plan.Raw.Copy()}
	if d := out.SetAttribute(context.Background(), path.Root(name), value); d.HasError() {
		t.Fatal(d)
	}
	return out
}

func stringMap(values map[string]string) types.Map {
	elements := map[string]attr.Value{}
	for k, v := range values {
		elements[k] = types.StringValue(v)
	}
	return types.MapValueMust(types.StringType, elements)
}

func secretRefs(refs map[string][2]string) types.Map {
	objectType := types.ObjectType{AttrTypes: secretRefAttrTypes}
	elements := map[string]attr.Value{}
	for field, ref := range refs {
		elements[field] = types.ObjectValueMust(secretRefAttrTypes, map[string]attr.Value{
			"name": types.StringValue(ref[0]), "key": types.StringValue(ref[1]),
		})
	}
	return types.MapValueMust(objectType, elements)
}

// recordingServer answers POST /connectors/ and PATCH /connectors/c1 and
// records the json_configuration of each.
func recordingServer(t *testing.T) (*httptest.Server, *[]map[string]any) {
	t.Helper()
	var sent []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /connectors/", "PATCH /connectors/c1":
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var request struct {
			JsonConfiguration map[string]any `json:"json_configuration"`
		}
		if err := json.Unmarshal(body, &request); err != nil {
			t.Errorf("body: %v", err)
		}
		sent = append(sent, request.JsonConfiguration)
		_ = json.NewEncoder(w).Encode(client.ConnectorRead{
			ID: "c1", Name: "c", ConnectorType: "IBMI_SOURCE", TeamID: "team-1", Status: "paused",
			JsonConfiguration: map[string]any{"password": "<redacted>"},
		})
	}))
	t.Cleanup(server.Close)
	return server, &sent
}

func stateModel(t *testing.T, state tfsdk.State) connectorResourceModel {
	t.Helper()
	var m connectorResourceModel
	if d := state.Get(context.Background(), &m); d.HasError() {
		t.Fatal(d)
	}
	return m
}

// TestConnectorCreateWriteOnly: the write-only map is read from the
// configuration (the plan holds null), reaches the data-plane, and the state
// keeps neither it nor any trace of its value.
func TestConnectorCreateWriteOnly(t *testing.T) {
	server, sent := recordingServer(t)
	plan := withAttribute(t, connectorPlan(t, "IBMI_SOURCE", ibmiConfiguration(), nil),
		attrSensitiveConfigurationVersion, types.Int64Value(1))
	config := withAttribute(t, plan, attrSensitiveConfigurationWO, stringMap(map[string]string{"password": "wo-s3cret"}))

	resp := resource.CreateResponse{State: tfsdk.State(plan)}
	newConnectorResourceWithServer(server.URL).Create(context.Background(),
		resource.CreateRequest{Plan: plan, Config: tfsdk.Config(config)}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("create: %v", resp.Diagnostics)
	}

	if len(*sent) != 1 || (*sent)[0]["password"] != "wo-s3cret" || (*sent)[0]["host"] != "ibmi.invalid" {
		t.Fatalf("expected the write-only password merged into the configuration, sent %v", *sent)
	}
	state := stateModel(t, resp.State)
	if !state.SensitiveConfigurationWO.IsNull() {
		t.Errorf("expected the write-only map null in state, got %v", state.SensitiveConfigurationWO)
	}
	if state.SensitiveConfigurationWOVersion.ValueInt64() != 1 {
		t.Errorf("expected the version kept in state, got %v", state.SensitiveConfigurationWOVersion)
	}
	if strings.Contains(resp.State.Raw.String(), "wo-s3cret") {
		t.Error("the write-only value leaked into the state")
	}
}

// TestConnectorUpdateWriteOnlyRotation: bumping the version sends the new
// write-only value; changing only the write-only value plans no update at all,
// since Terraform cannot see it (the version is the rotation signal).
func TestConnectorUpdateWriteOnlyRotation(t *testing.T) {
	ctx := context.Background()
	server, sent := recordingServer(t)
	base := connectorPlan(t, "IBMI_SOURCE", ibmiConfiguration(), nil)

	prior := withAttribute(t, base, attrSensitiveConfigurationVersion, types.Int64Value(1))
	for name, value := range map[string]attr.Value{
		"id": types.StringValue("c1"), "items_count": types.Int64Value(0), "status": types.StringValue("paused"),
		"desired_state": types.StringValue("stopped"), "state_timeout": types.StringValue("5m"),
	} {
		prior = withAttribute(t, prior, name, value)
	}

	unchangedPlan := prior
	var priorModel, unchangedModel connectorResourceModel
	prior.Get(ctx, &priorModel)
	unchangedPlan.Get(ctx, &unchangedModel)
	if configurationChanged(&unchangedModel, &priorModel) {
		t.Error("expected no configuration change when only the write-only value changes")
	}

	rotated := withAttribute(t, prior, attrSensitiveConfigurationVersion, types.Int64Value(2))
	rotated = withAttribute(t, rotated, "desired_state", types.StringUnknown())
	config := withAttribute(t, rotated, attrSensitiveConfigurationWO, stringMap(map[string]string{"password": "rotated"}))

	resp := resource.UpdateResponse{State: tfsdk.State(rotated)}
	newConnectorResourceWithServer(server.URL).Update(ctx, resource.UpdateRequest{
		Plan: rotated, Config: tfsdk.Config(config), State: tfsdk.State(prior),
	}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("update: %v", resp.Diagnostics)
	}
	if len(*sent) != 1 || (*sent)[0]["password"] != "rotated" {
		t.Fatalf("expected the rotated password sent, sent %v", *sent)
	}
	if strings.Contains(resp.State.Raw.String(), "rotated") {
		t.Error("the write-only value leaked into the state")
	}
	if got := stateModel(t, resp.State).SensitiveConfigurationWOVersion.ValueInt64(); got != 2 {
		t.Errorf("expected version 2 in state, got %d", got)
	}
}

// TestConnectorCreateSecretRefs: each secret_refs entry reaches the data-plane
// as a valueFrom block, and the state holds only the reference.
func TestConnectorCreateSecretRefs(t *testing.T) {
	server, sent := recordingServer(t)
	plan := withAttribute(t, connectorPlan(t, "IBMI_SOURCE", ibmiConfiguration(), nil),
		attrSecretRefs, secretRefs(map[string][2]string{"password": {"ibmi-creds", "password"}}))

	resp := resource.CreateResponse{State: tfsdk.State(plan)}
	newConnectorResourceWithServer(server.URL).Create(context.Background(),
		resource.CreateRequest{Plan: plan, Config: tfsdk.Config(plan)}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("create: %v", resp.Diagnostics)
	}

	got, _ := json.Marshal((*sent)[0]["password"])
	if want := `{"valueFrom":{"key":"password","secretName":"ibmi-creds"}}`; string(got) != want {
		t.Errorf("sent password %s, want %s", got, want)
	}
	if refs := stateModel(t, resp.State).SecretRefs; len(refs.Elements()) != 1 {
		t.Errorf("expected the reference kept in state, got %v", refs)
	}
}

func TestConnectorSecretKeyClashes(t *testing.T) {
	cases := map[string]func(m *connectorResourceModel){
		"write-only and sensitive": func(m *connectorResourceModel) {
			m.SensitiveConfiguration = stringMap(map[string]string{"password": "a"})
			m.SensitiveConfigurationWO = stringMap(map[string]string{"password": "b"})
		},
		"reference and configuration": func(m *connectorResourceModel) {
			m.Configuration = types.DynamicValue(types.ObjectValueMust(
				map[string]attr.Type{"password": types.StringType},
				map[string]attr.Value{"password": types.StringValue("inline")}))
			m.SecretRefs = secretRefs(map[string][2]string{"password": {"s", "k"}})
		},
		"reference and write-only": func(m *connectorResourceModel) {
			m.SensitiveConfigurationWO = stringMap(map[string]string{"password": "b"})
			m.SecretRefs = secretRefs(map[string][2]string{"password": {"s", "k"}})
		},
	}
	for name, set := range cases {
		t.Run(name, func(t *testing.T) {
			model := connectorModel("IBMI_SOURCE")
			model.Configuration = types.DynamicValue(types.ObjectValueMust(
				map[string]attr.Type{"host": types.StringType},
				map[string]attr.Value{"host": types.StringValue("h")}))
			set(model)

			if _, diags := connectorConfiguration(context.Background(), model); !diags.HasError() {
				t.Error("expected a key set twice to be refused at apply")
			}
			var diags diag.Diagnostics
			validateConfigurationShape(context.Background(), model, &diags)
			if !diags.HasError() || !strings.Contains(diags.Errors()[0].Detail(), "password") {
				t.Errorf("expected a key set twice to be refused at plan, got %v", diags)
			}
		})
	}

	t.Run("all three modes side by side", func(t *testing.T) {
		model := connectorModel("ICEBERG_TARGET")
		model.Configuration = types.DynamicValue(types.ObjectValueMust(
			map[string]attr.Type{"host": types.StringType},
			map[string]attr.Value{"host": types.StringValue("h")}))
		model.SensitiveConfiguration = stringMap(map[string]string{"a": "1"})
		model.SensitiveConfigurationWO = stringMap(map[string]string{"b": "2"})
		model.SecretRefs = secretRefs(map[string][2]string{"c": {"s", "k"}})
		config, diags := connectorConfiguration(context.Background(), model)
		if diags.HasError() {
			t.Fatal(diags)
		}
		if config["a"] != "1" || config["b"] != "2" || config["c"] == nil || config["host"] != "h" {
			t.Errorf("unexpected merge %v", config)
		}
	})
}

// TestConnectorRefusalOnSecretAttributes: a refused field is reported on the
// attribute and key that set it.
func TestConnectorRefusalOnSecretAttributes(t *testing.T) {
	model := connectorModel("IBMI_SOURCE")
	model.SensitiveConfigurationWO = stringMap(map[string]string{"password": "x"})
	model.SecretRefs = secretRefs(map[string][2]string{"api_key": {"s", "k"}})

	for field, want := range map[string]path.Path{
		"password": path.Root(attrSensitiveConfigurationWO).AtMapKey("password"),
		"api_key":  path.Root(attrSecretRefs).AtMapKey("api_key"),
		"host":     path.Root(attrConfiguration),
	} {
		if got := configurationAttributePath(model, []string{field}); !got.Equal(want) {
			t.Errorf("%s: got %s, want %s", field, got, want)
		}
	}
}

// TestConnectorWriteOnlyWithoutConfig: Create and Update called with no
// configuration (as some unit tests do) treat the write-only map as unset.
func TestConnectorWriteOnlyWithoutConfig(t *testing.T) {
	model := connectorModel("IBMI_SOURCE")
	if d := readWriteOnly(context.Background(), tfsdk.Config{Raw: tftypes.NewValue(tftypes.Object{}, nil)}, model); d.HasError() {
		t.Fatal(d)
	}
	if !model.SensitiveConfigurationWO.IsNull() {
		t.Errorf("expected null, got %v", model.SensitiveConfigurationWO)
	}
}
