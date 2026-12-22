package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const (
	deploymentAddress = "popsink_deployment.test"
	fakeOrganization  = "11111111-1111-4111-8111-111111111111"
	fakeDeploymentID  = "22222222-2222-4222-8222-222222222222"
)

// fakeControlPlane keeps one deployment, as the control plane does for an
// organization API key: the token is in the creation answer only, and every
// write is refused once the deletion is scheduled.
type fakeControlPlane struct {
	mu         sync.Mutex
	deployment map[string]any
	writes     []string
}

func (f *fakeControlPlane) set(key string, value any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deployment[key] = value
}

func (f *fakeControlPlane) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer psk_test" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodGet {
		f.writes = append(f.writes, r.Method+" "+r.URL.Path)
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	host := func() string { return strings.TrimSuffix(strings.TrimPrefix(body["url"].(string), "https://"), "/") }
	own := "/deployments/" + fakeDeploymentID

	switch route := r.Method + " " + r.URL.Path; {
	case route == "GET /regions/":
		_, _ = w.Write([]byte(`[{"code":"EU_PARIS","name":"Paris","location":"France","cloud":"GCP","flag":"FR","is_active":true},
			{"code":"US_EAST","name":"Virginia","location":"USA","cloud":"","flag":"","is_active":false}]`))
	case route == "POST /deployments/":
		f.deployment = map[string]any{
			"id": fakeDeploymentID, "organization_id": body["organization_id"], "name": body["name"],
			"region": body["region"], "url": host(), "status": "offline",
		}
		created := map[string]any{"jwt_token": "dp-token"}
		for k, v := range f.deployment {
			created[k] = v
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(created)
	case f.deployment == nil:
		w.WriteHeader(http.StatusNotFound)
	case route == "GET "+own:
		_ = json.NewEncoder(w).Encode(f.deployment)
	case f.deployment["deletion_scheduled_at"] != nil:
		w.WriteHeader(http.StatusConflict)
	case route == "PATCH "+own:
		f.deployment["name"] = body["name"]
		if body["url"] != nil {
			f.deployment["url"] = host()
		}
		_ = json.NewEncoder(w).Encode(f.deployment)
	case route == "POST "+own+"/deletion":
		f.deployment["deletion_scheduled_at"] = "2026-12-29T00:00:00Z"
		_ = json.NewEncoder(w).Encode(f.deployment)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// startFakeControlPlane returns a provider block without base_url.
func startFakeControlPlane(t *testing.T, f *fakeControlPlane) string {
	t.Helper()
	for _, name := range []string{"POPSINK_BASE_URL", "POPSINK_API_KEY", "POPSINK_TOKEN", "POPSINK_CONTROL_PLANE_URL"} {
		t.Setenv(name, "")
	}
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	return fmt.Sprintf("provider \"popsink\" {\n  control_plane_url = %q\n  api_key = \"psk_test\"\n}\n", server.URL)
}

func deploymentConfig(provider, organization, name, url, extra string) string {
	return provider + fmt.Sprintf(`
resource "popsink_deployment" "test" {
  organization_id = %q
  name            = %q
  type            = "self_hosted"
  url             = %q
  %s
}
`, organization, name, url, extra)
}

// TestAccDeploymentLifecycle runs Terraform against a stubbed control plane.
func TestAccDeploymentLifecycle(t *testing.T) {
	f := &fakeControlPlane{}
	p := startFakeControlPlane(t, f)
	config := deploymentConfig(p, fakeOrganization, "prod", "https://dp.example.com", "")
	renamed := deploymentConfig(p, fakeOrganization, "production", "https://dp.example.com", "")
	unprotected := deploymentConfig(p, fakeOrganization, "production", "https://dp.example.com", "deletion_protection = false")
	token := resource.TestCheckResourceAttr(deploymentAddress, "deployment_token", "dp-token")

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if f.deployment["deletion_scheduled_at"] == nil {
				return fmt.Errorf("the deletion was not scheduled")
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(token,
					resource.TestCheckResourceAttr(deploymentAddress, "id", fakeDeploymentID),
					resource.TestCheckResourceAttr(deploymentAddress, "url", "https://dp.example.com"),
					resource.TestCheckResourceAttr(deploymentAddress, "api_url", "https://dp.example.com/api"),
					resource.TestCheckResourceAttr(deploymentAddress, "status", "offline"),
					resource.TestCheckResourceAttr(deploymentAddress, "deletion_protection", "true"),
				),
			},
			{ // the data-plane reporting in is no change to plan
				PreConfig: func() { f.set("status", "live") },
				Config:    config,
				PlanOnly:  true,
			},
			{Config: config, Destroy: true, ExpectError: regexp.MustCompile("Deployment Protected")},
			{ // a rename keeps the object and its token
				Config: renamed,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(deploymentAddress, plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(token,
					resource.TestCheckResourceAttr(deploymentAddress, "name", "production")),
			},
			{ // a change made in the console is reverted
				PreConfig: func() { f.set("url", "moved.example.com") },
				Config:    renamed,
				Check:     resource.TestCheckResourceAttr(deploymentAddress, "url", "https://dp.example.com"),
			},
			{ // a protected replacement destroys nothing
				Config:      deploymentConfig(p, "33333333-3333-4333-8333-333333333333", "production", "https://dp.example.com", ""),
				ExpectError: regexp.MustCompile("Deployment Protected"),
			},
			{ // import: everything but the token
				Config:                  renamed,
				ResourceName:            deploymentAddress,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"deployment_token"},
			},
			{
				ResourceName:  deploymentAddress,
				ImportState:   true,
				ImportStateId: "production",
				ExpectError:   regexp.MustCompile("Invalid Import ID"),
			},
			{Config: unprotected, Check: token},
		},
	})
	want := []string{"POST /deployments/", "PATCH /deployments/" + fakeDeploymentID, "PATCH /deployments/" + fakeDeploymentID,
		"POST /deployments/" + fakeDeploymentID + "/deletion"}
	if strings.Join(f.writes, "\n") != strings.Join(want, "\n") {
		t.Errorf("writes = %q, want %q", f.writes, want)
	}
}

// TestAccDeploymentGoneRecreates: a purged deployment is planned again.
func TestAccDeploymentGoneRecreates(t *testing.T) {
	f := &fakeControlPlane{}
	config := deploymentConfig(startFakeControlPlane(t, f), fakeOrganization, "prod", "https://dp.example.com", "deletion_protection = false")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig: func() { f.mu.Lock(); defer f.mu.Unlock(); f.deployment = nil },
				Config:    config,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(deploymentAddress, plancheck.ResourceActionCreate),
				}},
			},
		},
	})
}

// TestAccDeploymentProviderBlocks: control-plane objects work without base_url,
// data-plane objects say it is missing, and a data-plane token reaches no
// control-plane object.
func TestAccDeploymentProviderBlocks(t *testing.T) {
	p := startFakeControlPlane(t, &fakeControlPlane{})
	regions := "\ndata \"popsink_regions\" \"all\" {}\n"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: p + regions,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.popsink_regions.all", "regions.#", "2"),
					resource.TestCheckResourceAttr("data.popsink_regions.all", "regions.0.code", "EU_PARIS"),
					resource.TestCheckResourceAttr("data.popsink_regions.all", "regions.0.country", "FR"),
					resource.TestCheckResourceAttr("data.popsink_regions.all", "regions.1.active", "false"),
				),
			},
			{
				Config:      p + "\ndata \"popsink_env\" \"e\" {\n  name = \"prod\"\n}\n",
				ExpectError: regexp.MustCompile("Missing Base URL"),
			},
			{
				Config:      "provider \"popsink\" {\n  base_url = \"https://dp.invalid/api\"\n  token = \"t\"\n}\n" + regions,
				ExpectError: regexp.MustCompile("Missing API key"),
			},
		},
	})
}

// TestAccDeploymentLive registers a deployment on a real control plane and
// schedules its deletion. It needs POPSINK_API_KEY, a key with the organization
// role admin, and POPSINK_TEST_ORGANIZATION_ID, a disposable organization: the
// deployment stays listed until its countdown ends.
func TestAccDeploymentLive(t *testing.T) {
	organization := requireEnv(t, "POPSINK_TEST_ORGANIZATION_ID")
	if os.Getenv("POPSINK_API_KEY") == "" {
		t.Skip("POPSINK_API_KEY not set")
	}
	t.Setenv("POPSINK_BASE_URL", "")
	name := accName("deployment")
	url := "https://" + name + ".example.com"
	regions := "\ndata \"popsink_regions\" \"all\" {}\n"
	var id, token string

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: deploymentConfig(accProviderConfig+regions, organization, name, url, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrWith(deploymentAddress, "id", func(v string) error { id = v; return nil }),
					resource.TestCheckResourceAttrWith(deploymentAddress, "deployment_token", func(v string) error {
						if token = v; v == "" {
							return fmt.Errorf("no deployment token")
						}
						return nil
					}),
					resource.TestCheckResourceAttr(deploymentAddress, "status", "offline"),
					resource.TestCheckResourceAttrSet("data.popsink_regions.all", "regions.0.code"),
				),
			},
			{Config: deploymentConfig(accProviderConfig+regions, organization, name, url, ""), PlanOnly: true},
			{
				Config: deploymentConfig(accProviderConfig, organization, name+"-2", "https://"+name+"-2.example.com", "deletion_protection = false"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPtr(deploymentAddress, "id", &id),
					resource.TestCheckResourceAttrPtr(deploymentAddress, "deployment_token", &token),
					resource.TestCheckResourceAttr(deploymentAddress, "api_url", "https://"+name+"-2.example.com/api"),
				),
			},
			{
				ResourceName:            deploymentAddress,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"deployment_token", "deletion_protection"},
			},
		},
	})
}
