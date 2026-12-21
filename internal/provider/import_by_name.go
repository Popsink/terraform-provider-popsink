package provider

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

var uuidPattern = regexp.MustCompile(`^(?i)[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// idsByName returns the ids of every object of one kind named name in the
// environment envID.
type idsByName func(ctx context.Context, envID, name string) ([]string, error)

// importID resolves an import id, either the object's id or
// "<environment name>/<object name>", to the object's id. kind names the
// object in the errors.
func importID(ctx context.Context, c *client.Client, kind, raw string, find idsByName, diags *diag.Diagnostics) (string, bool) {
	if uuidPattern.MatchString(raw) {
		return raw, true
	}
	envID, envName, name, err := splitImportName(ctx, c, raw)
	if err != nil {
		diags.AddError("Error Importing by Name", fmt.Sprintf("Could not look up the environment of %q: %s", raw, err))
		return "", false
	}
	if name == "" {
		diags.AddError("Invalid Import ID", fmt.Sprintf(
			"Expected the %s's id or \"<environment name>/<%s name>\", got %q.", kind, kind, raw))
		return "", false
	}
	if envID == "" {
		diags.AddError("Environment Not Found", fmt.Sprintf(
			"No environment named %q (importing the %s %q). Check the name, and that these credentials have a role on it.",
			envName, kind, raw))
		return "", false
	}

	ids, err := find(ctx, envID, name)
	if err != nil {
		diags.AddError("Error Importing by Name", fmt.Sprintf("Could not look up the %s %q: %s", kind, raw, err))
		return "", false
	}
	switch len(ids) {
	case 1:
		return ids[0], true
	case 0:
		diags.AddError("Object to Import Not Found", fmt.Sprintf(
			"No %s named %q in the environment %q.", kind, name, envName))
	default:
		sort.Strings(ids)
		diags.AddError("Ambiguous Import Name", fmt.Sprintf(
			"%d %ss are named %q in the environment %q. Import the one you want by id: %s.",
			len(ids), kind, name, envName, strings.Join(ids, ", ")))
	}
	return "", false
}

// splitImportName splits "<environment>/<name>" and resolves the environment.
// Either name may hold a slash, so each split is tried until one names an
// environment; the first split is the one reported when none does.
func splitImportName(ctx context.Context, c *client.Client, raw string) (envID, envName, name string, err error) {
	for i, r := range raw {
		if r != '/' || i == 0 || i == len(raw)-1 {
			continue
		}
		if name == "" {
			envName, name = raw[:i], raw[i+1:]
		}
		env, err := c.FindEnvByName(ctx, raw[:i])
		if err != nil {
			return "", "", "", err
		}
		if env != nil {
			return env.ID, raw[:i], raw[i+1:], nil
		}
	}
	return "", envName, name, nil
}

func namedIDs(objects []client.NamedObject, name string) []string {
	var ids []string
	for _, object := range objects {
		if object.Name == name {
			ids = append(ids, object.ID)
		}
	}
	return ids
}

func connectorIDsByName(c *client.Client) idsByName {
	return func(ctx context.Context, envID, name string) ([]string, error) {
		connectors, err := c.ListConnectors(ctx, envID)
		return namedIDs(connectors, name), err
	}
}

func subscriptionIDsByName(c *client.Client) idsByName {
	return func(ctx context.Context, envID, name string) ([]string, error) {
		subscriptions, err := c.SearchSubscriptions(ctx, envID, name)
		return namedIDs(subscriptions, name), err
	}
}

func datamodelIDsByName(c *client.Client) idsByName {
	return func(ctx context.Context, envID, name string) ([]string, error) {
		datamodels, err := c.SearchDataModels(ctx, envID, name)
		return namedIDs(datamodels, name), err
	}
}

// teamIDsByName looks a team up in an environment. The data-plane finds a team
// by its name alone, or lists those of the caller's active environment: a team
// whose name is also used in another environment may only be found by id.
func teamIDsByName(c *client.Client) idsByName {
	return func(ctx context.Context, envID, name string) ([]string, error) {
		team, err := c.FindTeamByName(ctx, name)
		if err != nil || team == nil {
			return nil, err
		}
		if team.EnvID != nil && *team.EnvID == envID {
			return []string{team.ID}, nil
		}
		listed, err := c.ListTeams(ctx)
		if err != nil {
			return nil, err
		}
		for _, id := range namedIDs(listed, name) {
			candidate, err := c.GetTeam(ctx, id)
			if err != nil {
				return nil, err
			}
			if candidate != nil && candidate.EnvID != nil && *candidate.EnvID == envID {
				return []string{id}, nil
			}
		}
		return nil, fmt.Errorf("the data-plane answers with the team of that name in another environment; import it by id")
	}
}
