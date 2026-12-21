package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// backfillActionConfig is a backfill action and a resource whose creation, or
// change of input, invokes it.
func backfillActionConfig(input, selection string) string {
	return fmt.Sprintf(`
action "popsink_backfill" "test" {
  config {
    %s
  }
}

resource "terraform_data" "reload" {
  input = %q
  lifecycle {
    action_trigger {
      events  = [after_create, after_update]
      actions = [action.popsink_backfill.test]
    }
  }
}
`, selection, input)
}

// startFakeDataPlane serves f and returns the provider block to reach it.
func startFakeDataPlane(t *testing.T, f http.Handler) string {
	t.Helper()
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	t.Setenv("POPSINK_API_KEY", "")
	t.Setenv("POPSINK_TOKEN", "")
	return fmt.Sprintf("provider \"popsink\" {\n  base_url = %q\n  token = \"tok\"\n}\n", server.URL)
}

func checkTriggers(f *fakeBackfills, want int) resource.TestCheckFunc {
	return func(*terraform.State) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(f.triggers) != want {
			return fmt.Errorf("expected %d backfills started, got %d", want, len(f.triggers))
		}
		return nil
	}
}

// TestAccBackfillRunLifecycle runs Terraform against a stubbed data-plane: a
// backfill starts per trigger value, and nothing else starts one.
func TestAccBackfillRunLifecycle(t *testing.T) {
	f := &fakeBackfills{script: []string{fakeItem("item-1", "completed", `,"run_id":"run-1"`)}}
	provider := startFakeDataPlane(t, f)
	config := func(trigger, extra string) string {
		return provider + fmt.Sprintf(`
resource "popsink_backfill_run" "test" {
  subscription_id = "sub-1"
  trigger         = %q
  %s
}
`, trigger, extra)
	}
	const name = "popsink_backfill_run.test"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config("1", `timeout = "soon"`), ExpectError: regexp.MustCompile("Invalid timeout")},
			{Config: config("1", `target_connector_id = "t"`), ExpectError: regexp.MustCompile("datamodel_id")},
			{
				Config: config("1", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					checkTriggers(f, 1),
					resource.TestCheckResourceAttr(name, "id", fakeRunID),
					resource.TestCheckResourceAttr(name, "mode", "append"),
					resource.TestCheckNoResourceAttr(name, "rows_written"),
				),
			},
			{Config: config("1", ""), PlanOnly: true},
			// A new timeout is recorded, and starts nothing.
			{Config: config("1", `timeout = "2h"`), Check: checkTriggers(f, 1)},
			{Config: config("2", `timeout = "2h"`), Check: checkTriggers(f, 2)},
		},
	})
}

// TestAccBackfillRunRefusedThenRetried checks a refusal fails the apply with
// the data-plane's reason, and that the next apply tries again.
func TestAccBackfillRunRefusedThenRetried(t *testing.T) {
	f := &fakeBackfills{
		triggerRefusals: []fakeRefusal{{400, "lake: this destination cannot be emptied."}},
		script:          []string{completedItem(7)},
	}
	config := startFakeDataPlane(t, f) + `
resource "popsink_backfill_run" "test" {
  datamodel_id = "dm-1"
  trigger      = "1"
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config, ExpectError: regexp.MustCompile(`lake: this destination cannot be emptied\.`)},
			{Config: config, Check: resource.ComposeAggregateTestCheckFunc(
				checkTriggers(f, 1),
				resource.TestCheckResourceAttr("popsink_backfill_run.test", "rows_written", "7"),
			)},
		},
	})
}

// TestAccBackfillActionLifecycle invokes the action through action_trigger
// against a stubbed data-plane.
func TestAccBackfillActionLifecycle(t *testing.T) {
	f := &fakeBackfills{script: []string{completedItem(7)}}
	provider := startFakeDataPlane(t, f)
	// The action reads the resource that triggers it, as it does for a
	// subscription loaded right after its creation.
	selection := `subscription_id = "sub-${terraform_data.reload.id}"`

	resource.Test(t, resource.TestCase{
		TerraformVersionChecks:   actionVersionChecks(t),
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: provider + backfillActionConfig("1", `mode = "append"`), ExpectError: regexp.MustCompile("subscription_id")},
			{Config: provider + backfillActionConfig("1", selection), Check: checkTriggers(f, 1)},
			{Config: provider + backfillActionConfig("1", selection), PlanOnly: true},
			{Config: provider + backfillActionConfig("2", selection), Check: checkTriggers(f, 2)},
			{
				PreConfig: func() {
					f.mu.Lock()
					defer f.mu.Unlock()
					f.previewSkipped = `{"datamodel_name":"ORDERS","reason":"not_loadable","detail":"No loader here."}`
				},
				Config:      provider + backfillActionConfig("3", selection),
				ExpectError: regexp.MustCompile(`(?s)Backfill Refused.*No loader here\.`),
			},
		},
	})
}

// TestAccBackfillIceberg loads one Iceberg table on the real data-plane, with
// the resource. It requires POPSINK_TEST_BACKFILL_SUBSCRIPTION_ID: a running
// subscription of a small table into an Iceberg target, both connectors live.
func TestAccBackfillIceberg(t *testing.T) {
	subscriptionID := requireEnv(t, "POPSINK_TEST_BACKFILL_SUBSCRIPTION_ID")

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
%s

resource "popsink_backfill_run" "test" {
  subscription_id = %q
  trigger         = %q
  timeout         = "20m"
}
`, accProviderConfig, subscriptionID, accName("backfill")),
				Check: resource.TestCheckResourceAttrSet("popsink_backfill_run.test", "id"),
			},
		},
	})
}

// TestAccBackfillIcebergAction is TestAccBackfillIceberg with the action.
func TestAccBackfillIcebergAction(t *testing.T) {
	subscriptionID := requireEnv(t, "POPSINK_TEST_BACKFILL_SUBSCRIPTION_ID")

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		TerraformVersionChecks:   actionVersionChecks(t),
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: accProviderConfig + backfillActionConfig("1",
				fmt.Sprintf("subscription_id = %q\n    timeout = \"20m\"", subscriptionID)),
		}},
	})
}

// TestAccBackfillRefused checks the real data-plane's refusal fails the apply:
// the example IBM i source is stopped, so its tables cannot be loaded.
func TestAccBackfillRefused(t *testing.T) {
	config := subscriptionExamplesConfig(t, accName("backfill-team"))

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTeamsAndConnectorsDestroyed,
		Steps: []resource.TestStep{
			{
				Config: config + `
resource "popsink_backfill_run" "refused" {
  subscription_id = popsink_subscription.ibmi_orders.id
  trigger         = "1"
}
`,
				ExpectError: regexp.MustCompile(`(?s)Backfill Refused.*cannot load this selection`),
			},
		},
	})
}

// actionVersionChecks skips a test of an action where there are none: Terraform
// before 1.14, and OpenTofu whatever its version.
func actionVersionChecks(t *testing.T) []tfversion.TerraformVersionCheck {
	t.Helper()
	if strings.Contains(os.Getenv("TF_ACC_PROVIDER_HOST"), "opentofu") {
		t.Skip("OpenTofu has no provider actions")
	}
	return []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_14_0)}
}
