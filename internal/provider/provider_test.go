package provider

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestNew(t *testing.T) {
	version := "1.0.0"
	providerFunc := New(version)

	if providerFunc == nil {
		t.Fatal("expected provider function, got nil")
	}

	provider := providerFunc()
	if provider == nil {
		t.Fatal("expected provider instance, got nil")
	}

	popsinkProvider, ok := provider.(*popsinkProvider)
	if !ok {
		t.Fatal("expected *popsinkProvider type")
	}

	if popsinkProvider.version != version {
		t.Errorf("expected version %s, got %s", version, popsinkProvider.version)
	}
}

func TestProviderMetadata(t *testing.T) {
	// This is a basic test to ensure the provider can be instantiated
	provider := New("test")()
	if provider == nil {
		t.Fatal("expected provider, got nil")
	}
}

func envFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestResolveSettings_APIKey(t *testing.T) {
	s, diags := resolveSettings(popsinkProviderModel{
		BaseURL: types.StringValue("https://dp.example.com/api/"),
		APIKey:  types.StringValue("psk_x"),
	}, envFrom(nil))
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if s.apiKey != "psk_x" || s.token != "" {
		t.Errorf("apiKey=%q token=%q, want the API key only", s.apiKey, s.token)
	}
	if s.baseURL != "https://dp.example.com/api" {
		t.Errorf("baseURL = %q, want the trailing slash trimmed", s.baseURL)
	}
	if s.controlPlaneURL != defaultControlPlaneURL {
		t.Errorf("controlPlaneURL = %q, want the SaaS default", s.controlPlaneURL)
	}
}

func TestResolveSettings_EnvAndOverrides(t *testing.T) {
	env := envFrom(map[string]string{
		"POPSINK_BASE_URL":          "https://env.example.com/api",
		"POPSINK_TOKEN":             "env-token",
		"POPSINK_CONTROL_PLANE_URL": "https://cp.example.com/api",
		"POPSINK_INSECURE":          "true",
	})
	s, diags := resolveSettings(popsinkProviderModel{
		BaseURL:         types.StringNull(),
		APIKey:          types.StringNull(),
		Token:           types.StringNull(),
		ControlPlaneURL: types.StringNull(),
		Insecure:        types.BoolValue(false),
	}, env)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if s.baseURL != "https://env.example.com/api" || s.token != "env-token" || s.controlPlaneURL != "https://cp.example.com/api" {
		t.Errorf("settings = %+v, want the environment values", s)
	}
	if s.insecure {
		t.Error("insecure = true, want the provider block to override POPSINK_INSECURE")
	}
}

func TestResolveSettings_APIKeyAndTokenConflict(t *testing.T) {
	cases := map[string]struct {
		config popsinkProviderModel
		env    map[string]string
	}{
		"both in config": {
			config: popsinkProviderModel{BaseURL: types.StringValue("u"), APIKey: types.StringValue("k"), Token: types.StringValue("t")},
		},
		"api_key in config, token in env": {
			config: popsinkProviderModel{BaseURL: types.StringValue("u"), APIKey: types.StringValue("k")},
			env:    map[string]string{"POPSINK_TOKEN": "t"},
		},
		"both in env": {
			config: popsinkProviderModel{BaseURL: types.StringValue("u")},
			env:    map[string]string{"POPSINK_API_KEY": "k", "POPSINK_TOKEN": "t"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, diags := resolveSettings(tc.config, envFrom(tc.env))
			if !diags.HasError() {
				t.Fatal("expected a conflict error")
			}
			if got := diags.Errors()[0].Summary(); got != "Conflicting credentials" {
				t.Errorf("summary = %q, want Conflicting credentials", got)
			}
		})
	}
}

func TestResolveSettings_MissingCredentialsAndBaseURL(t *testing.T) {
	_, diags := resolveSettings(popsinkProviderModel{}, envFrom(nil))
	summaries := map[string]bool{}
	for _, d := range diags.Errors() {
		summaries[d.Summary()] = true
	}
	if !summaries["Missing Base URL"] || !summaries["Missing credentials"] {
		t.Errorf("summaries = %v, want Missing Base URL and Missing credentials", summaries)
	}
}

func TestResolveSettings_UnknownValue(t *testing.T) {
	_, diags := resolveSettings(popsinkProviderModel{
		BaseURL: types.StringValue("u"),
		APIKey:  types.StringUnknown(),
	}, envFrom(nil))
	if !diags.HasError() || diags.Errors()[0].Summary() != "Unknown provider value" {
		t.Fatalf("diags = %v, want an unknown-value error", diags)
	}
}

func TestProviderSchema_APIKeyIsSensitive(t *testing.T) {
	var resp provider.SchemaResponse
	New("test")().Schema(context.Background(), provider.SchemaRequest{}, &resp)
	for _, name := range []string{"api_key", "token"} {
		attr, ok := resp.Schema.Attributes[name]
		if !ok {
			t.Fatalf("schema has no %s attribute", name)
		}
		if !attr.IsSensitive() {
			t.Errorf("%s must be sensitive", name)
		}
	}
	if _, ok := resp.Schema.Attributes["control_plane_url"]; !ok {
		t.Error("schema has no control_plane_url attribute")
	}
}

// testCA is a PEM-encoded certificate, as a private CA's would be.
func testCA(t *testing.T) string {
	t.Helper()
	server := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
}

func TestResolveSettings_CACertificate(t *testing.T) {
	ca := testCA(t)
	base := popsinkProviderModel{BaseURL: types.StringValue("https://dp.example.com/api"), APIKey: types.StringValue("psk_x")}

	t.Run("unset uses the system roots", func(t *testing.T) {
		s, diags := resolveSettings(base, envFrom(nil))
		if diags.HasError() || s.rootCAs != nil {
			t.Fatalf("rootCAs = %v, diags = %v; want nil and no error", s.rootCAs, diags)
		}
	})

	t.Run("from the provider block", func(t *testing.T) {
		config := base
		config.CACertificate = types.StringValue(ca)
		s, diags := resolveSettings(config, envFrom(nil))
		if diags.HasError() || s.rootCAs == nil {
			t.Fatalf("rootCAs = %v, diags = %v; want a pool", s.rootCAs, diags)
		}
	})

	t.Run("from POPSINK_CA_CERTIFICATE", func(t *testing.T) {
		s, diags := resolveSettings(base, envFrom(map[string]string{"POPSINK_CA_CERTIFICATE": ca}))
		if diags.HasError() || s.rootCAs == nil {
			t.Fatalf("rootCAs = %v, diags = %v; want a pool", s.rootCAs, diags)
		}
	})

	t.Run("not a certificate", func(t *testing.T) {
		config := base
		config.CACertificate = types.StringValue("ca.pem")
		_, diags := resolveSettings(config, envFrom(nil))
		if !diags.HasError() || diags.Errors()[0].Summary() != "Invalid CA certificate" {
			t.Fatalf("diags = %v, want Invalid CA certificate", diags)
		}
	})

	t.Run("with insecure warns", func(t *testing.T) {
		config := base
		config.CACertificate = types.StringValue(ca)
		config.Insecure = types.BoolValue(true)
		_, diags := resolveSettings(config, envFrom(nil))
		if diags.HasError() || diags.WarningsCount() != 1 {
			t.Fatalf("diags = %v, want one warning", diags)
		}
	})

	t.Run("unknown", func(t *testing.T) {
		config := base
		config.CACertificate = types.StringUnknown()
		_, diags := resolveSettings(config, envFrom(nil))
		if !diags.HasError() || diags.Errors()[0].Summary() != "Unknown provider value" {
			t.Fatalf("diags = %v, want an unknown-value error", diags)
		}
	})
}

func TestResolveSettings_BaseURLIsOptionalWithAnAPIKey(t *testing.T) {
	if _, diags := resolveSettings(popsinkProviderModel{APIKey: types.StringValue("psk_x")}, envFrom(nil)); diags.HasError() {
		t.Errorf("api_key alone: diags = %v, want none", diags)
	}
	_, diags := resolveSettings(popsinkProviderModel{Token: types.StringValue("t")}, envFrom(nil))
	if !diags.HasError() || diags.Errors()[0].Summary() != "Missing Base URL" {
		t.Errorf("token alone: diags = %v, want Missing Base URL", diags)
	}
}

func TestControlPlaneInsecure(t *testing.T) {
	if (providerSettings{insecure: true, controlPlaneURL: defaultControlPlaneURL}).controlPlaneInsecure() {
		t.Error("insecure must not reach the SaaS control plane")
	}
	if !(providerSettings{insecure: true, controlPlaneURL: "https://cp.internal/api"}).controlPlaneInsecure() {
		t.Error("insecure must apply to another control plane")
	}
}
