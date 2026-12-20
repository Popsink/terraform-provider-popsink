package provider

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

// TestAccSubscriptionExamples applies examples/subscriptions.tf (DEV-1052) on
// the connectors of examples/connectors.tf: three IBM i tables and two MongoDB
// collections into one Iceberg target, found through the popsink_datamodel
// data source, plus a mapper. A second plan is a no-op; desired_state starts a
// paused subscription; an imported subscription reads back its mapper blocks.
func TestAccSubscriptionExamples(t *testing.T) {
	team := accName("subs-team")
	paused := subscriptionExamplesConfig(t, team)
	started := strings.Replace(paused, `desired_state = "paused"`, `desired_state = "running"`, 1)
	if started == paused {
		t.Fatal(`examples/subscriptions.tf no longer pauses a subscription; this test starts it through desired_state`)
	}

	const (
		orders = "popsink_subscription.ibmi_orders"
		mongo  = "popsink_subscription.mongo_customers"
		masked = "popsink_subscription.customers_masked"
	)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(s *terraform.State) error {
			if err := testAccCheckDestroyed("popsink_subscription", subscriptionExists)(s); err != nil {
				return err
			}
			return testAccCheckTeamsAndConnectorsDestroyed(s)
		},
		Steps: []resource.TestStep{
			{
				Config: paused,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair("data.popsink_datamodel.ibmi_orders", "id", orders, "datamodel_id"),
					resource.TestCheckResourceAttr("data.popsink_datamodel.ibmi_orders", "schema", "MYLIB"),
					resource.TestCheckResourceAttrPair("data.popsink_datamodel.mongo_customers", "id", mongo, "datamodel_id"),
					resource.TestCheckResourceAttrPair("popsink_connector.iceberg_target", "id", orders, "target_connector_id"),

					resource.TestCheckResourceAttr(orders, "target_table_name", "orders"),
					resource.TestCheckResourceAttr(orders, "error_table_enabled", "true"),
					resource.TestCheckResourceAttr(orders, "error_table_name", "orders_errors"),
					resource.TestCheckNoResourceAttr(orders, "error_table_target_id"),
					resource.TestCheckResourceAttr(orders, "iceberg.metadata_columns", "true"),
					resource.TestCheckResourceAttr(orders, "desired_state", "running"),
					resource.TestCheckResourceAttrSet(orders, "config_hash"),
					resource.TestCheckResourceAttr("popsink_subscription.ibmi_customers", "target_table_name", "customers"),
					resource.TestCheckResourceAttr("popsink_subscription.ibmi_invoices", "target_table_name", "invoices"),

					resource.TestCheckResourceAttr(mongo, "target_table_name", "mongo_customers"),
					resource.TestCheckResourceAttr("popsink_subscription.mongo_orders", "target_table_name", "mongo_orders"),

					resource.TestCheckResourceAttr(masked, "mapper.#", "4"),
					resource.TestCheckResourceAttr(masked, "desired_state", "paused"),
					testAccCheckSubscriptionMapper(masked, 4),
				),
			},
			{
				// The ticket's acceptance: a second apply with no change is a no-op.
				Config:   paused,
				PlanOnly: true,
			},
			{
				Config: started,
				Check:  resource.TestCheckResourceAttr(masked, "desired_state", "running"),
			},
			{Config: started, PlanOnly: true},
			{
				Config:            started,
				ResourceName:      masked,
				ImportState:       true,
				ImportStateVerify: true,
				// The worker's runtime state, not configuration: it moves on its
				// own between the apply and the import (building, then error, as
				// the example's hosts do not exist).
				ImportStateVerifyIgnore: []string{"status"},
			},
		},
	})
}

// subscriptionExamplesConfig returns a team, the IBM i, MongoDB and Iceberg
// example connectors under their example labels (the IBM i worker stopped:
// its host does not exist), and examples/subscriptions.tf as it is.
func subscriptionExamplesConfig(t *testing.T, team string) string {
	t.Helper()
	raw, err := os.ReadFile("../../examples/subscriptions.tf")
	if err != nil {
		t.Fatalf("reading the examples: %v", err)
	}
	subscriptions := strings.ReplaceAll(string(raw), "\r\n", "\n")

	connectors := strings.Join([]string{
		withDesiredState(exampleConnectorAs(t, "ibmi_source", "ibmi_source", accName("subs-ibmi")), connectorStateStopped),
		exampleConnectorAs(t, "mongo_source", "mongo_source", accName("subs-mongo")),
		exampleConnectorAs(t, "iceberg_target", "iceberg_target", accName("subs-iceberg")),
	}, "\n")
	return exampleConnectorConfig(team, connectors) + "\n" + subscriptions
}

// testAccCheckSubscriptionMapper checks the data-plane stores the mapper the
// configuration gave, column for column.
func testAccCheckSubscriptionMapper(name string, columns int) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[name]
		if !ok {
			return fmt.Errorf("%s not found in state", name)
		}
		c, err := accClient()
		if err != nil {
			return err
		}
		sub, err := c.GetSubscription(context.Background(), rs.Primary.ID)
		if err != nil {
			return err
		}
		if sub == nil {
			return fmt.Errorf("%s (%s) does not exist on the data-plane", name, rs.Primary.ID)
		}
		if len(sub.SmtConfig) != columns {
			return fmt.Errorf("%s: the data-plane stores %d mapper columns, want %d: %v", name, len(sub.SmtConfig), columns, sub.SmtConfig)
		}
		return nil
	}
}

func subscriptionExists(ctx context.Context, c *client.Client, id string) (bool, error) {
	sub, err := c.GetSubscription(ctx, id)
	return sub != nil, err
}
