package provider

import (
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
)

// TestSweepEnvsOnlyDeletesAccLeftovers runs the env sweeper against a fake
// data-plane: it must delete tf-acc-* environments and spare both the other
// environments and the dedicated test environment.
func TestSweepEnvsOnlyDeletesAccLeftovers(t *testing.T) {
	var deleted []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/envs/":
			_, _ = w.Write([]byte(`{"items":[
				{"id":"e1","name":"tf-acc-env-123"},
				{"id":"e2","name":"production"},
				{"id":"test-env","name":"tf-acc-protected"},
				{"id":"e3","name":"tf-acc-env-456"}
			],"pages":1}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/envs/"):
			deleted = append(deleted, strings.TrimPrefix(r.URL.Path, "/envs/"))
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
	}))
	defer server.Close()

	t.Setenv("POPSINK_BASE_URL", server.URL)
	t.Setenv("POPSINK_TOKEN", "tok")
	t.Setenv("POPSINK_API_KEY", "")
	t.Setenv("POPSINK_TEST_ENV_ID", "test-env")

	if err := sweepEnvs("default"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	sort.Strings(deleted)
	if strings.Join(deleted, ",") != "e1,e3" {
		t.Errorf("deleted = %v, want [e1 e3]", deleted)
	}
}

func TestSweepConnectorsNeedsTheTestEnv(t *testing.T) {
	t.Setenv("POPSINK_TEST_ENV_ID", "")
	if err := sweepConnectors("default"); err == nil {
		t.Fatal("expected an error without POPSINK_TEST_ENV_ID")
	}
}
