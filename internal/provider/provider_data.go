package provider

import (
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

// providerData is what the provider hands to its resources, data sources and
// actions: a client per API, nil when the configuration cannot reach that one.
type providerData struct {
	dataPlane    *client.Client
	controlPlane *client.ControlPlane
}

// dataPlaneClient returns the data-plane client, or nil before the provider is
// configured. A configuration without base_url is an error only here, on the
// first object that needs the data-plane.
func dataPlaneClient(data any, diags *diag.Diagnostics) *client.Client {
	p := unwrapProviderData(data, diags)
	if p == nil {
		return nil
	}
	if p.dataPlane == nil {
		diags.AddError("Missing Base URL",
			"This object lives on a data-plane, and the provider has no base_url. "+
				"Set base_url in the provider block or use the POPSINK_BASE_URL environment variable. "+
				"Only the objects of the control plane (popsink_deployment, popsink_environment, popsink_user, "+
				"popsink_user_access, popsink_api_key, popsink_regions) work without it.")
	}
	return p.dataPlane
}

// controlPlaneClient returns the control-plane client, or nil before the
// provider is configured.
func controlPlaneClient(data any, diags *diag.Diagnostics) *client.ControlPlane {
	p := unwrapProviderData(data, diags)
	if p == nil {
		return nil
	}
	if p.controlPlane == nil {
		diags.AddError("Missing API key",
			"This object lives on the control plane, which takes an organization API key, and the provider is "+
				"configured with a data-plane token. Set api_key (or POPSINK_API_KEY) instead of token.")
	}
	return p.controlPlane
}

func unwrapProviderData(data any, diags *diag.Diagnostics) *providerData {
	if data == nil {
		return nil
	}
	p, ok := data.(*providerData)
	if !ok {
		diags.AddError("Unexpected Provider Data",
			fmt.Sprintf("Expected *providerData, got: %T. Please report this issue to the provider developers.", data))
		return nil
	}
	return p
}
