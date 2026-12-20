package provider

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

// TestMain runs the sweepers when `go test` is given -sweep (see `make sweep`)
// and the tests otherwise.
func TestMain(m *testing.M) {
	resource.TestMain(m)
}

// The sweepers delete what a crashed or cancelled acceptance run left on the
// data-plane. They only ever touch objects whose name starts with
// accNamePrefix, and never the dedicated test environment itself. The region
// argument -sweep requires is unused: there is one data-plane per base URL.
func init() {
	resource.AddTestSweepers("popsink_connector", &resource.Sweeper{
		Name: "popsink_connector",
		F:    sweepConnectors,
	})
	resource.AddTestSweepers("popsink_team", &resource.Sweeper{
		Name:         "popsink_team",
		F:            sweepTeams,
		Dependencies: []string{"popsink_connector"},
	})
	resource.AddTestSweepers("popsink_env", &resource.Sweeper{
		Name:         "popsink_env",
		F:            sweepEnvs,
		Dependencies: []string{"popsink_team"},
	})
}

func sweepConnectors(_ string) error {
	envID := accEnvID()
	if envID == "" {
		return errors.New("POPSINK_TEST_ENV_ID must be set to sweep connectors")
	}
	c, err := accClient()
	if err != nil {
		return err
	}
	return sweep("connector",
		func(ctx context.Context) ([]client.NamedObject, error) { return c.ListConnectors(ctx, envID) },
		c.DeleteConnector)
}

func sweepTeams(_ string) error {
	c, err := accClient()
	if err != nil {
		return err
	}
	return sweep("team", c.ListTeams, c.DeleteTeam)
}

func sweepEnvs(_ string) error {
	c, err := accClient()
	if err != nil {
		return err
	}
	testEnv := accEnvID()
	return sweep("env", c.ListEnvs, func(ctx context.Context, id string) error {
		if id == testEnv {
			return nil
		}
		return c.DeleteEnv(ctx, id)
	})
}

// sweep deletes every listed object named with accNamePrefix. It keeps going
// past a failed delete and reports all failures at the end.
func sweep(kind string, list func(context.Context) ([]client.NamedObject, error), del func(context.Context, string) error) error {
	ctx := context.Background()
	objects, err := list(ctx)
	if err != nil {
		return fmt.Errorf("listing %ss: %w", kind, err)
	}

	var errs []error
	for _, o := range objects {
		if !strings.HasPrefix(o.Name, accNamePrefix) {
			continue
		}
		log.Printf("[INFO] sweeping %s %q (%s)", kind, o.Name, o.ID)
		if err := del(ctx, o.ID); err != nil {
			errs = append(errs, fmt.Errorf("deleting %s %q (%s): %w", kind, o.Name, o.ID, err))
		}
	}
	return errors.Join(errs...)
}
