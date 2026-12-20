package provider

import (
	"strings"
	"testing"
)

// TestExampleConnectorBlocks checks, without a data-plane, that the
// acceptance tests can read the DEV-1050 and DEV-1051 examples and rewrite
// them into self-contained configurations.
func TestExampleConnectorBlocks(t *testing.T) {
	for _, name := range []string{"ibmi_source", "mongo_source", "iceberg_target", "ibmi_source_write_only", "ibmi_source_secret_ref"} {
		t.Run(name, func(t *testing.T) {
			block := exampleConnector(t, name, "tf-acc-x")
			for _, leftover := range []string{"var.", ".com", "popsink_team.example", `"` + name + `"`} {
				if strings.Contains(block, leftover) {
					t.Errorf("rewritten block still contains %q:\n%s", leftover, block)
				}
			}
			for _, want := range []string{`resource "popsink_connector" "test"`, `name           = "tf-acc-x"`, "popsink_team.test.id", "configuration = {"} {
				if !strings.Contains(block, want) {
					t.Errorf("rewritten block lacks %q:\n%s", want, block)
				}
			}
		})
	}
	wrongFieldConnectors(t)

	wo := withVersion(withPassword(t, exampleConnector(t, "ibmi_source_write_only", "tf-acc-x"), "p2"), 7)
	for _, want := range []string{`password = "p2"`, "sensitive_configuration_wo_version = 7"} {
		if !strings.Contains(wo, want) {
			t.Errorf("write-only block lacks %q:\n%s", want, wo)
		}
	}
	if ref := exampleConnector(t, "ibmi_source_secret_ref", "tf-acc-x"); !strings.Contains(ref, `password = { name = "ibmi-credentials", key = "password" }`) {
		t.Errorf("the secret_refs acceptance tests rewrite a reference the example no longer has:\n%s", ref)
	}
}

// TestSubscriptionExamplesConfig checks, without a data-plane, that
// examples/subscriptions.tf composes with the connector examples it refers to
// into one self-contained configuration.
func TestSubscriptionExamplesConfig(t *testing.T) {
	config := subscriptionExamplesConfig(t, "tf-acc-team")
	for _, leftover := range []string{"var.", ".com", "popsink_team.example"} {
		if strings.Contains(config, leftover) {
			t.Errorf("configuration still contains %q", leftover)
		}
	}
	for _, label := range []string{"ibmi_source", "mongo_source", "iceberg_target"} {
		if !strings.Contains(config, `resource "popsink_connector" "`+label+`"`) {
			t.Errorf("configuration lacks popsink_connector.%s", label)
		}
	}
	if !strings.Contains(config, `desired_state = "stopped"`) {
		t.Error("the IBM i worker must be stopped: its host does not exist")
	}
	if !strings.Contains(config, "MYLIB.ORDERS,MYLIB.CUSTOMERS,MYLIB.INVOICES") {
		t.Error("the IBM i source must capture the three tables the subscriptions read")
	}
	for _, table := range []string{"ORDERS", "CUSTOMERS", "INVOICES"} {
		if !strings.Contains(config, `table               = "`+table+`"`) {
			t.Errorf("examples/subscriptions.tf no longer subscribes MYLIB.%s", table)
		}
	}
	// terraform-plugin-testing reads state through a shim that refuses a
	// string index: a for_each resource fails every check, import and the
	// final destroy of TestAccSubscriptionExamples.
	if strings.Contains(config, "for_each") {
		t.Error("examples/subscriptions.tf must not use for_each: the acceptance harness cannot read its state")
	}
}
