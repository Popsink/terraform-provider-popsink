package provider

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// The three ways of supplying a connector secret (DEV-1051), each applied
// from its examples/connectors.tf block. sensitive_configuration is also
// covered by every other example test (IBM i, MongoDB, Iceberg).

// testAccCheckNoSecretInState fails when any attribute of the connector in
// state holds secret: what `terraform show -json` prints comes from there.
func testAccCheckNoSecretInState(secret string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources["popsink_connector.test"]
		if !ok {
			return fmt.Errorf("popsink_connector.test not in state")
		}
		for name, value := range rs.Primary.Attributes {
			if strings.Contains(value, secret) {
				return fmt.Errorf("state attribute %s holds the secret", name)
			}
			if strings.Contains(value, "<redacted>") {
				return fmt.Errorf("state attribute %s holds the data-plane's <redacted> placeholder", name)
			}
		}
		return nil
	}
}

// withPassword sets the literal the example's var.ibmi_password was rewritten to.
func withPassword(t *testing.T, block, password string) string {
	t.Helper()
	const placeholder = `"tf-acc-ibmi_password"`
	if !strings.Contains(block, placeholder) {
		t.Fatalf("the example no longer takes its password from var.ibmi_password:\n%s", block)
	}
	return strings.Replace(block, placeholder, fmt.Sprintf("%q", password), 1)
}

func withVersion(block string, version int) string {
	return regexp.MustCompile(`(?m)^  sensitive_configuration_wo_version = \d+$`).
		ReplaceAllString(block, fmt.Sprintf("  sensitive_configuration_wo_version = %d", version))
}

// TestAccConnectorSecretSensitive applies the IBM i example, whose password is
// in sensitive_configuration: kept in state as configured, never the
// data-plane's <redacted> read-back.
func TestAccConnectorSecretSensitive(t *testing.T) {
	team := accName("sens-team")
	block := exampleConnector(t, "ibmi_source", accName("sens"))
	block = withDesiredState(block, connectorStateStopped)
	config := exampleConnectorConfig(team, block)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTeamsAndConnectorsDestroyed,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.TestCheckResourceAttr("popsink_connector.test",
					"sensitive_configuration.password", "tf-acc-ibmi_password"),
			},
			{
				// A refresh reads <redacted> back: the state must keep the value.
				RefreshState: true,
				Check: resource.TestCheckResourceAttr("popsink_connector.test",
					"sensitive_configuration.password", "tf-acc-ibmi_password"),
			},
			{Config: config, PlanOnly: true},
		},
	})
}

// TestAccConnectorSecretWriteOnly applies the write-only example, checks the
// state holds no trace of the password, then rotates it: a new value alone
// plans nothing, a new version updates the connector.
func TestAccConnectorSecretWriteOnly(t *testing.T) {
	team := accName("wo-team")
	block := exampleConnector(t, "ibmi_source_write_only", accName("wo"))
	first := "tf-acc-first-" + accName("pw")
	second := "tf-acc-second-" + accName("pw")
	config := func(password string, version int) string {
		return exampleConnectorConfig(team, withVersion(withPassword(t, block, password), version))
	}

	resource.Test(t, resource.TestCase{
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTeamsAndConnectorsDestroyed,
		Steps: []resource.TestStep{
			{
				Config: config(first, 1),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("popsink_connector.test", "id"),
					resource.TestCheckNoResourceAttr("popsink_connector.test", "sensitive_configuration_wo.%"),
					resource.TestCheckResourceAttr("popsink_connector.test", "sensitive_configuration_wo_version", "1"),
					testAccCheckNoSecretInState(first),
				),
			},
			{
				// Terraform cannot see a write-only value: without a version
				// bump, a new password plans nothing.
				Config:   config(second, 1),
				PlanOnly: true,
			},
			{
				Config: config(second, 2),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("popsink_connector.test", plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("popsink_connector.test", "sensitive_configuration_wo_version", "2"),
					testAccCheckNoSecretInState(first),
					testAccCheckNoSecretInState(second),
				),
			},
			{Config: config(second, 2), PlanOnly: true},
		},
	})
}

// TestAccConnectorSecretRefMissing applies the secret_refs example against a
// secret that does not exist: the data-plane checks references when the
// connector is saved, so the apply fails naming the secret. It needs no
// pre-existing secret, so it always runs.
func TestAccConnectorSecretRefMissing(t *testing.T) {
	team := accName("ref-team")
	missing := accName("missing")
	block := strings.Replace(exampleConnector(t, "ibmi_source_secret_ref", accName("ref")),
		`name = "ibmi-credentials"`, fmt.Sprintf("name = %q", missing), 1)
	if !strings.Contains(block, missing) {
		t.Fatal(`the secret_refs example no longer references the secret "ibmi-credentials"`)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTeamsAndConnectorsDestroyed,
		Steps: []resource.TestStep{
			{
				Config:      exampleConnectorConfig(team, block),
				ExpectError: regexp.MustCompile(regexp.QuoteMeta(missing)),
			},
		},
	})
}

// TestAccConnectorSecretRef applies the secret_refs example against an existing
// Kubernetes Secret in the data-plane's worker namespace, named by
// POPSINK_TEST_SECRET_NAME with the key POPSINK_TEST_SECRET_KEY; it is skipped
// otherwise. The state holds the reference and no secret value.
func TestAccConnectorSecretRef(t *testing.T) {
	secretName := requireEnv(t, "POPSINK_TEST_SECRET_NAME")
	secretKey := requireEnv(t, "POPSINK_TEST_SECRET_KEY")
	team := accName("ref-team")
	block := exampleConnector(t, "ibmi_source_secret_ref", accName("ref"))
	old := `password = { name = "ibmi-credentials", key = "password" }`
	if !strings.Contains(block, old) {
		t.Fatalf("the secret_refs example no longer contains %s", old)
	}
	block = strings.Replace(block, old, fmt.Sprintf("password = { name = %q, key = %q }", secretName, secretKey), 1)
	config := exampleConnectorConfig(team, block)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckTeamsAndConnectorsDestroyed,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("popsink_connector.test", "id"),
					resource.TestCheckResourceAttr("popsink_connector.test", "secret_refs.password.name", secretName),
					resource.TestCheckResourceAttr("popsink_connector.test", "secret_refs.password.key", secretKey),
					resource.TestCheckNoResourceAttr("popsink_connector.test", "sensitive_configuration.%"),
					testAccCheckNoSecretInState("<redacted>"),
				),
			},
			{RefreshState: true, Check: testAccCheckNoSecretInState("<redacted>")},
			{Config: config, PlanOnly: true},
		},
	})
}
