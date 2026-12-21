package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// Adopting objects made outside Terraform, the way the documentation says to:
// import blocks with names, `terraform plan -generate-config-out`, apply. The
// testing framework does not cover generated configuration, so these tests run
// the Terraform CLI on a build of the provider.

// adopt imports each address by its import id into a new state, with the
// configuration Terraform generates, and fails unless the apply changes
// nothing and the next plan is empty. It returns the generated configuration.
func adopt(t *testing.T, providerConfig string, imports map[string]string) string {
	t.Helper()
	terraformPath := os.Getenv("TF_ACC_TERRAFORM_PATH")
	if terraformPath == "" {
		var err error
		if terraformPath, err = exec.LookPath("terraform"); err != nil {
			t.Fatal("this test runs the Terraform CLI: install it, or set TF_ACC_TERRAFORM_PATH")
		}
	}

	dir := t.TempDir()
	binary := filepath.Join(dir, "terraform-provider-popsink")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, "../..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the provider: %v\n%s", err, out)
	}

	workspace := filepath.Join(dir, "workspace")
	config := "terraform {\n  required_providers {\n    popsink = { source = \"popsink/popsink\" }\n  }\n}\n" + providerConfig
	addresses := make([]string, 0, len(imports))
	for address := range imports {
		addresses = append(addresses, address)
	}
	sort.Strings(addresses)
	for _, address := range addresses {
		config += fmt.Sprintf("\nimport {\n  to = %s\n  id = %q\n}\n", address, imports[address])
	}
	cliConfig := fmt.Sprintf("provider_installation {\n  dev_overrides { \"popsink/popsink\" = %q }\n  direct {}\n}\n", dir)
	if err := os.Mkdir(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"main.tf": config, "cli.tfrc": cliConfig} {
		if err := os.WriteFile(filepath.Join(workspace, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	run := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), terraformPath, args...)
		cmd.Dir = workspace
		cmd.Env = append(os.Environ(), "TF_CLI_CONFIG_FILE="+filepath.Join(workspace, "cli.tfrc"), "TF_IN_AUTOMATION=1", "CHECKPOINT_DISABLE=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			generated, _ := os.ReadFile(filepath.Join(workspace, "generated.tf"))
			t.Fatalf("terraform %s: %v\n%s\ngenerated.tf:\n%s", strings.Join(args, " "), err, out, generated)
		}
		return string(out)
	}
	run("plan", "-no-color", "-input=false", "-generate-config-out=generated.tf")
	want := fmt.Sprintf("Resources: %d imported, 0 added, 0 changed, 0 destroyed", len(imports))
	if out := run("apply", "-no-color", "-input=false", "-auto-approve"); !strings.Contains(out, want) {
		t.Errorf("expected %q, got:\n%s", want, out)
	}
	run("plan", "-no-color", "-input=false", "-detailed-exitcode") // exits 2 on a difference

	generated, err := os.ReadFile(filepath.Join(workspace, "generated.tf"))
	if err != nil {
		t.Fatal(err)
	}
	return string(generated)
}

const (
	fakeEnvID       = "00000000-0000-4000-8000-000000000001"
	fakeTeamID      = "00000000-0000-4000-8000-000000000002"
	fakeConnectorID = "00000000-0000-4000-8000-000000000003"
	fakeTargetID    = "00000000-0000-4000-8000-000000000004"
	fakeSubID       = "00000000-0000-4000-8000-000000000005"
	fakeDatamodelID = "00000000-0000-4000-8000-000000000006"
	fakeMongoID     = "00000000-0000-4000-8000-000000000008"
	fakeMemberID    = "00000000-0000-4000-8000-000000000007"
)

// fakeUIPipeline is a read-only data-plane holding a pipeline made in the UI:
// a write fails the test.
func fakeUIPipeline(t *testing.T) http.Handler {
	t.Helper()
	named := func(id, name string) string { return fmt.Sprintf(`{"id":%q,"name":%q}`, id, name) }
	list := func(items ...string) string {
		return fmt.Sprintf(`{"items":[%s],"page":1,"pages":1}`, strings.Join(items, ","))
	}
	answers := map[string]string{
		"/envs/filter-one?name=prod": named(fakeEnvID, "prod"),
		"/envs/" + fakeEnvID: `{"id":"` + fakeEnvID + `","name":"prod","retention_configuration":
			{"bootstrap_server":"kafka:9092","security_protocol":"SASL_SSL","sasl_mechanism":"PLAIN","group_id":null}}`,
		"/teams/filter-one?name=data": `{"id":"` + fakeTeamID + `","name":"data","description":"d","env_id":"` + fakeEnvID + `"}`,
		"/teams/" + fakeTeamID:        `{"id":"` + fakeTeamID + `","name":"data","description":"d","env_id":"` + fakeEnvID + `"}`,
		"/teams/" + fakeTeamID + "/members?page=1&size=100": list(
			`{"id":"` + fakeMemberID + `","user_id":"u1","email":"Alice@example.com","admin":true}`),
		"/connectors/source-config?env_id=" + fakeEnvID + "&page=1&size=100": list(named(fakeConnectorID, "ibmi/erp"), named("x", "other")),
		"/connectors/target-config?env_id=" + fakeEnvID + "&page=1&size=100": list(named(fakeTargetID, "lake")),
		"/connectors/" + fakeConnectorID: `{"id":"` + fakeConnectorID + `","name":"ibmi/erp","connector_type":"IBMI_SOURCE","team_id":"` + fakeTeamID + `",
			"status":"live","items_count":3,"topics_config_key":"whitelist","config_hash":"h","json_configuration":{
			"host":"ibmi.example.com","port":446,"ratio":0.1,"ssl":true,"user":"POPSINK","password":"<redacted>","schemas":["MYLIB"],
			"whitelist":"MYLIB.A,MYLIB.B","note":"","ssh":null,"tags":[],"_topic_prefix":"abc",
			"advanced":{"resources":{"cpu":"1","memory":""},"node_selector":{"popsink.io/pool":"cdc"}}}}`,
		"/connectors/" + fakeTargetID: `{"id":"` + fakeTargetID + `","name":"lake","connector_type":"ICEBERG_TARGET","team_id":"` + fakeTeamID + `",
			"status":"paused","items_count":1,"topics_config_key":"topic","config_hash":"h2","json_configuration":{
			"catalog_type":"rest","uri":"https://catalog.example.com",
			"credential":{"valueFrom":{"secretName":"lake","key":"credential"}}}}`,
		"/connectors/" + fakeMongoID: `{"id":"` + fakeMongoID + `","name":"shop","connector_type":"MONGO_SOURCE","team_id":"` + fakeTeamID + `",
			"status":"live","items_count":2,"topics_config_key":"whitelist","config_hash":"h3","json_configuration":{
			"database":"shop","whitelist":"orders,orders_2026","auto_add_tables":{
			"enabled":true,"include_patterns":["order*"],"exclude_patterns":["_*_gho"],"manually_excluded":["orders_tmp"],
			"targets":["` + fakeTargetID + `"],"poll_interval_minutes":5,"max_tables":null,"subscription_template":{
			"target_table_name":"raw_{table}","smt_config":[{"path":"_id","key":"id"}],"error_table_enabled":false,"error_table_name":"",
			"apply_mapper":null,"follow_schema":true,"excluded_columns":null}}}}`,
		"/subscriptions/?env=" + fakeEnvID + "&page=1&search=orders&size=100": list(named(fakeSubID, "orders"), named("y", "orders_eu")),
		"/subscriptions/?env=" + fakeEnvID + "&page=1&search=twice&size=100":  list(named("id-2", "twice"), named("id-1", "twice")),
		"/subscriptions/" + fakeSubID: `{"id":"` + fakeSubID + `","name":"orders","status":"live","datamodel_id":"` + fakeDatamodelID + `",
			"targetId":"` + fakeTargetID + `","targetType":"ICEBERG_TARGET","target_table_name":"orders","enabled":true,"config_hash":"s",
			"error_table_enabled":true,"error_table_name":"orders_errors","consumer_id":null,"error_table_target_id":null,
			"iceberg":{"metadata_columns":true,"format_version":3,"partition_spec":[{"column":"day","transform":"day"}],"table_properties":{}},
			"smt_config":[{"key":"id","path":"ID","cast":"long","primary_key":true,"nullable":false,"static":"","static_on":"always"},
			{"key":"email","path":"EMAIL","encrypt_method":"aes-256-gcm","encrypt_key":"<redacted>","nullable":true},
			{"key":"label","concatenate_fields":[{"path":"A","static":""},{"path":"","static":"-"}]}]}`,
		"/datamodels/?env=" + fakeEnvID + "&page=1&search=orders&size=100": list(named(fakeDatamodelID, "orders")),
		"/datamodels/" + fakeDatamodelID:                                   `{"id":"` + fakeDatamodelID + `","name":"orders","enabled":true,"state":"live"}`,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("an adoption must not write, got %s %s", r.Method, r.URL)
		}
		if body, ok := answers[r.URL.RequestURI()]; ok {
			if !json.Valid([]byte(body)) {
				t.Errorf("invalid answer for %s", r.URL)
			}
			_, _ = w.Write([]byte(body))
			return
		}
		http.NotFound(w, r)
	})
}

// TestAccImportGeneratesConfiguration adopts every resource type by name, on a
// stubbed data-plane.
func TestAccImportGeneratesConfiguration(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC not set")
	}
	generated := adopt(t, startFakeDataPlane(t, fakeUIPipeline(t)), map[string]string{
		"popsink_env.prod":            "prod",
		"popsink_team.data":           "prod/data",
		"popsink_team_member.alice":   "prod/data/alice@example.com",
		"popsink_connector.ibmi":      "prod/ibmi/erp",
		"popsink_connector.lake":      fakeTargetID,
		"popsink_connector.shop":      fakeMongoID,
		"popsink_subscription.orders": "prod/orders",
		"popsink_datamodel.orders":    "prod/orders",
	})
	for _, want := range []string{
		`host\s+= "ibmi.example.com"`, `password\s+= "<redacted>"`, `ratio\s+= 0.1`, `whitelist\s+= "MYLIB.A,MYLIB.B"`,
		`popsink.io/pool"?\s+= "cdc"`, `(?s)secret_refs = \{\s+credential = \{\s+key\s+= "credential"\s+name = "lake"`,
		`target_table_name\s+= "raw_\{table\}"`, `include_patterns\s+= \["order\*"\]`, `format_version\s+= 3`, `encrypt_method\s+= "aes-256-gcm"`,
	} {
		if !regexp.MustCompile(want).MatchString(generated) {
			t.Errorf("expected %s in the generated configuration", want)
		}
	}
	for _, unwanted := range []string{"_topic_prefix", "note ", "tags ", "ssh ", "memory ", "orders_2026", "orders_tmp"} {
		if strings.Contains(generated, unwanted) {
			t.Errorf("unexpected %s in the generated configuration", unwanted)
		}
	}
	if t.Failed() {
		t.Log(generated)
	}
}

// TestAccImportPipeline adopts, by name, a pipeline Terraform does not know:
// an IBM i source, an Iceberg target and three tables between them, on the
// real data-plane.
func TestAccImportPipeline(t *testing.T) {
	config := subscriptionExamplesConfig(t, accName("adopt-team"))
	addresses := []string{
		"popsink_connector.ibmi_source", "popsink_connector.iceberg_target",
		"popsink_subscription.ibmi_orders", "popsink_subscription.ibmi_customers", "popsink_subscription.ibmi_invoices",
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTeamsAndConnectorsDestroyed,
		Steps: []resource.TestStep{{
			Config: config,
			Check: func(s *terraform.State) error {
				c, err := accClient()
				if err != nil {
					return err
				}
				env, err := c.GetEnv(context.Background(), accEnvID())
				if err != nil {
					return err
				}
				if env == nil {
					return fmt.Errorf("environment %s not found", accEnvID())
				}
				imports := map[string]string{}
				for _, address := range addresses {
					imports[address] = env.Name + "/" + s.RootModule().Resources[address].Primary.Attributes["name"]
				}
				adopt(t, accProviderConfig, imports)
				return nil
			},
		}},
	})
}
