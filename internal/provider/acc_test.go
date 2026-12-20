package provider

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

// accNamePrefix marks every object an acceptance test creates. The sweeper
// deletes objects with this prefix and nothing else.
const accNamePrefix = "tf-acc-"

// testAccProtoV6ProviderFactories wires the provider into the acceptance-test
// harness under the "popsink" name.
var testAccProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"popsink": providerserver.NewProtocol6WithError(New("test")()),
}

// testAccPreCheck fails fast when the settings required to reach a live
// data-plane are missing. Acceptance tests only run when TF_ACC=1 (enforced by
// the testing framework); this additionally requires connectivity config and
// the dedicated test environment every test writes into.
func testAccPreCheck(t *testing.T) {
	t.Helper()
	for _, name := range []string{"POPSINK_BASE_URL", "POPSINK_TEST_ENV_ID"} {
		if os.Getenv(name) == "" {
			t.Fatalf("%s must be set for acceptance tests", name)
		}
	}
	if os.Getenv("POPSINK_API_KEY") == "" && os.Getenv("POPSINK_TOKEN") == "" {
		t.Fatal("POPSINK_API_KEY or POPSINK_TOKEN must be set for acceptance tests")
	}
}

// accProviderConfig is an empty provider block; connectivity comes from
// POPSINK_BASE_URL / POPSINK_API_KEY or POPSINK_TOKEN / POPSINK_INSECURE in the
// environment.
const accProviderConfig = `
provider "popsink" {}
`

// accName returns a unique object name for one test run, so concurrent runs
// and leftovers of a crashed run never collide on a name.
func accName(kind string) string {
	return acctest.RandomWithPrefix(accNamePrefix + kind)
}

// accEnvID is the dedicated test environment the suite writes into.
func accEnvID() string {
	return os.Getenv("POPSINK_TEST_ENV_ID")
}

// accClient is an API client built from the same environment as the provider
// (an organization API key when POPSINK_API_KEY is set, else POPSINK_TOKEN),
// for checks, out-of-band changes and the sweepers.
func accClient() (*client.Client, error) {
	baseURL := os.Getenv("POPSINK_BASE_URL")
	insecure := os.Getenv("POPSINK_INSECURE") == "true"
	if apiKey := os.Getenv("POPSINK_API_KEY"); apiKey != "" {
		return client.NewClientWithAPIKey(context.Background(), baseURL, apiKey, insecure)
	}
	return client.NewClient(baseURL, os.Getenv("POPSINK_TOKEN"), insecure), nil
}

// requireEnv skips the test unless the named environment variable is set,
// returning its value. Used for acceptance tests that need a pre-existing
// resource id (e.g. a datamodel, which has no create endpoint).
func requireEnv(t *testing.T, name string) string {
	t.Helper()
	v := os.Getenv(name)
	if v == "" {
		t.Skipf("%s not set; skipping (provide it to run this acceptance test)", name)
	}
	return v
}

// testAccCheckDestroyed returns a CheckDestroy that fails when any resource of
// the given type is still readable on the data-plane after destroy. get
// returns found=false on 404.
func testAccCheckDestroyed(resourceType string, get func(ctx context.Context, c *client.Client, id string) (bool, error)) func(*terraform.State) error {
	return func(s *terraform.State) error {
		c, err := accClient()
		if err != nil {
			return err
		}
		for name, rs := range s.RootModule().Resources {
			if rs.Type != resourceType {
				continue
			}
			found, err := get(context.Background(), c, rs.Primary.ID)
			if err != nil {
				return fmt.Errorf("checking %s (%s) was destroyed: %w", name, rs.Primary.ID, err)
			}
			if found {
				return fmt.Errorf("%s (%s) still exists after destroy", name, rs.Primary.ID)
			}
		}
		return nil
	}
}

func teamExists(ctx context.Context, c *client.Client, id string) (bool, error) {
	t, err := c.GetTeam(ctx, id)
	return t != nil, err
}

func envExists(ctx context.Context, c *client.Client, id string) (bool, error) {
	e, err := c.GetEnv(ctx, id)
	return e != nil, err
}

func connectorExists(ctx context.Context, c *client.Client, id string) (bool, error) {
	conn, err := c.GetConnector(ctx, id)
	return conn != nil, err
}

// testAccCheckTeamsAndConnectorsDestroyed checks both resource types a
// connector config creates.
func testAccCheckTeamsAndConnectorsDestroyed(s *terraform.State) error {
	if err := testAccCheckDestroyed("popsink_connector", connectorExists)(s); err != nil {
		return err
	}
	return testAccCheckDestroyed("popsink_team", teamExists)(s)
}
