package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// NamedObject is the id/name pair every list endpoint returns: what an import
// by name and the acceptance-test sweeper need.
type NamedObject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// listPageSize is the largest page fastapi-pagination's default Params accept.
const listPageSize = 100

// page mirrors fastapi-pagination's Page[T] envelope.
type page[T any] struct {
	Items []T `json:"items"`
	Pages int `json:"pages"`
}

// ListTeams lists the teams of the caller's active environment
// (GET /teams/).
func (c *Client) ListTeams(ctx context.Context) ([]NamedObject, error) {
	return c.listAll(ctx, "/teams/", nil)
}

// ListEnvs lists the environments the caller is a member of (GET /envs/).
func (c *Client) ListEnvs(ctx context.Context) ([]NamedObject, error) {
	return c.listAll(ctx, "/envs/", nil)
}

// ListConnectors lists the source and target connectors of an environment
// (GET /connectors/source-config and /connectors/target-config).
func (c *Client) ListConnectors(ctx context.Context, envID string) ([]NamedObject, error) {
	q := url.Values{}
	q.Set("env_id", envID)

	sources, err := c.listAll(ctx, "/connectors/source-config", q)
	if err != nil {
		return nil, err
	}
	targets, err := c.listAll(ctx, "/connectors/target-config", q)
	if err != nil {
		return nil, err
	}
	return append(sources, targets...), nil
}

// SearchSubscriptions lists the subscriptions of an environment whose name
// matches the data-plane's search for name: a superset of an exact match.
func (c *Client) SearchSubscriptions(ctx context.Context, envID, name string) ([]NamedObject, error) {
	return c.listAll(ctx, "/subscriptions/", url.Values{"env": {envID}, "search": {name}})
}

// SearchDataModels is SearchSubscriptions for datamodels.
func (c *Client) SearchDataModels(ctx context.Context, envID, name string) ([]NamedObject, error) {
	return c.listAll(ctx, "/datamodels/", url.Values{"env": {envID}, "search": {name}})
}

// listAll walks every page of a fastapi-pagination list endpoint.
func (c *Client) listAll(ctx context.Context, path string, query url.Values) ([]NamedObject, error) {
	return listPages[NamedObject](ctx, c, path, query)
}

// listPages walks every page of a fastapi-pagination list endpoint, decoding
// each item as T.
func listPages[T any](ctx context.Context, c *Client, path string, query url.Values) ([]T, error) {
	var out []T
	for n := 1; ; n++ {
		q := url.Values{}
		for k, v := range query {
			q[k] = v
		}
		q.Set("page", strconv.Itoa(n))
		q.Set("size", strconv.Itoa(listPageSize))

		resp, err := c.doRequest(ctx, http.MethodGet, fmt.Sprintf("%s?%s", path, q.Encode()), nil)
		if err != nil {
			return nil, err
		}
		if err := checkResponse(resp); err != nil {
			return nil, err
		}

		var p page[T]
		err = decodeJSONBody(resp.Body, &p)
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}

		out = append(out, p.Items...)
		if n >= p.Pages || len(p.Items) == 0 {
			return out, nil
		}
	}
}
