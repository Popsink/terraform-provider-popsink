package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

func TestDeploymentURLPattern(t *testing.T) {
	for url, want := range map[string]bool{
		"https://dp.example.com":      true,
		"https://dp.example.com/":     true,
		"https://dp.example.com:8443": true,
		"dp.example.com":              true,
		"http://dp.example.com":       false,
		"https://dp.example.com/api":  false,
		"https://dp.example.com?x=1":  false,
		" https://dp.example.com":     false,
		"https://":                    false,
		"":                            false,
	} {
		if got := deploymentURLPattern.MatchString(url); got != want {
			t.Errorf("%q accepted = %t, want %t", url, got, want)
		}
	}
}

func TestDeploymentNamePattern(t *testing.T) {
	for name, want := range map[string]bool{
		"prod": true, "My data plane_1-a": true, " prod": false, "prod ": false, "prod.eu": false, "é-prod": false,
	} {
		if got := deploymentNamePattern.MatchString(name); got != want {
			t.Errorf("%q accepted = %t, want %t", name, got, want)
		}
	}
}

func TestDeploymentApply_URLSpelling(t *testing.T) {
	for _, spelled := range []string{"https://dp.example.com", "https://dp.example.com/", "dp.example.com"} {
		m := deploymentResourceModel{URL: types.StringValue(spelled)}
		m.apply(&client.Deployment{URL: "dp.example.com"})
		if m.URL.ValueString() != spelled {
			t.Errorf("url = %q, want the configured spelling %q", m.URL.ValueString(), spelled)
		}
		if m.APIURL.ValueString() != "https://dp.example.com/api" {
			t.Errorf("api_url = %q", m.APIURL.ValueString())
		}
	}
	m := deploymentResourceModel{URL: types.StringValue("https://dp.example.com")}
	m.apply(&client.Deployment{URL: "moved.example.com"})
	if m.URL.ValueString() != "https://moved.example.com" {
		t.Errorf("url = %q, want the drift", m.URL.ValueString())
	}
}

func TestProviderData_ReportsTheMissingAPI(t *testing.T) {
	var diags diag.Diagnostics
	if c := dataPlaneClient(nil, &diags); c != nil || diags.HasError() {
		t.Errorf("before configuration: client = %v, diags = %v; want neither", c, diags)
	}
	if c := dataPlaneClient(&providerData{}, &diags); c != nil || diags.Errors()[0].Summary() != "Missing Base URL" {
		t.Errorf("diags = %v, want Missing Base URL", diags)
	}
	diags = nil
	if c := controlPlaneClient(&providerData{}, &diags); c != nil || diags.Errors()[0].Summary() != "Missing API key" {
		t.Errorf("diags = %v, want Missing API key", diags)
	}
}
