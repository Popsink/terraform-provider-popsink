package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func controlPlaneAnswering(t *testing.T, handler http.HandlerFunc) *ControlPlane {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return NewControlPlane(server.URL, "psk_x", false)
}

func TestControlPlane_SendsTheAPIKeyAsBearer(t *testing.T) {
	c := controlPlaneAnswering(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer psk_x" {
			t.Errorf("Authorization = %q, want the raw API key", got)
		}
		if r.URL.Path != "/regions/" {
			t.Errorf("path = %s, want /regions/ and no key exchange", r.URL.Path)
		}
		_, _ = w.Write([]byte(`[{"code":"EU_PARIS","name":"Paris","location":"France","cloud":"GCP","flag":"FR","is_active":true}]`))
	})
	regions, err := c.ListRegions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := (Region{"EU_PARIS", "Paris", "France", "GCP", "FR", true}); len(regions) != 1 || regions[0] != want {
		t.Errorf("regions = %+v, want %+v", regions, want)
	}
}

func TestControlPlane_GetDeploymentNotFound(t *testing.T) {
	c := controlPlaneAnswering(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	if d, err := c.GetDeployment(context.Background(), "d1"); d != nil || err != nil {
		t.Errorf("got (%v, %v), want (nil, nil)", d, err)
	}
}

func TestControlPlane_Errors(t *testing.T) {
	cases := map[string]struct {
		status  int
		body    string
		want    string
		without string
	}{
		"revoked key":  {401, `{"detail":"Invalid API key"}`, "rejected the API key", "environment"},
		"no role":      {403, `{"detail":"This API key has no admin role on its organization"}`, "organization role \"admin\"", "role on the environment"},
		"admin spared": {403, `{"detail":"An API key can neither grant nor remove an organization admin role"}`, "in the console", "an existing key"},
		"plan limit":   {403, `{"detail":{"code":"deployment_limit_reached","msg":"Plan limit reached"}}`, "Plan limit reached", "role"},
		"conflict":     {409, `{"detail":"Name already used"}`, "Name already used", "role"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := controlPlaneAnswering(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			_, err := c.CreateDeployment(context.Background(), &DeploymentCreate{})
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), tc.without) {
				t.Errorf("error = %v, want %q and not %q", err, tc.want, tc.without)
			}
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != tc.status {
				t.Errorf("error does not unwrap to an *APIError with status %d", tc.status)
			}
		})
	}
}

func TestControlPlane_ScheduleDeploymentDeletion(t *testing.T) {
	cases := map[string]struct {
		getStatus int
		get       string
		wantPost  bool
	}{
		"live":            {200, `{"id":"d1"}`, true},
		"already pending": {200, `{"id":"d1","deletion_scheduled_at":"2026-12-29T00:00:00Z"}`, false},
		"already gone":    {404, `{}`, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			posted := false
			c := controlPlaneAnswering(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					posted = r.URL.Path == "/deployments/d1/deletion"
					_, _ = w.Write([]byte(`{"id":"d1"}`))
					return
				}
				w.WriteHeader(tc.getStatus)
				_, _ = w.Write([]byte(tc.get))
			})
			if err := c.ScheduleDeploymentDeletion(context.Background(), "d1"); err != nil {
				t.Fatal(err)
			}
			if posted != tc.wantPost {
				t.Errorf("deletion requested = %t, want %t", posted, tc.wantPost)
			}
		})
	}
}
