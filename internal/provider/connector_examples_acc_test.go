package provider

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// The first self-hosted customer's connectors (DEV-1050): IBM i and MongoDB
// sources, an Iceberg target on ADLS behind Snowflake Open Catalog. Each test
// applies the block of examples/connectors.tf itself, so the published example
// is what the data-plane accepts.
//
// The hosts are rewritten to the reserved .invalid domain: the data-plane lets
// a name that does not resolve through its SSRF guard (it may only resolve on
// the worker's network), and nothing tries to reach a real system.

// exampleConnector returns the popsink_connector block named name from
// examples/connectors.tf, renamed "test", owned by popsink_team.test, with
// every variable replaced by a literal and every host made unresolvable.
func exampleConnector(t *testing.T, name, connectorName string) string {
	t.Helper()
	return exampleConnectorAs(t, name, "test", connectorName)
}

// exampleConnectorAs is exampleConnector with the block labelled label, for a
// configuration that holds several connectors.
func exampleConnectorAs(t *testing.T, name, label, connectorName string) string {
	t.Helper()
	raw, err := os.ReadFile("../../examples/connectors.tf")
	if err != nil {
		t.Fatalf("reading the examples: %v", err)
	}
	// Git may check the file out with CRLF line endings (Windows runners).
	examples := strings.ReplaceAll(string(raw), "\r\n", "\n")
	block := regexp.MustCompile(`(?s)resource "popsink_connector" "` + name + `" \{.*?\n\}\n`).FindString(examples)
	if block == "" {
		t.Fatalf("examples/connectors.tf has no popsink_connector.%s", name)
	}

	block = strings.Replace(block, `"popsink_connector" "`+name+`"`, `"popsink_connector" "`+label+`"`, 1)
	block = regexp.MustCompile(`(?m)^  name(\s+)= ".*"$`).ReplaceAllString(block, `  name$1= "`+connectorName+`"`)
	block = strings.ReplaceAll(block, "popsink_team.example.id", "popsink_team.test.id")
	block = regexp.MustCompile(`var\.(\w+)`).ReplaceAllString(block, `"tf-acc-$1"`)
	block = regexp.MustCompile(`([a-z0-9-]+\.)*(example|snowflakecomputing)\.com`).ReplaceAllString(block, "${2}.invalid")
	return block
}

func exampleConnectorConfig(team, connector string) string {
	return fmt.Sprintf(`
%s

resource "popsink_team" "test" {
  name        = %q
  description = "acceptance test team"
  env_id      = %q
}

%s
`, accProviderConfig, team, accEnvID(), connector)
}

// withDesiredState sets the example's desired_state, so one test can stop and
// start the worker.
func withDesiredState(block, state string) string {
	return regexp.MustCompile(`(?m)^  desired_state = ".*"$`).ReplaceAllString(block, `  desired_state = "`+state+`"`)
}

// TestAccConnectorExampleIBMi applies the IBM i example, then stops and starts
// its worker through desired_state.
func TestAccConnectorExampleIBMi(t *testing.T) {
	team := accName("ibmi-team")
	name := accName("ibmi")
	block := exampleConnector(t, "ibmi_source", name)
	if !strings.Contains(block, "desired_state") {
		t.Fatal("the IBM i example no longer sets desired_state; this test drives start/stop through it")
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTeamsAndConnectorsDestroyed,
		Steps: []resource.TestStep{
			{
				Config: exampleConnectorConfig(team, withDesiredState(block, connectorStateStopped)),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("popsink_connector.test", "connector_type", "IBMI_SOURCE"),
					resource.TestCheckResourceAttr("popsink_connector.test", "desired_state", connectorStateStopped),
					resource.TestCheckResourceAttr("popsink_connector.test", "status", connectorStatusPaused),
					resource.TestCheckResourceAttrSet("popsink_connector.test", "id"),
				),
			},
			{
				// No diff on a re-plan: the configuration object is compared as
				// configured, not as the data-plane reads it back.
				Config:   exampleConnectorConfig(team, withDesiredState(block, connectorStateStopped)),
				PlanOnly: true,
			},
			{
				// The host does not exist, so the worker cannot go live: started,
				// it settles on "live" or "error" (the provider warns on error).
				Config: exampleConnectorConfig(team, withDesiredState(block, connectorStateRunning)),
				Check:  resource.TestCheckResourceAttr("popsink_connector.test", "desired_state", connectorStateRunning),
			},
			{
				Config: exampleConnectorConfig(team, withDesiredState(block, connectorStateStopped)),
				Check:  resource.TestCheckResourceAttr("popsink_connector.test", "status", connectorStatusPaused),
			},
		},
	})
}

// TestAccConnectorExampleMongo applies the MongoDB example, nested
// collection_schemas included.
func TestAccConnectorExampleMongo(t *testing.T) {
	team := accName("mongo-team")
	name := accName("mongo")
	config := exampleConnectorConfig(team, exampleConnector(t, "mongo_source", name))

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTeamsAndConnectorsDestroyed,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("popsink_connector.test", "connector_type", "MONGO_SOURCE"),
					resource.TestCheckResourceAttrSet("popsink_connector.test", "id"),
				),
			},
			{Config: config, PlanOnly: true},
		},
	})
}

// TestAccConnectorExampleIceberg applies the Iceberg example: a REST catalog
// (Snowflake Open Catalog) and static ADLS service-principal storage.
func TestAccConnectorExampleIceberg(t *testing.T) {
	team := accName("iceberg-team")
	name := accName("iceberg")
	config := exampleConnectorConfig(team, exampleConnector(t, "iceberg_target", name))

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTeamsAndConnectorsDestroyed,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("popsink_connector.test", "connector_type", "ICEBERG_TARGET"),
					resource.TestCheckResourceAttrSet("popsink_connector.test", "id"),
				),
			},
			{Config: config, PlanOnly: true},
		},
	})
}

// TestAccConnectorWrongFieldIsNamed checks DEV-1050's "a wrong field gives an
// error naming that field", through both shapes of data-plane refusal: the
// create route's own (IBM i schemas given as a string) and the per-type
// validation of check-credentials (an Iceberg storage_type it does not know).
func TestAccConnectorWrongFieldIsNamed(t *testing.T) {
	team := accName("wrong-team")

	ibmi, iceberg := wrongFieldConnectors(t)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTeamsAndConnectorsDestroyed,
		Steps: []resource.TestStep{
			{
				Config:      exampleConnectorConfig(team, ibmi),
				ExpectError: regexp.MustCompile(`(?s)Invalid Connector Configuration.*schemas`),
			},
			{
				Config:      exampleConnectorConfig(team, iceberg),
				ExpectError: regexp.MustCompile(`Invalid Connector Configuration Field "storage_type"`),
			},
		},
	})
}

// wrongFieldConnectors returns the IBM i example with schemas given as a
// string, and the Iceberg example with an unknown storage_type and
// validate_credentials on.
func wrongFieldConnectors(t *testing.T) (ibmi, iceberg string) {
	t.Helper()
	rewrite := func(block, old, replacement string) string {
		if !strings.Contains(block, old) {
			t.Fatalf("the example no longer contains %q", old)
		}
		return strings.Replace(block, old, replacement, 1)
	}
	ibmi = rewrite(exampleConnector(t, "ibmi_source", accName("wrong-ibmi")), `schemas = ["MYLIB"]`, `schemas = "MYLIB"`)
	iceberg = rewrite(exampleConnector(t, "iceberg_target", accName("wrong-iceberg")),
		`storage_type      = "adls"`, `storage_type      = "azure"`)
	iceberg = rewrite(iceberg, "  configuration = {", "  validate_credentials = true\n\n  configuration = {")
	return ibmi, iceberg
}
