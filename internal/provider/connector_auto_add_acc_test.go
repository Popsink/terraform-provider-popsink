package provider

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const mysqlResource = `
resource "popsink_connector" "test" {
  name           = "c"
  connector_type = "MYSQL_SOURCE"
  team_id        = "team-1"
  configuration  = {
    host     = "mysql.invalid"
    database = "shop"
%s
  }
%s
}
`

// TestAccAutoAddTablesLifecycle runs Terraform against a stubbed data-plane:
// the tables it adds by itself plan nothing, a change of the option does.
func TestAccAutoAddTablesLifecycle(t *testing.T) {
	f := &fakeConnector{kind: "MYSQL_SOURCE"}
	provider := startFakeDataPlane(t, f)
	with := func(block string) string { return provider + fmt.Sprintf(mysqlResource, "", block) }
	full := with(`
  auto_add_tables = {
    enabled               = true
    include_patterns      = ["order*"]
    targets               = ["00000000-0000-4000-8000-000000000004"]
    poll_interval_minutes = 10
    subscription_template = {
      target_table_name = "raw_{table}"
      smt_config        = jsonencode([{ path = "id", key = "id", primary_key = true }])
    }
  }`)
	minimal := with("  auto_add_tables = { enabled = true }")
	owned := with(`  auto_add_tables = {
    enabled           = true
    manually_excluded = ["audit"]
  }`)

	// stored checks fields of the block; a nil want checks there is no block.
	stored := func(want map[string]any) resource.TestCheckFunc {
		return func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			block, ok := f.stored[configAutoAddTables].(map[string]any)
			if ok != (want != nil) {
				return fmt.Errorf("stored block is %v", f.stored[configAutoAddTables])
			}
			for key, value := range want {
				if hashJSON(block[key]) != hashJSON(value) {
					return fmt.Errorf("%s is %v on the data-plane, want %v", key, block[key], value)
				}
			}
			return nil
		}
	}
	edit := func(change func(block map[string]any)) func() {
		return f.change(func(c map[string]any) {
			block, _ := c[configAutoAddTables].(map[string]any)
			change(block)
		})
	}
	// Discovery adds tables; a deleted datamodel leaves the list and is excluded.
	discovery := func(tables string, excluded ...any) func() {
		return f.change(func(c map[string]any) {
			c["whitelist"] = tables
			block, _ := c[configAutoAddTables].(map[string]any)
			block["manually_excluded"] = excluded
		})
	}
	noop := func(config string, change func()) resource.TestStep {
		return resource.TestStep{PreConfig: change, Config: config, PlanOnly: true}
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: full, Check: stored(map[string]any{
				"enabled": true, "include_patterns": []any{"order*"}, "poll_interval_minutes": 10,
			})},
			noop(full, nil),
			noop(full, discovery("shop.orders,shop.orders_2026")),
			noop(full, discovery("shop.orders_2026", "orders")),

			// Changed outside Terraform: a field set, and one left to its default.
			revertsDrift(full, edit(func(b map[string]any) {
				b["include_patterns"] = []any{"*"}
				b["exclude_patterns"] = []any{}
				b[attrSubscriptionTemplate].(map[string]any)["follow_schema"] = true
			}), stored(map[string]any{
				"include_patterns": []any{"order*"}, "exclude_patterns": autoAddTablesDefaults["exclude_patterns"],
				"manually_excluded": []any{"orders"},
			})),
			noop(full, nil),

			// Fields removed go back to the default; the excluded tables stay so.
			{Config: minimal, Check: stored(map[string]any{
				"include_patterns": []any{"*"}, "targets": []any{}, "poll_interval_minutes": 5,
				"manually_excluded": []any{"orders"},
			})},
			noop(minimal, nil),
			revertsDrift(minimal, edit(func(b map[string]any) {
				b[attrSubscriptionTemplate].(map[string]any)["target_table_name"] = "x"
			}), nil),
			noop(minimal, nil),

			// Terraform owns the list once it is set.
			{Config: owned, Check: stored(map[string]any{"manually_excluded": []any{"audit"}})},
			noop(owned, nil),
			revertsDrift(owned, discovery("shop.orders", "audit", "orders"),
				stored(map[string]any{"manually_excluded": []any{"audit"}})),

			// Removed on the data-plane, then from the configuration.
			revertsDrift(owned, f.change(func(c map[string]any) { delete(c, configAutoAddTables) }),
				stored(map[string]any{"enabled": true})),
			{Config: with(""), Check: stored(nil)},
			noop(with(""), nil),
			revertsDrift(with(""), f.change(func(c map[string]any) {
				c[configAutoAddTables] = map[string]any{"enabled": true, "manually_excluded": []any{"a"}}
			}), stored(nil)),
		},
	})
}

// TestAccAutoAddTablesInvalid checks what is refused at plan time.
func TestAccAutoAddTablesInvalid(t *testing.T) {
	provider := startFakeDataPlane(t, &fakeConnector{})
	config := func(inConfiguration, block string) string {
		return provider + fmt.Sprintf(mysqlResource, inConfiguration, block)
	}
	enabled := "  auto_add_tables = { enabled = true }"
	step := func(config, want string) resource.TestStep {
		return resource.TestStep{Config: config, PlanOnly: true, ExpectError: regexp.MustCompile(want)}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			step(strings.Replace(config("", enabled), "MYSQL_SOURCE", "MARIADB_SOURCE", 1), `not to\s+MARIADB_SOURCE`),
			step(config("    auto_add_tables = { enabled = false }", enabled), "Duplicate Configuration Key"),
			step(config("", "  auto_add_tables = {\n enabled = true\n poll_interval_minutes = 0\n }"), `between 1 and\s+1440`),
			step(config("", "  auto_add_tables = {\n enabled = true\n include_patterns = []\n }"), "at least 1"),
			step(config("", `  auto_add_tables = {
    enabled               = true
    subscription_template = { smt_config = "{" }
  }`), "Invalid smt_config"),
		},
	})
}

// TestAccAutoAddTables stores the option on the real data-plane, switched off:
// switched on, it lists the source's tables, and the example's host does not
// exist.
func TestAccAutoAddTables(t *testing.T) {
	team := accName("auto-add-team")
	example := exampleConnector(t, "mongo_source", accName("auto-add"))
	with := func(block string) string {
		end := strings.LastIndex(example, "}")
		return exampleConnectorConfig(team, example[:end]+block+"\n}\n")
	}
	smt, err := json.Marshal([]map[string]any{{"path": "_id", "key": "id", "primary_key": true}})
	if err != nil {
		t.Fatal(err)
	}
	block := fmt.Sprintf(`
  auto_add_tables = {
    enabled               = false
    include_patterns      = ["order*"]
    poll_interval_minutes = 30
    subscription_template = {
      target_table_name = "raw_{table}"
      smt_config        = %q
    }
  }`, smt)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTeamsAndConnectorsDestroyed,
		Steps: []resource.TestStep{
			{
				Config: with(block),
				Check:  resource.TestCheckResourceAttr("popsink_connector.test", "auto_add_tables.poll_interval_minutes", "30"),
			},
			{Config: with(block), PlanOnly: true},
			{
				Config: with("  auto_add_tables = { enabled = false }"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("popsink_connector.test", plancheck.ResourceActionUpdate),
				}},
			},
			{Config: with("  auto_add_tables = { enabled = false }"), PlanOnly: true},
			{Config: with("")},
			{Config: with(""), PlanOnly: true},
		},
	})
}
