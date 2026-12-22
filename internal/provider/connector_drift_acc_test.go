package provider

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

const driftResource = "popsink_connector.test"

// emptyPlans are n plans in a row, each with its own refresh, all empty.
func emptyPlans(config string, n int) []resource.TestStep {
	steps := make([]resource.TestStep, n)
	for i := range steps {
		steps[i] = resource.TestStep{Config: config, PlanOnly: true}
	}
	return steps
}

// revertsDrift changes the connector outside Terraform, then applies the same
// configuration: the plan must update the connector and the apply restore it.
func revertsDrift(config string, change func(), check resource.TestCheckFunc) resource.TestStep {
	return resource.TestStep{
		PreConfig: change,
		Config:    config,
		ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
			plancheck.ExpectResourceAction(driftResource, plancheck.ResourceActionUpdate),
		}},
		Check: check,
	}
}

// TestAccConnectorDriftLifecycle runs Terraform against a stubbed data-plane.
func TestAccConnectorDriftLifecycle(t *testing.T) {
	for name, configuration := range map[string]string{
		"configuration": `
  configuration = {
    host      = "ibmi.invalid"
    port      = 446
    schemas   = tolist(["MYLIB"])
    whitelist = "MYLIB.A, MYLIB.B"
    advanced  = { cpu = "1", memory = "2Gi" }
  }
  sensitive_configuration = { password = "s3cret" }`,
		"json_configuration": `
  json_configuration = jsonencode({
    host      = "ibmi.invalid"
    port      = 446
    schemas   = ["MYLIB"]
    whitelist = "MYLIB.A, MYLIB.B"
    advanced  = { cpu = "1", memory = "2Gi" }
    password  = "s3cret"
  })`,
	} {
		for _, noHash := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/noHash=%t", name, noHash), func(t *testing.T) {
				f := &fakeConnector{noHash: noHash}
				config := startFakeDataPlane(t, f) + `
resource "popsink_connector" "test" {
  name           = "c"
  connector_type = "IBMI_SOURCE"
  team_id        = "team-1"
` + configuration + `
}
`
				stored := func(patches int, want map[string]any) resource.TestCheckFunc {
					return func(*terraform.State) error {
						f.mu.Lock()
						defer f.mu.Unlock()
						if f.patches != patches {
							return fmt.Errorf("%d configuration writes, want %d", f.patches, patches)
						}
						for key, value := range want {
							if hashJSON(f.stored[key]) != hashJSON(value) {
								return fmt.Errorf("%s is %v on the data-plane, want %v", key, f.stored[key], value)
							}
						}
						return nil
					}
				}

				steps := slices.Concat([]resource.TestStep{{Config: config, Check: stored(0, nil)}}, emptyPlans(config, 10), []resource.TestStep{
					revertsDrift(config, f.change(func(c map[string]any) {
						c["host"] = "elsewhere.invalid"
						c["schemas"] = []any{"OTHER"}
						c["advanced"] = map[string]any{"cpu": "4", "memory": "2Gi"}
					}), stored(1, map[string]any{
						"host": "ibmi.invalid", "schemas": []any{"MYLIB"}, "password": "s3cret",
						"advanced": map[string]any{"cpu": "1", "memory": "2Gi"},
					})),
					{Config: config, PlanOnly: true},
					// A default the configuration leaves out, and an option added.
					revertsDrift(config, f.change(func(c map[string]any) {
						c["snapshot_mode"] = "never"
						c["ssl"] = true
					}), stored(2, map[string]any{"snapshot_mode": "initial", "ssl": nil})),
					revertsDrift(config, f.change(func(c map[string]any) { c["whitelist"] = "MYLIB.B" }),
						stored(3, map[string]any{"whitelist": "MYLIB.B,MYLIB.A"})),
					// What no apply could undo, or Terraform does not see, plans nothing.
					{
						PreConfig: f.change(func(c map[string]any) {
							c["whitelist"] = "MYLIB.B,MYLIB.A,MYLIB.C"
							c["password"] = "rotated"
							c["_topic_prefix"] = "def"
						}),
						Config: config, PlanOnly: true,
					},
				})
				resource.Test(t, resource.TestCase{
					ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
					Steps:                    steps,
				})
			})
		}
	}
}

// TestAccConnectorDrift changes a field through the API, as the UI does: the
// plan shows it and the apply reverts it. With no change, ten plans are empty.
func TestAccConnectorDrift(t *testing.T) {
	team := accName("drift-team")
	block := exampleConnector(t, "ibmi_source", accName("drift"))
	config := exampleConnectorConfig(team, withDesiredState(block, connectorStateStopped))

	var id, host string
	remember := func(s *terraform.State) error {
		id = s.RootModule().Resources[driftResource].Primary.ID
		c, err := accClient()
		if err != nil {
			return err
		}
		connector, err := c.GetConnector(context.Background(), id)
		if err != nil {
			return err
		}
		if connector == nil {
			return fmt.Errorf("connector %s not found", id)
		}
		current, _ := connector.JsonConfiguration["host"].(string)
		if host != "" && current != host {
			return fmt.Errorf("host is %q on the data-plane, want %q", current, host)
		}
		host = current
		return nil
	}

	steps := slices.Concat([]resource.TestStep{{Config: config, Check: remember}}, emptyPlans(config, 10), []resource.TestStep{
		revertsDrift(config, func() {
			c, err := accClient()
			if err != nil {
				t.Fatal(err)
			}
			connector, err := c.GetConnector(context.Background(), id)
			if err != nil || connector == nil {
				t.Fatalf("reading connector %s: %v", id, err)
			}
			// The redacted password sent back keeps the stored one.
			connector.JsonConfiguration["host"] = "moved.invalid"
			if _, err := c.UpdateConnector(context.Background(), id,
				&client.ConnectorUpdate{JsonConfiguration: &connector.JsonConfiguration}); err != nil {
				t.Fatal(err)
			}
		}, remember),
		{Config: config, PlanOnly: true},
	})
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTeamsAndConnectorsDestroyed,
		Steps:                    steps,
	})
}

// TestAccConnectorFailedStartIsNotOrphaned runs Terraform against a stubbed
// data-plane that refuses to start the connector: the next apply must replace
// the connector, not create a second one beside it.
func TestAccConnectorFailedStartIsNotOrphaned(t *testing.T) {
	f := &fakeConnector{}
	provider := startFakeDataPlane(t, f)
	config := func(desiredState string) string {
		return provider + fmt.Sprintf(`
resource "popsink_connector" "test" {
  name           = "c"
  connector_type = "IBMI_SOURCE"
  team_id        = "team-1"
  desired_state  = %q
  configuration  = { host = "ibmi.invalid" }
}
`, desiredState)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config(connectorStateRunning), ExpectError: regexp.MustCompile("Error Setting Connector State")},
			{
				Config: config(connectorStateStopped),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(driftResource, plancheck.ResourceActionReplace),
				}},
				Check: func(*terraform.State) error {
					f.mu.Lock()
					defer f.mu.Unlock()
					if f.orphans != 0 {
						return fmt.Errorf("%d connectors left behind on the data-plane", f.orphans)
					}
					return nil
				},
			},
		},
	})
}
