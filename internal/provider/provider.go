package provider

import (
	"context"
	"crypto/x509"
	"os"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/action"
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

// Ensure the implementation satisfies the provider interfaces
var (
	_ provider.Provider            = &popsinkProvider{}
	_ provider.ProviderWithActions = &popsinkProvider{}
)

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
	CACertificate   types.String `tfsdk:"ca_certificate"`
}

// Provider attribute names.
const (
	attrBaseURL         = "base_url"
	attrAPIKey          = "api_key"
	attrToken           = "token"
	attrControlPlaneURL = "control_plane_url"
	attrInsecure        = "insecure"
	attrCACertificate   = "ca_certificate"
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
		Description: "Interact with Popsink API to manage deployments, environments, users, API keys, teams and connectors.",
		Attributes: map[string]schema.Attribute{
			attrBaseURL: schema.StringAttribute{
				Description: "The base URL of the data-plane API, ending in `/api`. Required for every object but those of the " +
					"control plane: deployments, regions, environments, users and API keys. May also be provided via POPSINK_BASE_URL environment variable.",
				Optional: true,
			},
			attrAPIKey: schema.StringAttribute{
				Description: "An organization API key issued by the control plane. The provider exchanges it for a short-lived " +
					"data-plane token and renews that token as needed. Managing the organization needs a key created with the " +
					"organization role `admin`. Conflicts with `token`. " +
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
				Description: "The base URL of the control-plane API, for the objects that live there. " +
					"Defaults to the Popsink SaaS control plane (`" + defaultControlPlaneURL + "`). " +
					"May also be provided via POPSINK_CONTROL_PLANE_URL environment variable.",
				Optional: true,
			},
			attrInsecure: schema.BoolAttribute{
				Description: "Skip TLS certificate verification. Prefer `ca_certificate` for a data-plane whose certificate a " +
					"private CA issued. Never applies to the default `control_plane_url`. " +
					"May also be provided via POPSINK_INSECURE environment variable.",
				Optional: true,
			},
			attrCACertificate: schema.StringAttribute{
				Description: "PEM-encoded CA certificates to trust, in addition to the system's, when verifying the " +
					"data-plane's certificate: for an ingress whose certificate a private CA issued. " +
					"For example `file(\"ca.pem\")`. May also be provided via POPSINK_CA_CERTIFICATE environment variable.",
				Optional: true,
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
	// rootCAs is the system's trusted roots plus ca_certificate; nil when
	// ca_certificate is unset, to use the system's roots.
	rootCAs *x509.CertPool
}

// controlPlaneInsecure is insecure for a control plane of one's own. The SaaS one
// has a public certificate, and the key it takes administers the organization:
// verification stays on for it, whatever the data-plane needs.
func (s providerSettings) controlPlaneInsecure() bool {
	return s.insecure && s.controlPlaneURL != defaultControlPlaneURL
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
	caCertificate := getenv("POPSINK_CA_CERTIFICATE")

	for name, v := range map[string]types.String{
		attrBaseURL: config.BaseURL, attrAPIKey: config.APIKey, attrToken: config.Token, attrControlPlaneURL: config.ControlPlaneURL,
		attrCACertificate: config.CACertificate,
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
	if !config.CACertificate.IsNull() {
		caCertificate = config.CACertificate.ValueString()
	}
	if strings.TrimSpace(caCertificate) != "" {
		pool, err := client.RootCAsWithPEM(caCertificate)
		if err != nil {
			diags.AddAttributeError(path.Root(attrCACertificate), "Invalid CA certificate",
				"The provider cannot read ca_certificate (or POPSINK_CA_CERTIFICATE): "+err.Error()+".")
		}
		s.rootCAs = pool
		if s.insecure {
			diags.AddAttributeWarning(path.Root(attrInsecure), "TLS verification disabled",
				"insecure is true, so the data-plane's certificate is not verified and ca_certificate has no effect. "+
					"Unset insecure to verify the certificate against ca_certificate.")
		}
	}
	s.baseURL = strings.TrimRight(s.baseURL, "/")
	s.controlPlaneURL = strings.TrimRight(s.controlPlaneURL, "/")

	// An API key alone reaches the control plane; a token is a data-plane's.
	if s.baseURL == "" && s.apiKey == "" {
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

	var opts []client.Option
	if settings.rootCAs != nil {
		opts = append(opts, client.WithRootCAs(settings.rootCAs))
	}

	data := &providerData{}
	if settings.apiKey != "" {
		data.controlPlane = client.NewControlPlane(settings.controlPlaneURL, settings.apiKey, settings.controlPlaneInsecure(), opts...)
	}
	switch {
	case settings.baseURL == "":
		// Control-plane objects only: dataPlaneClient reports any other.
	case settings.apiKey != "":
		c, err := client.NewClientWithAPIKey(ctx, settings.baseURL, settings.apiKey, settings.insecure, opts...)
		if err != nil {
			resp.Diagnostics.AddAttributeError(
				path.Root(attrAPIKey),
				"Unable to authenticate with the API key",
				err.Error(),
			)
			return
		}
		data.dataPlane = c
	default:
		data.dataPlane = client.NewClient(settings.baseURL, settings.token, settings.insecure, opts...)
	}

	// Make the clients available to resources, data sources and actions
	resp.DataSourceData = data
	resp.ResourceData = data
	resp.ActionData = data

	tflog.Info(ctx, "Configured Popsink client", map[string]any{
		"base_url":          settings.baseURL,
		"auth":              map[bool]string{true: attrAPIKey, false: attrToken}[settings.apiKey != ""],
		"control_plane_url": settings.controlPlaneURL,
	})
}

// Resources returns the provider's resources
func (p *popsinkProvider) Resources(ctx context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewDeploymentResource,
		NewEnvironmentResource,
		NewUserResource,
		NewUserAccessResource,
		NewAPIKeyResource,
		NewEnvResource,
		NewTeamResource,
		NewTeamMemberResource,
		NewConnectorResource,
		NewSubscriptionResource,
		NewDatamodelResource,
		NewBackfillRunResource,
	}
}

// DataSources returns the provider's data sources
func (p *popsinkProvider) DataSources(ctx context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewRegionsDataSource,
		NewEnvironmentDataSource,
		NewEnvDataSource,
		NewTeamDataSource,
		NewConnectorDataSource,
		NewDatamodelDataSource,
		NewPipelineDataSource,
	}
}

// Actions returns the provider's actions (Terraform 1.14 and later)
func (p *popsinkProvider) Actions(ctx context.Context) []func() action.Action {
	return []func() action.Action{
		NewBackfillAction,
	}
}
