package provider

import (
	"strings"
	"testing"
)

// TestExampleConnectorBlocks checks, without a data-plane, that the
// acceptance tests can read the three DEV-1050 examples and rewrite them into
// self-contained configurations.
func TestExampleConnectorBlocks(t *testing.T) {
	for _, name := range []string{"ibmi_source", "mongo_source", "iceberg_target"} {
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
}
