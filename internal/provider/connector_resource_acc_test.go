package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccConnectorResource covers create + import + idempotency (which exercises
// the json_configuration diff-suppression path) against a live data-plane.
func TestAccConnectorResource(t *testing.T) {
	name := accName("conn")
	team := accName("conn-team")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTeamsAndConnectorsDestroyed,
		Steps: []resource.TestStep{
			{
				Config: testAccConnectorConfig(team, name, "orders"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("popsink_connector.test", "name", name),
					resource.TestCheckResourceAttr("popsink_connector.test", "connector_type", "KAFKA_SOURCE"),
					resource.TestCheckResourceAttrSet("popsink_connector.test", "id"),
					resource.TestCheckResourceAttrSet("popsink_connector.test", "status"),
				),
			},
			{
				// Re-applying the identical config must produce no diff; this
				// exercises Read's json_configuration diff-suppression.
				Config:   testAccConnectorConfig(team, name, "orders"),
				PlanOnly: true,
			},
			{
				ResourceName:      "popsink_connector.test",
				ImportState:       true,
				ImportStateVerify: true,
				// The API redacts credentials and normalizes json_configuration
				// on read, so the imported value can't match the config verbatim.
				// Computed lifecycle attributes are also not part of import.
				// items_count is a server-side counter that moves on its own
				// after create (the data-plane counts the connector's
				// datamodels asynchronously).
				ImportStateVerifyIgnore: []string{"json_configuration", "configuration", "desired_state", "state_timeout", "items_count"},
			},
		},
	})
}

func testAccConnectorConfig(team, name, topic string) string {
	return fmt.Sprintf(`
%s

resource "popsink_team" "test" {
  name        = %q
  description = "acceptance test team"
  env_id      = %q
}

resource "popsink_connector" "test" {
  name           = %q
  connector_type = "KAFKA_SOURCE"
  team_id        = popsink_team.test.id

  json_configuration = jsonencode({
    bootstrap_servers = "kafka.internal:9092"
    topic             = %q
  })
}
`, accProviderConfig, team, accEnvID(), name, topic)
}
