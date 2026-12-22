package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// SelfHostedRegion is the region code of a deployment its owner installs.
const SelfHostedRegion = "SELF_HOSTED"

// ControlPlane manages communication with the control-plane API: the regions,
// and the deployments, environments, people and API keys of an organization. Unlike the data-plane, it takes the
// organization API key itself as the bearer, on the routes that accept one.
type ControlPlane struct {
	api *Client
}

// NewControlPlane creates a control-plane client that sends an organization API
// key. Nothing is requested until the first call: a configuration that manages
// no control-plane object never contacts the control plane.
func NewControlPlane(baseURL, apiKey string, insecure bool, opts ...Option) *ControlPlane {
	return &ControlPlane{api: NewClient(baseURL, apiKey, insecure, opts...)}
}

// Region is a SaaS region a deployment can be created in.
type Region struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	Location string `json:"location"`
	Cloud    string `json:"cloud"`
	Flag     string `json:"flag"`
	IsActive bool   `json:"is_active"`
}

// DeploymentCreate is the request to register a deployment.
type DeploymentCreate struct {
	OrganizationID string `json:"organization_id"`
	Name           string `json:"name"`
	Region         string `json:"region"`
	URL            string `json:"url,omitempty"`
}

// DeploymentUpdate changes a deployment. The API requires the name on every
// update; a nil URL leaves it as it is.
type DeploymentUpdate struct {
	Name string  `json:"name"`
	URL  *string `json:"url,omitempty"`
}

// Deployment is a data-plane as the control plane knows it.
type Deployment struct {
	ID             string `json:"id"`
	OrganizationID string `json:"organization_id"`
	Name           string `json:"name"`
	// URL is a bare hostname: the API strips the scheme and the path.
	URL    string `json:"url"`
	Region string `json:"region"`
	Status string `json:"status"`
	// JWTToken authenticates the data-plane to the control plane. The API
	// returns it on creation only.
	JWTToken *string `json:"jwt_token"`
	// DeletionScheduledAt is when the deployment is purged, nil unless its
	// deletion is pending.
	DeletionScheduledAt *string `json:"deletion_scheduled_at"`
}

// ListRegions lists every SaaS region, closed ones included.
func (c *ControlPlane) ListRegions(ctx context.Context) ([]Region, error) {
	var regions []Region
	if err := c.do(ctx, http.MethodGet, "/regions/", nil, &regions); err != nil {
		return nil, err
	}
	return regions, nil
}

// CreateDeployment registers a deployment. The answer is the only one that
// carries JWTToken.
func (c *ControlPlane) CreateDeployment(ctx context.Context, deployment *DeploymentCreate) (*Deployment, error) {
	return c.deployment(ctx, http.MethodPost, "/deployments/", deployment)
}

// GetDeployment retrieves a deployment. Returns (nil, nil) when not found.
func (c *ControlPlane) GetDeployment(ctx context.Context, id string) (*Deployment, error) {
	deployment, err := c.deployment(ctx, http.MethodGet, deploymentPath(id), nil)
	if isStatus(err, http.StatusNotFound) {
		return nil, nil
	}
	return deployment, err
}

// UpdateDeployment renames a deployment or changes its URL.
func (c *ControlPlane) UpdateDeployment(ctx context.Context, id string, update *DeploymentUpdate) (*Deployment, error) {
	return c.deployment(ctx, http.MethodPatch, deploymentPath(id), update)
}

// ScheduleDeploymentDeletion starts the countdown after which the control plane
// purges the deployment. A deployment already gone, or already counting down,
// is no error.
func (c *ControlPlane) ScheduleDeploymentDeletion(ctx context.Context, id string) error {
	current, err := c.GetDeployment(ctx, id)
	if err != nil {
		return err
	}
	if current == nil || current.DeletionScheduledAt != nil {
		return nil
	}
	_, err = c.deployment(ctx, http.MethodPost, deploymentPath(id)+"/deletion", nil)
	if isStatus(err, http.StatusNotFound) {
		return nil
	}
	return err
}

func deploymentPath(id string) string { return "/deployments/" + url.PathEscape(id) }

func isStatus(err error, status int) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == status
}

func (c *ControlPlane) deployment(ctx context.Context, method, path string, body any) (*Deployment, error) {
	var deployment Deployment
	if err := c.do(ctx, method, path, body, &deployment); err != nil {
		return nil, err
	}
	if deployment.ID == "" {
		return nil, fmt.Errorf("the control plane answered %s %s with no deployment id", method, path)
	}
	return &deployment, nil
}

// do performs a request and decodes its answer into out, unless out is nil.
func (c *ControlPlane) do(ctx context.Context, method, path string, body, out any) error {
	resp, err := c.api.doRequest(ctx, method, path, body)
	if err != nil {
		return fmt.Errorf("control plane at %s: %w", c.api.BaseURL, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if err := checkResponse(resp); err != nil {
		return explainControlPlaneError(err)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("failed to decode the control plane's answer to %s %s: %w", method, path, err)
	}
	return nil
}

// explainControlPlaneError says what an authentication or a permission refusal
// means here: an organization role, where the data-plane's are about
// environments. The *APIError stays readable with errors.As.
func explainControlPlaneError(err error) error {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return err
	}
	switch apiErr.StatusCode {
	case http.StatusUnauthorized:
		return &controlPlaneError{apiErr, "the control plane rejected the API key: it is unknown or revoked, " +
			"or this control plane does not accept API keys yet"}
	case http.StatusForbidden:
		// A plan or license refusal says so itself: the key's role is not the problem.
		var refusal struct {
			Detail struct {
				Msg string `json:"msg"`
			} `json:"detail"`
		}
		if json.Unmarshal(apiErr.Body, &refusal) == nil && refusal.Detail.Msg != "" {
			return &controlPlaneError{apiErr, refusal.Detail.Msg}
		}
		detail := strings.TrimSuffix(apiErr.Detail(), ".")
		// An admin key is refused what only a person may do: again, not a matter of role.
		if strings.HasPrefix(detail, "An API key can neither") {
			return &controlPlaneError{apiErr, detail + ". Do it in the console, signed in as an organization admin"}
		}
		return &controlPlaneError{apiErr, detail + ". Managing the control plane's objects needs an API key " +
			"created with the organization role \"admin\", in the organization the object belongs to; " +
			"an existing key cannot be given that role"}
	}
	return err
}

// controlPlaneError words an *APIError for a reader, and unwraps to it.
type controlPlaneError struct {
	*APIError
	message string
}

func (e *controlPlaneError) Error() string {
	return fmt.Sprintf("API request %s failed with status %d: %s", e.Request, e.StatusCode, e.message)
}

func (e *controlPlaneError) Unwrap() error { return e.APIError }
