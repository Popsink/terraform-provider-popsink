package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeDataPlane mints a new bearer per API key exchange and accepts only the
// latest one; rejectNext makes it refuse the next request once.
type fakeDataPlane struct {
	t         *testing.T
	apiKey    string
	expiresIn int

	mu         sync.Mutex
	exchanges  int
	current    string
	rejectNext atomic.Bool
	lastBody   string
}

func (f *fakeDataPlane) handler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == apiKeyLoginPath {
		if r.Method != http.MethodPost {
			f.t.Errorf("exchange method = %s, want POST", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "" {
			f.t.Errorf("exchange sent Authorization %q, want none", got)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["api_key"] != f.apiKey {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"detail":"Invalid API key"}`))
			return
		}
		f.mu.Lock()
		f.exchanges++
		f.current = fmt.Sprintf("bearer-%d", f.exchanges)
		token := f.current
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": token, "token_type": "bearer", "expires_in": f.expiresIn,
		})
		return
	}

	f.mu.Lock()
	current := f.current
	f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+current || f.rejectNext.CompareAndSwap(true, false) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	buf := new(strings.Builder)
	_, _ = fmt.Fprint(buf, r.Method)
	if r.Body != nil {
		b := make([]byte, 1024)
		n, _ := r.Body.Read(b)
		buf.Write(b[:n])
	}
	f.mu.Lock()
	f.lastBody = buf.String()
	f.mu.Unlock()
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{}`))
}

func (f *fakeDataPlane) exchangeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.exchanges
}

func newFakeDataPlane(t *testing.T, expiresIn int) (*fakeDataPlane, *httptest.Server) {
	t.Helper()
	f := &fakeDataPlane{t: t, apiKey: "psk_test", expiresIn: expiresIn}
	server := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(server.Close)
	return f, server
}

func TestNewClientWithAPIKey_ExchangesAtConstruction(t *testing.T) {
	f, server := newFakeDataPlane(t, 540)

	c, err := NewClientWithAPIKey(context.Background(), server.URL, "psk_test", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if f.exchangeCount() != 1 {
		t.Fatalf("exchanges = %d, want 1", f.exchangeCount())
	}
	if c.Token != "bearer-1" {
		t.Errorf("Token = %q, want bearer-1", c.Token)
	}

	resp, err := c.doRequest(context.Background(), http.MethodGet, "/envs/", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode)
	}
	if f.exchangeCount() != 1 {
		t.Errorf("exchanges = %d, want 1 (token still fresh)", f.exchangeCount())
	}
}

func TestNewClientWithAPIKey_RejectedKey(t *testing.T) {
	_, server := newFakeDataPlane(t, 540)

	_, err := NewClientWithAPIKey(context.Background(), server.URL, "psk_wrong", false)
	if err == nil {
		t.Fatal("expected an error for a rejected key")
	}
	if !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "revoked") {
		t.Errorf("error %q should say the key was rejected", err)
	}
	if strings.Contains(err.Error(), "psk_wrong") {
		t.Errorf("error %q leaks the API key", err)
	}
}

func TestNewClientWithAPIKey_ServerErrorCarriesDetail(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"detail":"This endpoint is only available in SELF_HOSTED mode"}`))
	}))
	defer server.Close()

	_, err := NewClientWithAPIKey(context.Background(), server.URL, "psk_test", false)
	if err == nil || !strings.Contains(err.Error(), "SELF_HOSTED") {
		t.Fatalf("error = %v, want the data-plane's detail", err)
	}
}

func TestNewClientWithAPIKey_MissingRoute(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()

	_, err := NewClientWithAPIKey(context.Background(), server.URL, "psk_test", false)
	if err == nil || !strings.Contains(err.Error(), "base_url") {
		t.Fatalf("error = %v, want a hint about base_url", err)
	}
}

func TestDoRequest_RefreshesOn401AndRetries(t *testing.T) {
	f, server := newFakeDataPlane(t, 540)
	c, err := NewClientWithAPIKey(context.Background(), server.URL, "psk_test", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	f.rejectNext.Store(true)
	resp, err := c.doRequest(context.Background(), http.MethodPost, "/teams/", map[string]string{"name": "t"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200 after the retry", resp.StatusCode)
	}
	if f.exchangeCount() != 2 {
		t.Errorf("exchanges = %d, want 2 (one re-exchange on 401)", f.exchangeCount())
	}
	if c.Token != "bearer-2" {
		t.Errorf("Token = %q, want bearer-2", c.Token)
	}
	if f.lastBody != `POST{"name":"t"}` {
		t.Errorf("retried request body = %q, want the original body resent", f.lastBody)
	}
}

func TestDoRequest_PersistentUnauthorizedIsReturned(t *testing.T) {
	var exchanges atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == apiKeyLoginPath {
			exchanges.Add(1)
			_, _ = w.Write([]byte(`{"access_token":"tok","expires_in":540}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	c, err := NewClientWithAPIKey(context.Background(), server.URL, "psk_test", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	resp, err := c.doRequest(context.Background(), http.MethodGet, "/envs/", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want the second 401 returned", resp.StatusCode)
	}
	if exchanges.Load() != 2 {
		t.Errorf("exchanges = %d, want 2 (no retry loop)", exchanges.Load())
	}
}

func TestDoRequest_RenewsBeforeExpiry(t *testing.T) {
	f, server := newFakeDataPlane(t, 540)
	c, err := NewClientWithAPIKey(context.Background(), server.URL, "psk_test", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	clock := time.Now().Add(540*time.Second - tokenRenewMargin)
	c.now = func() time.Time { return clock }

	resp, err := c.doRequest(context.Background(), http.MethodGet, "/envs/", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_ = resp.Body.Close()
	if f.exchangeCount() != 2 {
		t.Errorf("exchanges = %d, want 2 (renewed inside the margin)", f.exchangeCount())
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode)
	}
}

func TestDoRequest_ConcurrentUnauthorizedExchangesOnce(t *testing.T) {
	f, server := newFakeDataPlane(t, 540)
	c, err := NewClientWithAPIKey(context.Background(), server.URL, "psk_test", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Invalidate the bearer server-side: every request sent with bearer-1 now gets a 401.
	f.mu.Lock()
	f.current = "revoked"
	f.mu.Unlock()

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := c.doRequest(context.Background(), http.MethodGet, "/envs/", nil)
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Errorf("status = %d, want 200", resp.StatusCode)
			}
		}()
	}
	wg.Wait()

	if f.exchangeCount() != 2 {
		t.Errorf("exchanges = %d, want 2 (concurrent 401s share one re-exchange)", f.exchangeCount())
	}
}

func TestDoRequest_StaticTokenNeverExchanges(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == apiKeyLoginPath {
			t.Error("a static-token client must not exchange")
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	c := NewClient(server.URL, "static", false)
	resp, err := c.doRequest(context.Background(), http.MethodGet, "/envs/", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_ = resp.Body.Close()
	if calls.Load() != 1 {
		t.Errorf("calls = %d, want 1 (no retry with a static token)", calls.Load())
	}
}

func TestCheckResponse_ForbiddenExplainsGrants(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusForbidden,
		Body:       http.NoBody,
	}
	err := checkResponse(resp)
	if err == nil || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "role on the environment") {
		t.Fatalf("error = %v, want a 403 diagnostic about the key's grants", err)
	}
}
