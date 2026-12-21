package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// configSchemaTimeout bounds the schema request: a plan must not hang on a
// check it can do without.
const configSchemaTimeout = 10 * time.Second

// ConfigSchema is the JSON schema of a connector type's json_configuration,
// reduced to the keywords the data-plane uses.
type ConfigSchema struct {
	Type       string                   `json:"type"`
	Ref        string                   `json:"$ref"`
	Properties map[string]*ConfigSchema `json:"properties"`
	Required   []string                 `json:"required"`
	Enum       []any                    `json:"enum"`
	Const      any                      `json:"const"`
	Secret     bool                     `json:"x-secret"`
	AnyOf      []*ConfigSchema          `json:"anyOf"`
	AllOf      []*ConfigSchema          `json:"allOf"`
	Not        *ConfigSchema            `json:"not"`
	If         *ConfigSchema            `json:"if"`
	Then       *ConfigSchema            `json:"then"`
	Defs       map[string]*ConfigSchema `json:"$defs"`
}

// configSchemas keeps what the data-plane answered for each connector type, a
// nil schema included, so a plan with many connectors asks once per type.
type configSchemas struct {
	mu          sync.Mutex
	byType      map[string]*ConfigSchema
	unreachable bool
}

// ConnectorConfigSchema returns the schema of a connector type's configuration
// (GET /connector-types/{type}/schema), or nil when there is none: an older
// data-plane without the route, or a type whose configuration is free-form.
//
// The error says why no schema could be read; it is returned once, later calls
// answer nil.
func (c *Client) ConnectorConfigSchema(ctx context.Context, connectorType string) (*ConfigSchema, error) {
	c.configSchemas.mu.Lock()
	defer c.configSchemas.mu.Unlock()
	if schema, ok := c.configSchemas.byType[connectorType]; ok || c.configSchemas.unreachable {
		return schema, nil
	}

	schema, err := c.fetchConfigSchema(ctx, connectorType)
	var apiErr *APIError
	if err != nil && !errors.As(err, &apiErr) {
		c.configSchemas.unreachable = true
	}
	if c.configSchemas.byType == nil {
		c.configSchemas.byType = map[string]*ConfigSchema{}
	}
	c.configSchemas.byType[connectorType] = schema
	return schema, err
}

func (c *Client) fetchConfigSchema(ctx context.Context, connectorType string) (*ConfigSchema, error) {
	ctx, cancel := context.WithTimeout(ctx, configSchemaTimeout)
	defer cancel()

	resp, err := c.doRequest(ctx, http.MethodGet, "/connector-types/"+url.PathEscape(connectorType)+"/schema", nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if err := checkResponse(resp); err != nil {
		return nil, err
	}
	var schema ConfigSchema
	if err := json.NewDecoder(resp.Body).Decode(&schema); err != nil {
		return nil, fmt.Errorf("reading the %s configuration schema: %w", connectorType, err)
	}
	return &schema, nil
}
