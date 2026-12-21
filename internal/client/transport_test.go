package client

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// tlsServer is a data-plane stand-in whose certificate no system trusts, and
// that certificate PEM-encoded, as a private CA's would be.
func tlsServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"dm-1","name":"orders"}`))
	}))
	t.Cleanup(server.Close)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	return server, string(ca)
}

func TestClientRefusesAnUnknownCA(t *testing.T) {
	server, _ := tlsServer(t)

	_, err := NewClient(server.URL, "tok", false).GetDataModel(context.Background(), "dm-1")
	if err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("err = %v, want a certificate verification error", err)
	}
}

func TestClientTrustsTheGivenCA(t *testing.T) {
	server, ca := tlsServer(t)
	pool, err := RootCAsWithPEM(ca)
	if err != nil {
		t.Fatalf("RootCAsWithPEM: %v", err)
	}

	dm, err := NewClient(server.URL, "tok", false, WithRootCAs(pool)).GetDataModel(context.Background(), "dm-1")
	if err != nil {
		t.Fatalf("GetDataModel: %v", err)
	}
	if dm.Name != "orders" {
		t.Errorf("name = %q, want orders", dm.Name)
	}
}

func TestClientInsecureSkipsVerification(t *testing.T) {
	server, _ := tlsServer(t)

	if _, err := NewClient(server.URL, "tok", true).GetDataModel(context.Background(), "dm-1"); err != nil {
		t.Fatalf("GetDataModel: %v", err)
	}
}

func TestRootCAsWithPEMRefusesNoCertificate(t *testing.T) {
	for _, in := range []string{"", "not a certificate", "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"} {
		if _, err := RootCAsWithPEM(in); err == nil {
			t.Errorf("RootCAsWithPEM(%q) succeeded, want an error", in)
		}
	}
}

// The transport must read HTTPS_PROXY, HTTP_PROXY and NO_PROXY: a bare
// http.Transport has no Proxy and connects directly.
func TestClientUsesTheEnvironmentProxy(t *testing.T) {
	transport, ok := NewClient("https://dp.example.com/api", "tok", false).HTTPClient.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport is %T, want *http.Transport", NewClient("", "", false).HTTPClient.Transport)
	}
	if transport.Proxy == nil {
		t.Error("transport.Proxy is nil: HTTPS_PROXY would be ignored")
	}
	if transport.TLSClientConfig == nil || transport.TLSClientConfig.MinVersion == 0 {
		t.Error("transport has no TLS minimum version")
	}
}
