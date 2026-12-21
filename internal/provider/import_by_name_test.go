package provider

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

func TestImportID(t *testing.T) {
	server := httptest.NewServer(fakeUIPipeline(t))
	t.Cleanup(server.Close)
	c := client.NewClient(server.URL, "tok", false)

	for raw, want := range map[string]string{
		fakeSubID:     fakeSubID,
		"prod/orders": fakeSubID,
		"orders":      `Expected the subscription's id or "<environment name>/<subscription name>"`,
		"/orders":     "Expected the subscription's id",
		"prod/":       "Expected the subscription's id",
		"dev/orders":  `No environment named "dev"`,
		"prod/twice":  "2 subscriptions are named \"twice\" in the environment \"prod\". Import the one you want by id: id-1, id-2.",
	} {
		var diags diag.Diagnostics
		id, ok := importID(context.Background(), c, "subscription", raw, subscriptionIDsByName(c), &diags)
		switch {
		case ok && id != want:
			t.Errorf("%q: got %q, want %q", raw, id, want)
		case !ok && (!diags.HasError() || !strings.Contains(diags.Errors()[0].Detail(), want)):
			t.Errorf("%q: got %v, want %q", raw, diags, want)
		}
	}

	var diags diag.Diagnostics
	if _, ok := importID(context.Background(), c, "connector", "prod/nope", connectorIDsByName(c), &diags); ok ||
		!strings.Contains(diags.Errors()[0].Detail(), `No connector named "nope"`) {
		t.Errorf("expected the connector not found, got %v", diags)
	}
	// A team of that name exists, in another environment than the one asked for.
	if _, err := teamIDsByName(c)(context.Background(), "another-env", "data"); err == nil {
		t.Error("expected an error rather than another environment's team")
	}
}
