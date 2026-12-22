package client

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Environment is an environment of a deployment. The data-plane mirrors it
// under the same id.
type Environment struct {
	ID           string `json:"id"`
	DeploymentID string `json:"deployment_id"`
	Name         string `json:"name"`
}

// Person is a user as the members lists show them.
type Person struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

// Member is a person's membership of an organization or of an environment.
type Member struct {
	MemberID string `json:"member_id"`
	Role     string `json:"role"`
	User     Person `json:"user"`
}

// InvitationPending and InvitationAccepted are the statuses of an invitation
// that lead, or led, somewhere.
const (
	InvitationPending  = "pending"
	InvitationAccepted = "accepted"
)

// Invitation asks someone to join an organization.
type Invitation struct {
	ID           string `json:"id"`
	InviteeEmail string `json:"invitee_email"`
	Role         string `json:"role"`
	Status       string `json:"status"`
	ExpiresAt    string `json:"expires_at"`
	// WaitingReason says why someone who has an account did not join at once.
	// Only the answer to SendInvitation carries it.
	WaitingReason *string `json:"waiting_reason"`
}

// open tells whether the invitation can still be accepted. The API keeps one
// that ran out as pending until someone uses it.
func (i *Invitation) open() bool {
	if i.Status != InvitationPending {
		return false
	}
	expiry, err := time.Parse(time.RFC3339, i.ExpiresAt)
	return err != nil || time.Now().Before(expiry)
}

// APIKey is an organization API key, without its secret.
type APIKey struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// OrganizationRole is "admin" on a key that manages the organization, nil
	// on one that only reaches its environments.
	OrganizationRole *string `json:"organization_role"`
}

// CreatedAPIKey is the only answer that carries the secret.
type CreatedAPIKey struct {
	ID  string `json:"id"`
	Key string `json:"key"`
}

// EnvironmentGrant is the role an API key has on an environment.
type EnvironmentGrant struct {
	EnvironmentID string `json:"environment_id"`
	Role          string `json:"role"`
}

type roleBody struct {
	Role string `json:"role"`
}

// CreateEnvironment adds an environment to a deployment.
func (c *ControlPlane) CreateEnvironment(ctx context.Context, deploymentID, name string) (*Environment, error) {
	return call[Environment](ctx, c, http.MethodPost, "/environments/",
		map[string]string{"deployment_id": deploymentID, "name": name})
}

// GetEnvironment retrieves an environment. Returns (nil, nil) when not found.
func (c *ControlPlane) GetEnvironment(ctx context.Context, id string) (*Environment, error) {
	environment, err := call[Environment](ctx, c, http.MethodGet, environmentPath(id), nil)
	if isStatus(err, http.StatusNotFound) {
		return nil, nil
	}
	return environment, err
}

// ListEnvironments lists the environments of a deployment.
func (c *ControlPlane) ListEnvironments(ctx context.Context, deploymentID string) ([]Environment, error) {
	return listControlPlane[Environment](ctx, c, "/environments/", url.Values{"deployment_id": {deploymentID}})
}

// RenameEnvironment changes the name of an environment.
func (c *ControlPlane) RenameEnvironment(ctx context.Context, id, name string) (*Environment, error) {
	return call[Environment](ctx, c, http.MethodPatch, environmentPath(id), map[string]string{"name": name})
}

// DeleteEnvironment removes an environment. One already gone is no error.
func (c *ControlPlane) DeleteEnvironment(ctx context.Context, id string) error {
	return c.remove(ctx, environmentPath(id))
}

// FindEnvironmentMember returns the access of a user on an environment, nil
// when they have none. The user is matched by id when it is known, by email
// otherwise.
func (c *ControlPlane) FindEnvironmentMember(ctx context.Context, environmentID, userID, email string) (*Member, error) {
	members, err := listControlPlane[Member](ctx, c, environmentPath(environmentID)+"/members", nil)
	return findMember(members, userID, email), err
}

// AddEnvironmentMember gives an organization member a role on an environment.
func (c *ControlPlane) AddEnvironmentMember(ctx context.Context, environmentID, organizationMemberID, role string) error {
	return c.do(ctx, http.MethodPost, environmentPath(environmentID)+"/members",
		map[string]string{"organization_member_id": organizationMemberID, "role": role}, nil)
}

// UpdateEnvironmentMember changes a role on an environment.
func (c *ControlPlane) UpdateEnvironmentMember(ctx context.Context, environmentID, memberID, role string) error {
	return c.do(ctx, http.MethodPatch, environmentPath(environmentID)+"/members/"+url.PathEscape(memberID), roleBody{role}, nil)
}

// RemoveEnvironmentMember takes an access away. One already gone is no error.
func (c *ControlPlane) RemoveEnvironmentMember(ctx context.Context, environmentID, memberID string) error {
	return c.remove(ctx, environmentPath(environmentID)+"/members/"+url.PathEscape(memberID))
}

// FindOrganizationMember returns a user's membership, nil when they have none.
// The user is matched as in FindEnvironmentMember.
func (c *ControlPlane) FindOrganizationMember(ctx context.Context, organizationID, userID, email string) (*Member, error) {
	members, err := listControlPlane[Member](ctx, c, organizationPath(organizationID)+"/members", nil)
	return findMember(members, userID, email), err
}

// FindOpenInvitation returns the invitation that email can still accept, nil
// when there is none.
func (c *ControlPlane) FindOpenInvitation(ctx context.Context, organizationID, email string) (*Invitation, error) {
	invitations, err := listControlPlane[Invitation](ctx, c, organizationPath(organizationID)+"/invitations/", nil)
	for i := range invitations {
		if strings.EqualFold(invitations[i].InviteeEmail, email) && invitations[i].open() {
			return &invitations[i], nil
		}
	}
	return nil, err
}

// SendInvitation invites someone with the organization role user, the only one
// an API key may give. Someone who has an account, with that email verified,
// joins at once.
func (c *ControlPlane) SendInvitation(ctx context.Context, organizationID, email string) (*Invitation, error) {
	return call[Invitation](ctx, c, http.MethodPost, organizationPath(organizationID)+"/invitations/",
		map[string]string{"email": email, "role": "user"})
}

// RemoveOrganizationMember removes a user from the organization, or revokes a
// pending invitation: the API takes either id.
func (c *ControlPlane) RemoveOrganizationMember(ctx context.Context, organizationID, id string) error {
	return c.remove(ctx, organizationPath(organizationID)+"/members/"+url.PathEscape(id))
}

// CreateAPIKey creates a key that reaches the given environments.
func (c *ControlPlane) CreateAPIKey(ctx context.Context, organizationID, name string, grants []EnvironmentGrant) (*CreatedAPIKey, error) {
	if grants == nil {
		grants = []EnvironmentGrant{}
	}
	return call[CreatedAPIKey](ctx, c, http.MethodPost, organizationPath(organizationID)+"/api-keys",
		map[string]any{"name": name, "environment_memberships": grants})
}

// GetAPIKey retrieves a key. Returns (nil, nil) when not found.
func (c *ControlPlane) GetAPIKey(ctx context.Context, organizationID, id string) (*APIKey, error) {
	keys, err := listControlPlane[APIKey](ctx, c, organizationPath(organizationID)+"/api-keys", nil)
	for i := range keys {
		if strings.EqualFold(keys[i].ID, id) {
			return &keys[i], nil
		}
	}
	return nil, err
}

// DeleteAPIKey revokes a key. One already gone is no error.
func (c *ControlPlane) DeleteAPIKey(ctx context.Context, organizationID, id string) error {
	return c.remove(ctx, apiKeyPath(organizationID, id))
}

// ListAPIKeyGrants lists the environments a key reaches.
func (c *ControlPlane) ListAPIKeyGrants(ctx context.Context, organizationID, id string) ([]EnvironmentGrant, error) {
	return listControlPlane[EnvironmentGrant](ctx, c, apiKeyPath(organizationID, id)+"/environments", nil)
}

// AddAPIKeyGrant gives a key a role on an environment.
func (c *ControlPlane) AddAPIKeyGrant(ctx context.Context, organizationID, id string, grant EnvironmentGrant) error {
	return c.do(ctx, http.MethodPost, apiKeyPath(organizationID, id)+"/environments", grant, nil)
}

// UpdateAPIKeyGrant changes the role of a key on an environment.
func (c *ControlPlane) UpdateAPIKeyGrant(ctx context.Context, organizationID, id string, grant EnvironmentGrant) error {
	return c.do(ctx, http.MethodPatch, apiKeyPath(organizationID, id)+"/environments/"+url.PathEscape(grant.EnvironmentID),
		roleBody{grant.Role}, nil)
}

// RemoveAPIKeyGrant takes an environment away from a key.
func (c *ControlPlane) RemoveAPIKeyGrant(ctx context.Context, organizationID, id, environmentID string) error {
	return c.remove(ctx, apiKeyPath(organizationID, id)+"/environments/"+url.PathEscape(environmentID))
}

// remove performs a DELETE that a missing object satisfies.
func (c *ControlPlane) remove(ctx context.Context, path string) error {
	err := c.do(ctx, http.MethodDelete, path, nil, nil)
	if isStatus(err, http.StatusNotFound) {
		return nil
	}
	return err
}

func environmentPath(id string) string { return "/environments/" + url.PathEscape(id) }

func organizationPath(id string) string { return "/organizations/" + url.PathEscape(id) }

func apiKeyPath(organizationID, id string) string {
	return organizationPath(organizationID) + "/api-keys/" + url.PathEscape(id)
}

func findMember(members []Member, userID, email string) *Member {
	for i := range members {
		if userID != "" && strings.EqualFold(members[i].User.ID, userID) {
			return &members[i]
		}
	}
	for i := range members {
		if strings.EqualFold(members[i].User.Email, email) {
			return &members[i]
		}
	}
	return nil
}

func call[T any](ctx context.Context, c *ControlPlane, method, path string, body any) (*T, error) {
	var out T
	if err := c.do(ctx, method, path, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func listControlPlane[T any](ctx context.Context, c *ControlPlane, path string, query url.Values) ([]T, error) {
	items, err := listPages[T](ctx, c.api, path, query)
	if err != nil {
		return nil, explainControlPlaneError(err)
	}
	return items, nil
}
