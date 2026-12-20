package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccEnvResource covers create + import for an environment with a plaintext
// broker configuration.
//
// It only runs when POPSINK_TEST_ENV_CREATE is set: with an organization API
// key, the data-plane lets the key create an environment but gives it no role
// on it, so the key can neither read nor delete what it created, and every run
// would leave an environment behind that the sweeper cannot see. Run it with
// credentials that keep access to the environments they create.
func TestAccEnvResource(t *testing.T) {
	requireEnv(t, "POPSINK_TEST_ENV_CREATE")
	name := accName("env")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDestroyed("popsink_env", envExists),
		Steps: []resource.TestStep{
			{
				Config: testAccEnvConfig(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("popsink_env.test", "name", name),
					resource.TestCheckResourceAttrSet("popsink_env.test", "id"),
					resource.TestCheckResourceAttr("popsink_env.test", "retention_configuration.bootstrap_server", "kafka.internal:9092"),
				),
			},
			{
				ResourceName:      "popsink_env.test",
				ImportState:       true,
				ImportStateVerify: true,
				// Credentials are stripped from the read shape, so they can't be
				// verified against the imported state.
				ImportStateVerifyIgnore: []string{
					"retention_configuration.sasl_username",
					"retention_configuration.sasl_password",
					"retention_configuration.ca_cert",
					"retention_configuration.cert",
					"retention_configuration.key",
				},
			},
		},
	})
}

func testAccEnvConfig(name string) string {
	return fmt.Sprintf(`
%s

resource "popsink_env" "test" {
  name = %q

  retention_configuration = {
    bootstrap_server = "kafka.internal:9092"
  }
}
`, accProviderConfig, name)
}
