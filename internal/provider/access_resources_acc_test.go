package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const (
	environmentAddress = "popsink_environment.test"
	userAddress        = "popsink_user.test"
	accessAddress      = "popsink_user_access.test"
	apiKeyAddress      = "popsink_api_key.test"
	fakeEmail          = "alice@example.com"
	fakeUserID         = "44444444-4444-4444-8444-444444444444"
	rowID              = "id"
	rowMemberID        = "member_id"
)

type row = map[string]any

// fakeOrganizationAPI keeps the environments, people and keys of one
// organization, as the control plane does for an admin API key.
type fakeOrganizationAPI struct {
	mu      sync.Mutex
	tables  map[string][]row // by collection path
	created int
	writes  []string
}

// ServeHTTP treats a path as a collection, or as an object of one: enough for
// routes that all follow that shape.
func (f *fakeOrganizationAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.Trim(r.URL.Path, "/")
	if r.Method != http.MethodGet {
		f.writes = append(f.writes, r.Method+" /"+path)
	}
	if path == "deployments/"+fakeDeploymentID {
		_ = json.NewEncoder(w).Encode(row{rowID: fakeDeploymentID, "organization_id": fakeOrganization})
		return
	}
	var body row
	_ = json.NewDecoder(r.Body).Decode(&body)

	// An odd number of steps is a collection, an even one an object of it.
	collection, id := path, ""
	if strings.Count(path, "/")%2 == 1 {
		i := strings.LastIndex(path, "/")
		collection, id = path[:i], path[i+1:]
	}
	switch {
	case r.Method == http.MethodPost:
		f.create(w, collection, body)
	case id == "":
		items := f.tables[collection]
		if items == nil {
			items = []row{}
		}
		_ = json.NewEncoder(w).Encode(row{"items": items, "pages": 1})
	default:
		f.object(w, r.Method, collection, id, body)
	}
}

func (f *fakeOrganizationAPI) create(w http.ResponseWriter, collection string, body row) {
	f.created++
	id := fmt.Sprintf("55555555-5555-4555-8555-%012d", f.created)
	item := body
	switch name := collection[strings.LastIndex(collection, "/")+1:]; {
	case name == "environments" && collection != name: // of a key
		item = row{rowID: body["environment_id"], "environment_id": body["environment_id"], "role": body["role"]}
	case name == "environments":
		if slices.ContainsFunc(f.tables[collection], func(e row) bool { return e["name"] == body["name"] }) {
			http.Error(w, `{"detail":"An environment with this name exists"}`, http.StatusConflict)
			return
		}
		item[rowID] = id
	case name == "invitations":
		if len(f.tables[collection]) > 0 {
			http.Error(w, `{"detail":"A pending invitation exists"}`, http.StatusConflict)
			return
		}
		item = row{
			rowID: id, "invitee_email": body["email"], "role": body["role"], "status": "pending",
			"expires_at": "2999-01-01T00:00:00Z", "waiting_reason": "email_unverified",
		}
	case name == "members":
		item = row{rowMemberID: id, "role": body["role"], "user": row{rowID: fakeUserID, "email": fakeEmail}}
	case name == "api-keys":
		for _, grant := range body["environment_memberships"].([]any) {
			g := grant.(map[string]any)
			g[rowID] = g["environment_id"]
			f.tables[collection+"/"+id+"/environments"] = append(f.tables[collection+"/"+id+"/environments"], g)
		}
		item = row{rowID: id, "name": body["name"], "key": "psk_team"}
	}
	f.tables[collection] = append(f.tables[collection], item)
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(item)
	delete(item, "key")
	delete(item, "waiting_reason")
}

func (f *fakeOrganizationAPI) object(w http.ResponseWriter, method, collection, id string, body row) {
	// The API removes a member by user id, and revokes an invitation by its own.
	if strings.HasPrefix(collection, "organizations/") && strings.HasSuffix(collection, "/members") {
		invitations := strings.TrimSuffix(collection, "members") + "invitations"
		f.tables[invitations] = slices.DeleteFunc(f.tables[invitations], func(e row) bool { return e[rowID] == id })
		f.tables[collection] = slices.DeleteFunc(f.tables[collection], func(e row) bool { return e["user"].(row)[rowID] == id })
		_, _ = w.Write([]byte(`{}`))
		return
	}
	i := slices.IndexFunc(f.tables[collection], func(e row) bool { return e[rowID] == id || e[rowMemberID] == id })
	if i < 0 {
		http.Error(w, `{"detail":"Not found"}`, http.StatusNotFound)
		return
	}
	switch method {
	case http.MethodPatch:
		for k, v := range body {
			f.tables[collection][i][k] = v
		}
		_ = json.NewEncoder(w).Encode(f.tables[collection][i])
	case http.MethodDelete:
		f.tables[collection] = slices.Delete(f.tables[collection], i, i+1)
		w.WriteHeader(http.StatusNoContent)
	default:
		_ = json.NewEncoder(w).Encode(f.tables[collection][i])
	}
}

// do runs a change someone made in the console.
func (f *fakeOrganizationAPI) do(change func()) func() {
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		change()
	}
}

func environmentConfig(name, extra string) string {
	return fmt.Sprintf(`
resource "popsink_environment" "test" {
  deployment_id = %q
  name          = %q
  %s
}
`, fakeDeploymentID, name, extra)
}

func expectAction(address string, action plancheck.ResourceActionType) resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, action)}}
}

// TestAccEnvironmentLifecycle runs Terraform against a stubbed control plane.
func TestAccEnvironmentLifecycle(t *testing.T) {
	f := &fakeOrganizationAPI{tables: map[string][]row{
		"environments": {{rowID: fakeDeploymentID, "deployment_id": fakeDeploymentID, "name": "prod"}},
	}}
	p := startFakeControlPlane(t, f)
	lookup := func(name string) string {
		return fmt.Sprintf("\ndata \"popsink_environment\" \"d\" {\n  deployment_id = %q\n  name = %q\n}\n", fakeDeploymentID, name)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: p + environmentConfig("prod", ""), ExpectError: regexp.MustCompile("(?s)import.*" + fakeDeploymentID + "/prod")},
			{Config: p + environmentConfig("no spaces", ""), ExpectError: regexp.MustCompile("must hold only letters")},
			{Config: p + lookup("nope"), ExpectError: regexp.MustCompile("(?s)no\\s+environment\\s+named\\s+\"nope\",\\s+only:\\s+prod")},
			{
				Config: p + environmentConfig("staging", "") + lookup("prod"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(environmentAddress, "id"),
					resource.TestCheckResourceAttr("data.popsink_environment.d", "id", fakeDeploymentID)),
			},
			{Config: p + environmentConfig("staging", ""), Destroy: true, ExpectError: regexp.MustCompile("Environment Protected")},
			{Config: p + environmentConfig("preprod", ""), ConfigPlanChecks: expectAction(environmentAddress, plancheck.ResourceActionUpdate)},
			{ResourceName: environmentAddress, ImportState: true, ImportStateVerify: true},
			{ResourceName: environmentAddress, ImportState: true, ImportStateVerify: true, ImportStateId: fakeDeploymentID + "/preprod"},
			{ResourceName: environmentAddress, ImportState: true, ImportStateId: "preprod", ExpectError: regexp.MustCompile("Invalid Import ID")},
			{Config: p + environmentConfig("preprod", "deletion_protection = false")},
		},
	})
	if left := f.tables["environments"]; len(left) != 1 {
		t.Errorf("environments left = %v, want prod alone", left)
	}
}

// TestAccUserInvitationThenAccess follows someone from their invitation to
// their departure: an access waits for them, without an error, and the first
// apply after they join gives it.
func TestAccUserInvitationThenAccess(t *testing.T) {
	const org = "organizations/" + fakeOrganization
	f := &fakeOrganizationAPI{tables: map[string][]row{}}
	p := startFakeControlPlane(t, f)
	config := func(role string) string {
		return p + environmentConfig("staging", "deletion_protection = false") + fmt.Sprintf(`
resource "popsink_user" "test" {
  organization_id = %q
  email           = %q
}

resource "popsink_user_access" "test" {
  environment_id = popsink_environment.test.id
  email          = popsink_user.test.email
  role           = %q
}
`, fakeOrganization, fakeEmail, role)
	}
	joins := f.do(func() {
		f.tables[org+"/invitations"] = nil
		f.tables[org+"/members"] = []row{{rowMemberID: "m1", "role": "user", "user": row{rowID: fakeUserID, "email": "Alice@example.com"}}}
	})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config("reader"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(userAddress, "status", "invited"),
					resource.TestCheckResourceAttr(userAddress, "role", "user"),
					resource.TestCheckResourceAttr(userAddress, "waiting_reason", "email_unverified"),
					resource.TestCheckNoResourceAttr(userAddress, "user_id"),
					resource.TestCheckResourceAttr(accessAddress, "status", "waiting")),
			},
			{Config: config("reader"), PlanOnly: true},
			{ // a waiting access takes another role, and asks nothing of the API
				Config: config("user"),
				Check:  resource.TestCheckResourceAttr(accessAddress, "status", "waiting"),
			},
			{
				PreConfig:        joins,
				Config:           config("user"),
				ConfigPlanChecks: expectAction(accessAddress, plancheck.ResourceActionCreate),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(userAddress, "status", "member"),
					resource.TestCheckResourceAttr(userAddress, "user_id", fakeUserID),
					resource.TestCheckNoResourceAttr(userAddress, "waiting_reason"),
					resource.TestCheckResourceAttr(accessAddress, "status", "active"),
					resource.TestCheckResourceAttr(accessAddress, "user_id", fakeUserID)),
			},
			{Config: config("admin"), ConfigPlanChecks: expectAction(accessAddress, plancheck.ResourceActionUpdate)},
			{ResourceName: userAddress, ImportState: true, ImportStateVerify: true, ImportStateId: fakeOrganization + "/Alice@example.com"},
			{ResourceName: accessAddress, ImportState: true, ImportStateVerify: true},
			{ResourceName: userAddress, ImportState: true, ImportStateId: fakeEmail, ExpectError: regexp.MustCompile("Invalid Import ID")},
			{ // removed in the console: invited again
				PreConfig:        f.do(func() { f.tables[org+"/members"] = nil }),
				Config:           config("admin"),
				ConfigPlanChecks: expectAction(userAddress, plancheck.ResourceActionCreate),
			},
			{ // an invitation that ran out is sent again
				PreConfig:          f.do(func() { f.tables[org+"/invitations"][0]["expires_at"] = "2020-01-01T00:00:00Z" }),
				RefreshState:       true,
				ExpectNonEmptyPlan: true,
			},
			{PreConfig: f.do(func() { f.tables[org+"/invitations"] = nil }), Config: config("admin")},
		},
	})
	if left := f.tables[org+"/invitations"]; len(left) != 0 {
		t.Errorf("invitations left = %v, want the destroy to revoke it", left)
	}
}

func TestAccUserRefusals(t *testing.T) {
	f := &fakeOrganizationAPI{tables: map[string][]row{
		"environments": {{rowID: fakeDeploymentID, "deployment_id": fakeDeploymentID, "name": "prod"}},
		"organizations/" + fakeOrganization + "/invitations": {{rowID: "i1", "invitee_email": fakeEmail, "status": "pending", "expires_at": "2999-01-01T00:00:00Z"}},
	}}
	p := startFakeControlPlane(t, f)
	user := func(email string) string {
		return p + fmt.Sprintf("resource \"popsink_user\" \"test\" {\n  organization_id = %q\n  email = %q\n}\n", fakeOrganization, email)
	}
	access := p + fmt.Sprintf("resource \"popsink_user_access\" \"test\" {\n  environment_id = %q\n  email = \"bob@example.com\"\n  role = \"user\"\n}\n", fakeDeploymentID)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: user("Alice@example.com"), ExpectError: regexp.MustCompile("lowercase")},
			{Config: user(fakeEmail), ExpectError: regexp.MustCompile("(?s)import them as.*" + fakeOrganization + "/" + fakeEmail)},
			{Config: access, ExpectError: regexp.MustCompile("(?s)neither.*invited.*popsink_user")},
		},
	})
}

// TestAccAPIKeyLifecycle: the secret is kept from the creation on, and a change
// of environments keeps the key.
func TestAccAPIKeyLifecycle(t *testing.T) {
	const keys = "organizations/" + fakeOrganization + "/api-keys"
	f := &fakeOrganizationAPI{tables: map[string][]row{}}
	p := startFakeControlPlane(t, f)
	config := func(name, roles string) string {
		return p + environmentConfig("staging", "deletion_protection = false") + fmt.Sprintf(`
resource "popsink_api_key" "test" {
  organization_id = %q
  name            = %q
  %s
}
`, fakeOrganization, name, roles)
	}
	own := "environment_roles = { (popsink_environment.test.id) = %q }"
	secret := resource.TestCheckResourceAttr(apiKeyAddress, "key", "psk_team")
	count := func(n string) resource.TestCheckFunc {
		return resource.TestCheckResourceAttr(apiKeyAddress, "environment_roles.%", n)
	}
	grants := func(apply func(path string)) func() {
		return f.do(func() { apply(keys + "/" + f.tables[keys][0][rowID].(string) + "/environments") })
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if len(f.tables[keys]) != 0 {
				return fmt.Errorf("keys left: %v", f.tables[keys])
			}
			return nil
		},
		Steps: []resource.TestStep{
			{Config: config("team", `environment_roles = { "`+fakeDeploymentID+`" = "reader" }`), ExpectError: regexp.MustCompile("reader")},
			{Config: config("team", fmt.Sprintf(own, "user")), Check: resource.ComposeAggregateTestCheckFunc(secret, count("1"))},
			{
				Config:           config("team", fmt.Sprintf(own, "admin")),
				ConfigPlanChecks: expectAction(apiKeyAddress, plancheck.ResourceActionUpdate),
				Check:            secret,
			},
			{ // a grant given and one taken in the console are both undone
				PreConfig: grants(func(path string) {
					f.tables[path] = []row{{rowID: fakeDeploymentID, "environment_id": fakeDeploymentID, "role": "admin"}}
				}),
				Config: config("team", fmt.Sprintf(own, "admin")),
				Check:  resource.ComposeAggregateTestCheckFunc(secret, count("1")),
			},
			{ResourceName: apiKeyAddress, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"key"}, ImportStateIdFunc: func(s *terraform.State) (string, error) {
				return fakeOrganization + "/" + s.RootModule().Resources[apiKeyAddress].Primary.ID, nil
			}},
			{Config: config("team", ""), Check: resource.ComposeAggregateTestCheckFunc(secret, count("0"))},
			{ // the name is set at creation only
				Config:           config("team-2", ""),
				ConfigPlanChecks: expectAction(apiKeyAddress, plancheck.ResourceActionReplace),
			},
			{ // a key that got the organization role is not this resource's
				PreConfig:   f.do(func() { f.tables[keys][0]["organization_role"] = "admin" }),
				Config:      config("team-2", ""),
				ExpectError: regexp.MustCompile("Unsupported API Key"),
			},
			{PreConfig: f.do(func() { f.tables[keys][0]["organization_role"] = nil }), Config: config("team-2", "")},
		},
	})
}

// TestAccOrganizationLive sets an organization up from nothing on a real
// control plane: a deployment, an environment, a user, their access and an API
// key. On top of what TestAccDeploymentLive needs, POPSINK_TEST_INVITE_EMAIL is
// an address nobody invited yet: it receives an invitation, revoked at the end.
func TestAccOrganizationLive(t *testing.T) {
	organization, email := requireEnv(t, "POPSINK_TEST_ORGANIZATION_ID"), requireEnv(t, "POPSINK_TEST_INVITE_EMAIL")
	if os.Getenv("POPSINK_API_KEY") == "" {
		t.Skip("POPSINK_API_KEY not set")
	}
	t.Setenv("POPSINK_BASE_URL", "")
	name := accName("organization")
	config := func(environment, role string) string {
		return deploymentConfig(accProviderConfig, organization, name, "https://"+name+".example.com", "deletion_protection = false") + fmt.Sprintf(`
resource "popsink_environment" "test" {
  deployment_id       = popsink_deployment.test.id
  name                = %[2]q
  deletion_protection = false
}

data "popsink_environment" "prod" {
  deployment_id = popsink_deployment.test.id
  name          = "prod"
}

resource "popsink_user" "test" {
  organization_id = %[1]q
  email           = %[3]q
}

resource "popsink_user_access" "test" {
  environment_id = popsink_environment.test.id
  email          = popsink_user.test.email
  role           = "reader"
}

resource "popsink_api_key" "test" {
  organization_id   = %[1]q
  name              = "team"
  environment_roles = { (popsink_environment.test.id) = %[4]q }
}
`, organization, environment, email, role)
	}
	var secret string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config("staging", "user"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(userAddress, "status", "invited"),
					resource.TestCheckResourceAttr(accessAddress, "status", "waiting"),
					resource.TestCheckResourceAttrSet("data.popsink_environment.prod", "id"),
					resource.TestCheckResourceAttrWith(apiKeyAddress, "key", func(v string) error {
						if secret = v; !strings.HasPrefix(v, "psk_") {
							return fmt.Errorf("not an API key")
						}
						return nil
					})),
			},
			{Config: config("staging", "user"), PlanOnly: true},
			{
				Config: config("preprod", "admin"),
				Check:  resource.TestCheckResourceAttrPtr(apiKeyAddress, "key", &secret),
			},
			{ResourceName: environmentAddress, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"deletion_protection"}},
			{ResourceName: userAddress, ImportState: true, ImportStateVerify: true},
		},
	})
}
