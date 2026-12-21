package provider

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

// schemaFixture is what the data-plane answers on /connector-types/{type}/schema.
func schemaFixture(t *testing.T, connectorType string) []byte {
	t.Helper()
	body, err := os.ReadFile("testdata/connector_schemas/" + connectorType + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestCheckConfiguration(t *testing.T) {
	text := types.StringValue
	rest := func(extra map[string]attr.Value) map[string]attr.Value {
		config := map[string]attr.Value{
			"namespace": text("bronze"), "catalog_uri": text("https://catalog.invalid"), "warehouse": text("w"),
			"auth_mode": text("oauth2"),
		}
		for key, value := range extra {
			if value == nil {
				delete(config, key)
				continue
			}
			config[key] = value
		}
		return config
	}
	secret := map[string]attr.Value{"oauth2_client_secret": text("hunter2")}
	ibmi := func(key string, value attr.Value) map[string]attr.Value {
		return map[string]attr.Value{"user": text("u"), "host": text("h"), key: value}
	}
	password := map[string]attr.Value{"password": text("hunter2")}

	for name, tc := range map[string]struct {
		kind     string
		config   map[string]attr.Value
		secrets  map[string]attr.Value
		json     string
		updating bool
		want     []string // one substring per error, in order
	}{
		"complete":                   {kind: "ICEBERG_TARGET", config: rest(nil), secrets: secret},
		"unlisted key":               {kind: "ICEBERG_TARGET", config: rest(map[string]attr.Value{"advanced_thing": text("x")}), secrets: secret},
		"required":                   {kind: "ICEBERG_TARGET", config: rest(map[string]attr.Value{"namespace": nil}), secrets: secret, want: []string{`"namespace" is required`}},
		"default catalog, no uri":    {kind: "ICEBERG_TARGET", config: rest(map[string]attr.Value{"catalog_uri": nil}), secrets: secret, want: []string{`"catalog_uri" is required for connector type ICEBERG_TARGET when catalog_type is "rest"`}},
		"blank uri":                  {kind: "ICEBERG_TARGET", config: rest(map[string]attr.Value{"catalog_uri": text("")}), secrets: secret, want: []string{`"catalog_uri" is required`}},
		"null uri":                   {kind: "ICEBERG_TARGET", config: rest(map[string]attr.Value{"catalog_uri": types.StringNull()}), secrets: secret, want: []string{`"catalog_uri" is required`}},
		"uri known at apply":         {kind: "ICEBERG_TARGET", config: rest(map[string]attr.Value{"catalog_uri": types.StringUnknown()}), secrets: secret},
		"other catalog, no uri":      {kind: "ICEBERG_TARGET", config: rest(map[string]attr.Value{"catalog_uri": nil, "catalog_type": text("glue")}), secrets: secret},
		"catalog known at apply":     {kind: "ICEBERG_TARGET", config: rest(map[string]attr.Value{"catalog_uri": nil, "catalog_type": types.StringUnknown()}), secrets: secret},
		"conditional secret":         {kind: "ICEBERG_TARGET", config: rest(nil), want: []string{"It is a secret: set it in secret_refs"}},
		"stored secret on update":    {kind: "ICEBERG_TARGET", config: rest(nil), updating: true},
		"secret known at apply":      {kind: "ICEBERG_TARGET", config: rest(nil), secrets: map[string]attr.Value{"oauth2_client_secret": types.StringUnknown()}},
		"enum":                       {kind: "ICEBERG_TARGET", config: rest(map[string]attr.Value{"catalog_type": text("hive")}), secrets: secret, want: []string{`"catalog_type" of connector type ICEBERG_TARGET must be one of: `}},
		"object for a string":        {kind: "ICEBERG_TARGET", config: rest(map[string]attr.Value{"warehouse": types.ListValueMust(types.StringType, []attr.Value{text("w")})}), secrets: secret, want: []string{"must be a single value"}},
		"number as a string":         {kind: "IBMI_SOURCE", config: ibmi("port", text("446")), secrets: password, want: []string{`"schemas" is required`}},
		"not a number":               {kind: "IBMI_SOURCE", config: ibmi("port", text("abc")), secrets: password, want: []string{`"schemas" is required`, "must be a whole number"}},
		"older schema key":           {kind: "IBMI_SOURCE", config: ibmi("schema", text("LIB")), secrets: password},
		"unauthenticated Kafka":      {kind: "KAFKA_SOURCE", json: `{"bootstrap_servers":"b:9092","security_protocol":"PLAINTEXT","sasl_mechanism":"PLAIN"}`},
		"json_configuration":         {kind: "KAFKA_SOURCE", json: `{"bootstrap_servers":"b:9092","security_protocol":"PLAINTEXT"}`, want: []string{`"sasl_mechanism" is required`}},
		"json_configuration secrets": {kind: "IBMI_SOURCE", json: `{"user":"u","host":"h","schemas":["LIB"]}`, want: []string{`"password" is required for connector type IBMI_SOURCE.`}},
	} {
		t.Run(name, func(t *testing.T) {
			model := connectorModel(tc.kind)
			model.JsonConfiguration = types.StringNull()
			model.SensitiveConfiguration = types.MapNull(types.StringType)
			if tc.json != "" {
				model.JsonConfiguration = types.StringValue(tc.json)
			} else {
				model.Configuration = types.DynamicValue(objectOf(t.Context(), tc.config))
			}
			if tc.secrets != nil {
				model.SensitiveConfiguration = types.MapValueMust(types.StringType, tc.secrets)
			}
			var schema client.ConfigSchema
			if err := json.Unmarshal(schemaFixture(t, tc.kind), &schema); err != nil {
				t.Fatal(err)
			}

			var diags diag.Diagnostics
			checkConfiguration(model, plannedFields(t.Context(), model), &schema, !tc.updating, &diags)

			if len(diags) != len(tc.want) {
				t.Fatalf("got %d errors, want %d: %v", len(diags), len(tc.want), diags)
			}
			for i, want := range tc.want {
				if !strings.Contains(diags[i].Detail(), want) {
					t.Errorf("error %d is %q, want it to contain %q", i, diags[i].Detail(), want)
				}
				if strings.Contains(diags[i].Detail(), "hunter2") {
					t.Errorf("error %d prints a secret: %q", i, diags[i].Detail())
				}
			}
		})
	}
}

// TestUnreadableSchemaChecksNothing: a plan never fails for want of a schema,
// and asks for it once.
func TestUnreadableSchemaChecksNothing(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"older data-plane": http.NotFound,
		"server error":     func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
		"not JSON":         func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) },
	} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				handler(w, r)
			}))
			defer server.Close()
			c := client.NewClient(server.URL, "tok", false)
			for range 3 {
				if schema, _ := c.ConnectorConfigSchema(t.Context(), "ICEBERG_TARGET"); schema != nil {
					t.Errorf("got a schema: %+v", schema)
				}
			}
			if calls.Load() != 1 {
				t.Errorf("asked %d times, want once", calls.Load())
			}
		})
	}
}

// TestAccPlanChecksConfiguration runs Terraform against a stubbed data-plane:
// a configuration that cannot work fails the plan, before anything is written.
func TestAccPlanChecksConfiguration(t *testing.T) {
	f := &fakeConnector{kind: "ICEBERG_TARGET"}
	fixture := schemaFixture(t, "ICEBERG_TARGET")
	var published atomic.Bool
	published.Store(true)
	provider := startFakeDataPlane(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if published.Load() && r.URL.Path == "/connector-types/ICEBERG_TARGET/schema" {
			_, _ = w.Write(fixture)
			return
		}
		f.ServeHTTP(w, r)
	}))
	config := func(lines string) string {
		return provider + `
resource "terraform_data" "late" { input = "https://catalog.invalid" }
resource "popsink_connector" "test" {
  name           = "c"
  connector_type = "ICEBERG_TARGET"
  team_id        = "team-1"
  configuration  = {
    namespace = "bronze"
    warehouse = "w"
    auth_mode = "none"
` + lines + `
  }
}
`
	}
	missing := regexp.MustCompile(`"catalog_uri" is required for connector type ICEBERG_TARGET when\s+catalog_type\s+is\s+"rest"`)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config(""), PlanOnly: true, ExpectError: missing},
			// Known at apply only: the plan goes through.
			{Config: config("catalog_uri = terraform_data.late.output")},
			{Config: config("catalog_uri = terraform_data.late.output"), PlanOnly: true},
			// An update is checked too.
			{Config: config(""), PlanOnly: true, ExpectError: missing},
			// Without the route, the same plan is left to the apply.
			{
				PreConfig: func() { published.Store(false) }, Config: config(""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("popsink_connector.test", plancheck.ResourceActionUpdate),
				}},
			},
		},
	})
}
