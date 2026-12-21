package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// apiKeyLoginPath is the data-plane route that exchanges an organization API
// key, verified by the control plane, for a short-lived bearer token.
const apiKeyLoginPath = "/auth/jwt/login-from-api-key" //nolint:gosec // a route, not a credential

// tokenRenewMargin is how long before its announced expiry a bearer minted from
// an API key is renewed, so a request never leaves with a token about to lapse.
const tokenRenewMargin = 30 * time.Second

// Client manages communication with the Popsink API.
//
// It authenticates either with a static data-plane bearer (Token) or with an
// organization API key, which it exchanges for a bearer and re-exchanges when
// that bearer expires or the API answers 401.
type Client struct {
	BaseURL    string
	Token      string
	HTTPClient *http.Client

	apiKey      string
	mu          sync.Mutex
	tokenExpiry time.Time
	now         func() time.Time

	backfillMu sync.Mutex

	configSchemas configSchemas
}

// Option adjusts the HTTP transport of a Client.
type Option func(*http.Transport)

// WithRootCAs makes the client verify the data-plane's certificate against
// pool rather than the system's trusted roots. See RootCAsWithPEM.
func WithRootCAs(pool *x509.CertPool) Option {
	return func(t *http.Transport) {
		t.TLSClientConfig.RootCAs = pool
	}
}

// RootCAsWithPEM returns the system's trusted roots plus the certificates in
// pemCerts, for a data-plane whose certificate a private CA issued. It fails
// when pemCerts holds no certificate.
func RootCAsWithPEM(pemCerts string) (*x509.CertPool, error) {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM([]byte(pemCerts)) {
		return nil, fmt.Errorf("no PEM-encoded certificate found: expected one or more " +
			"-----BEGIN CERTIFICATE----- blocks")
	}
	return pool, nil
}

// newTransport is Go's default transport, which honors HTTPS_PROXY, HTTP_PROXY
// and NO_PROXY, with the TLS settings of insecure and opts.
func newTransport(insecure bool, opts []Option) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	for _, opt := range opts {
		opt(transport)
	}
	if insecure {
		transport.TLSClientConfig.InsecureSkipVerify = true //nolint:gosec // user-opted insecure mode
	}
	return transport
}

// NewClient creates a client that sends a static data-plane bearer token.
func NewClient(baseURL, token string, insecure bool, opts ...Option) *Client {
	transport := newTransport(insecure, opts)

	return &Client{
		BaseURL: baseURL,
		Token:   token,
		HTTPClient: &http.Client{
			Timeout:   time.Second * 30,
			Transport: transport,
		},
		now: time.Now,
	}
}

// NewClientWithAPIKey creates a client that authenticates with an organization
// API key. The key is exchanged for a bearer right away, so a wrong key or an
// unreachable data-plane fails here rather than on the first resource.
func NewClientWithAPIKey(ctx context.Context, baseURL, apiKey string, insecure bool, opts ...Option) (*Client, error) {
	c := NewClient(baseURL, "", insecure, opts...)
	c.apiKey = apiKey
	if _, err := c.exchangeAPIKey(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

// apiKeyLoginResponse is the data-plane's answer to an API key exchange.
type apiKeyLoginResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
}

// exchangeAPIKey trades the API key for a bearer, stores it and returns it.
func (c *Client) exchangeAPIKey(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.exchangeAPIKeyLocked(ctx)
}

func (c *Client) exchangeAPIKeyLocked(ctx context.Context) (string, error) {
	body, err := json.Marshal(map[string]string{"api_key": c.apiKey})
	if err != nil {
		return "", fmt.Errorf("failed to marshal API key login request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+apiKeyLoginPath, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("failed to create API key login request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to exchange the API key for a token: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, _ := io.ReadAll(resp.Body)
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return "", fmt.Errorf("the data-plane rejected the API key (HTTP 401): the key is unknown, revoked, " +
			"or has no role on any environment of this deployment")
	case resp.StatusCode == http.StatusNotFound:
		return "", fmt.Errorf("the data-plane at %s has no API key login route (HTTP 404): check that base_url "+
			"points at the data-plane API (it ends in /api) and that the data-plane is recent enough", c.BaseURL)
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return "", fmt.Errorf("API key exchange failed with status %d: %s", resp.StatusCode, string(respBody))
	}

	var login apiKeyLoginResponse
	if err := json.Unmarshal(respBody, &login); err != nil {
		return "", fmt.Errorf("failed to decode the API key exchange response: %w", err)
	}
	if login.AccessToken == "" {
		return "", fmt.Errorf("the API key exchange returned no access token")
	}

	c.Token = login.AccessToken
	if login.ExpiresIn > 0 {
		c.tokenExpiry = c.now().Add(time.Duration(login.ExpiresIn) * time.Second)
	} else {
		c.tokenExpiry = time.Time{}
	}
	return c.Token, nil
}

// bearer returns the token to send, renewing an API key bearer that is about
// to expire.
func (c *Client) bearer(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.apiKey == "" {
		return c.Token, nil
	}
	if c.Token == "" || (!c.tokenExpiry.IsZero() && !c.now().Before(c.tokenExpiry.Add(-tokenRenewMargin))) {
		return c.exchangeAPIKeyLocked(ctx)
	}
	return c.Token, nil
}

// renewAfterUnauthorized re-exchanges the API key after a 401, unless another
// request already replaced the rejected token, in which case that one is used.
func (c *Client) renewAfterUnauthorized(ctx context.Context, rejected string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Token != rejected && c.Token != "" {
		return c.Token, nil
	}
	return c.exchangeAPIKeyLocked(ctx)
}

// doRequest performs an HTTP request with authentication. With an API key, a
// 401 triggers one re-exchange of the key and one retry of the request.
func (c *Client) doRequest(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var jsonData []byte
	if body != nil {
		var err error
		jsonData, err = json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal request body: %w", err)
		}
	}

	token, err := c.bearer(ctx)
	if err != nil {
		return nil, err
	}

	resp, err := c.send(ctx, method, path, jsonData, token)
	if err != nil || resp.StatusCode != http.StatusUnauthorized || c.apiKey == "" {
		return resp, err
	}

	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	token, err = c.renewAfterUnauthorized(ctx, token)
	if err != nil {
		return nil, err
	}
	return c.send(ctx, method, path, jsonData, token)
}

func (c *Client) send(ctx context.Context, method, path string, jsonData []byte, token string) (*http.Response, error) {
	var reqBody io.Reader
	if jsonData != nil {
		reqBody = bytes.NewReader(jsonData)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to perform request: %w", err)
	}

	return resp, nil
}

// checkResponse checks the API response for errors. The error names the
// request (method and path) and carries the response body verbatim, so a
// failing acceptance run shows what the data-plane actually answered. It is an
// *APIError, so callers can read the status and the data-plane's validation
// problems with errors.As.
func checkResponse(resp *http.Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}

	bodyBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	apiErr := &APIError{StatusCode: resp.StatusCode, Body: bodyBytes}
	if req := resp.Request; req != nil && req.URL != nil {
		apiErr.Request = fmt.Sprintf("%s %s", req.Method, req.URL.RequestURI())
	}
	return apiErr
}
