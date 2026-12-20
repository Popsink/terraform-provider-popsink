package provider

import (
	"context"
	"os"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

// Ensure the implementation satisfies the provider.Provider interface
var _ provider.Provider = &popsinkProvider{}

// popsinkProvider defines the provider implementation
type popsinkProvider struct {
	version string
}

// popsinkProviderModel describes the provider data model
type popsinkProviderModel struct {
	BaseURL         types.String `tfsdk:"base_url"`
	APIKey          types.String `tfsdk:"api_key"`
	Token           types.String `tfsdk:"token"`
	ControlPlaneURL types.String `tfsdk:"control_plane_url"`
	Insecure        types.Bool   `tfsdk:"insecure"`
}

// Provider attribute names.
const (
	attrBaseURL         = "base_url"
	attrAPIKey          = "api_key"
	attrToken           = "token"
	attrControlPlaneURL = "control_plane_url"
)

// defaultControlPlaneURL is the API of the SaaS control plane.
const defaultControlPlaneURL = "https://control-plane-api.popsink.com/api"

// New creates a new provider instance
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &popsinkProvider{
			version: version,
		}
	}
}

// Metadata returns the provider type name
func (p *popsinkProvider) Metadata(ctx context.Context, req provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "popsink"
	resp.Version = p.version
}

// Schema defines the provider-level schema for configuration data
func (p *popsinkProvider) Schema(ctx context.Context, req provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Interact with Popsink API to manage environments, teams and connectors.",
		Attributes: map[string]schema.Attribute{
			attrBaseURL: schema.StringAttribute{
				Description: "The base URL of the data-plane API, ending in `/api`. May also be provided via POPSINK_BASE_URL environment variable.",
				Optional:    true,
			},
			attrAPIKey: schema.StringAttribute{
				Description: "An organization API key issued by the control plane. The provider exchanges it for a short-lived " +
					"data-plane token and renews that token as needed. Conflicts with `token`. " +
					"May also be provided via POPSINK_API_KEY environment variable.",
				Optional:  true,
				Sensitive: true,
			},
			attrToken: schema.StringAttribute{
				Description: "A raw data-plane bearer token, for a data-plane with no control plane. Conflicts with `api_key`. " +
					"May also be provided via POPSINK_TOKEN environment variable.",
				Optional:  true,
				Sensitive: true,
			},
			attrControlPlaneURL: schema.StringAttribute{
				Description: "The base URL of the control-plane API. Reserved for control-plane resources; not used yet. " +
					"Defaults to the Popsink SaaS control plane (`" + defaultControlPlaneURL + "`). " +
					"May also be provided via POPSINK_CONTROL_PLANE_URL environment variable.",
				Optional: true,
			},
			"insecure": schema.BoolAttribute{
				Description: "Skip TLS certificate verification. May also be provided via POPSINK_INSECURE environment variable.",
				Optional:    true,
			},
		},
	}
}

// providerSettings is the provider configuration once environment variables
// and the provider block are merged.
type providerSettings struct {
	baseURL         string
	apiKey          string
	token           string
	controlPlaneURL string
	insecure        bool
}

// resolveSettings merges the provider block over the environment and checks the
// result. Values unknown at plan time are reported, since the provider needs
// them to authenticate.
func resolveSettings(config popsinkProviderModel, getenv func(string) string) (providerSettings, diag.Diagnostics) {
	var diags diag.Diagnostics
	s := providerSettings{
		baseURL:         getenv("POPSINK_BASE_URL"),
		apiKey:          getenv("POPSINK_API_KEY"),
		token:           getenv("POPSINK_TOKEN"),
		controlPlaneURL: getenv("POPSINK_CONTROL_PLANE_URL"),
		insecure:        getenv("POPSINK_INSECURE") == "true",
	}

	for name, v := range map[string]types.String{
		attrBaseURL: config.BaseURL, attrAPIKey: config.APIKey, attrToken: config.Token, attrControlPlaneURL: config.ControlPlaneURL,
	} {
		if v.IsUnknown() {
			diags.AddAttributeError(path.Root(name), "Unknown provider value",
				"The provider cannot be configured because "+name+" is not known until apply. "+
					"Set it to a value known at plan time, or use the matching POPSINK_ environment variable.")
		}
	}
	if diags.HasError() {
		return s, diags
	}

	if !config.BaseURL.IsNull() {
		s.baseURL = config.BaseURL.ValueString()
	}
	if !config.APIKey.IsNull() {
		s.apiKey = config.APIKey.ValueString()
	}
	if !config.Token.IsNull() {
		s.token = config.Token.ValueString()
	}
	if !config.ControlPlaneURL.IsNull() {
		s.controlPlaneURL = config.ControlPlaneURL.ValueString()
	}
	if s.controlPlaneURL == "" {
		s.controlPlaneURL = defaultControlPlaneURL
	}
	if !config.Insecure.IsNull() {
		s.insecure = config.Insecure.ValueBool()
	}
	s.baseURL = strings.TrimRight(s.baseURL, "/")
	s.controlPlaneURL = strings.TrimRight(s.controlPlaneURL, "/")

	if s.baseURL == "" {
		diags.AddAttributeError(
			path.Root(attrBaseURL),
			"Missing Base URL",
			"The provider cannot create the Popsink API client as there is a missing or empty value for the base URL. "+
				"Set the base_url value in the configuration or use the POPSINK_BASE_URL environment variable. "+
				"If either is already set, ensure the value is not empty.",
		)
	}

	switch {
	case s.apiKey != "" && s.token != "":
		diags.AddAttributeError(
			path.Root(attrAPIKey),
			"Conflicting credentials",
			"Both an API key (api_key or POPSINK_API_KEY) and a data-plane token (token or POPSINK_TOKEN) are set. "+
				"Set only one: api_key for a data-plane attached to a control plane, token for a standalone data-plane.",
		)
	case s.apiKey == "" && s.token == "":
		diags.AddAttributeError(
			path.Root(attrAPIKey),
			"Missing credentials",
			"The provider cannot create the Popsink API client without credentials. "+
				"Set api_key (or POPSINK_API_KEY) to an organization API key issued by the control plane, "+
				"or, for a standalone data-plane, token (or POPSINK_TOKEN) to a data-plane bearer token.",
		)
	}

	return s, diags
}

// Configure prepares the provider with the user-provided configuration
func (p *popsinkProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	tflog.Info(ctx, "Configuring Popsink client")

	var config popsinkProviderModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	settings, diags := resolveSettings(config, os.Getenv)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	var c *client.Client
	if settings.apiKey != "" {
		var err error
		c, err = client.NewClientWithAPIKey(ctx, settings.baseURL, settings.apiKey, settings.insecure)
		if err != nil {
			resp.Diagnostics.AddAttributeError(
				path.Root(attrAPIKey),
				"Unable to authenticate with the API key",
				err.Error(),
			)
			return
		}
	} else {
		c = client.NewClient(settings.baseURL, settings.token, settings.insecure)
	}

	// Make the client available to resources and data sources
	resp.DataSourceData = c
	resp.ResourceData = c

	tflog.Info(ctx, "Configured Popsink client", map[string]any{
		"base_url":          settings.baseURL,
		"auth":              map[bool]string{true: attrAPIKey, false: attrToken}[settings.apiKey != ""],
		"control_plane_url": settings.controlPlaneURL,
	})
}

// Resources returns the provider's resources
func (p *popsinkProvider) Resources(ctx context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewEnvResource,
		NewTeamResource,
		NewTeamMemberResource,
		NewConnectorResource,
		NewSubscriptionResource,
		NewDatamodelResource,
	}
}

// DataSources returns the provider's data sources
func (p *popsinkProvider) DataSources(ctx context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewEnvDataSource,
		NewTeamDataSource,
		NewConnectorDataSource,
		NewDatamodelDataSource,
		NewPipelineDataSource,
	}
}
