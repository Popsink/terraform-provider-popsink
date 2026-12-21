package client

import (
	"context"
	"net/http"
	"net/url"
)

// Statuses of a backfill item (the data-plane's BackfillItemStatus).
const (
	BackfillItemQueued    = "queued"
	BackfillItemRunning   = "running"
	BackfillItemCompleted = "completed"
	BackfillItemFailed    = "failed"
	BackfillItemCancelled = "cancelled"
)

// BackfillSelection names the (table -> destination) pairs to load. The
// data-plane refuses SubscriptionIDs combined with any other field.
type BackfillSelection struct {
	SubscriptionIDs    []string `json:"subscription_ids,omitempty"`
	DatamodelIDs       []string `json:"datamodel_ids,omitempty"`
	TargetConnectorIDs []string `json:"target_connector_ids,omitempty"`
}

// BackfillTrigger is the request body that starts a backfill.
type BackfillTrigger struct {
	BackfillSelection
	// TruncateHistory empties each destination table before loading it.
	TruncateHistory bool `json:"truncate_history"`
}

// BackfillPair is one (source table -> destination) pair of a selection.
type BackfillPair struct {
	SourceConnectorID string `json:"source_connector_id"`
	SubscriptionID    string `json:"subscription_id"`
	SourceTableName   string `json:"source_table_name"`
	TargetTableName   string `json:"target_table_name"`
}

// BackfillSkip is a selected table the data-plane does not load, and why.
type BackfillSkip struct {
	DatamodelName string `json:"datamodel_name"`
	// Reason is a code such as "not_loadable" or "source_paused".
	Reason string `json:"reason"`
	// Detail is the loader's own words, or the name of the paused resource.
	Detail *string `json:"detail"`
}

// BackfillResolution is what a selection reaches, and what it does not.
type BackfillResolution struct {
	Pairs   []BackfillPair `json:"pairs"`
	Skipped []BackfillSkip `json:"skipped"`
}

// BackfillTriggered is the answer to a trigger: one run per source connector.
type BackfillTriggered struct {
	RunIDs     []string           `json:"run_ids"`
	Resolution BackfillResolution `json:"resolution"`
}

// BackfillItem is the load of one pair within a run. A nil figure was not
// measured, which is not zero.
type BackfillItem struct {
	ID              string  `json:"id"`
	SubscriptionID  string  `json:"subscription_id"`
	SourceTableName string  `json:"source_table_name"`
	TargetTableName string  `json:"target_table_name"`
	Status          string  `json:"status"`
	RowsWritten     *int64  `json:"rows_written"`
	ApproximateRows *int64  `json:"approximate_row_count"`
	AlreadyLoaded   bool    `json:"already_loaded"`
	TruncatedAt     *string `json:"truncated_at"`
	ErrorReason     *string `json:"error_reason"`
	// ProvisionOnly marks an item that creates the destination and loads no row.
	ProvisionOnly bool `json:"provision_only"`
	// RunID is only set on finished items.
	RunID *string `json:"run_id"`
}

// BackfillBanner describes a source connector's active run.
type BackfillBanner struct {
	RunID           string  `json:"run_id"`
	TruncateHistory bool    `json:"truncate_history"`
	StalledReason   *string `json:"stalled_reason"`
	StalledDetail   *string `json:"stalled_detail"`
}

// BackfillStatus is a source connector's active run, if any, and its recently
// finished items, newest first.
type BackfillStatus struct {
	Banner     *BackfillBanner `json:"banner"`
	InProgress *BackfillItem   `json:"in_progress"`
	Queue      []BackfillItem  `json:"queue"`
	Past       []BackfillItem  `json:"past"`
}

// LiveItems returns the running item, if any, then the queued ones.
func (s *BackfillStatus) LiveItems() []BackfillItem {
	items := make([]BackfillItem, 0, len(s.Queue)+1)
	if s.InProgress != nil {
		items = append(items, *s.InProgress)
	}
	return append(items, s.Queue...)
}

// PreviewBackfill resolves a selection without starting anything.
func (c *Client) PreviewBackfill(ctx context.Context, selection BackfillSelection) (*BackfillResolution, error) {
	var result BackfillResolution
	if err := c.backfillCall(ctx, http.MethodPost, "/backfills/preview", selection, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// TriggerBackfill queues every pair the selection reaches. A pair that already
// waits or loads in the source's active run is not queued twice.
func (c *Client) TriggerBackfill(ctx context.Context, trigger BackfillTrigger) (*BackfillTriggered, error) {
	var result BackfillTriggered
	if err := c.backfillCall(ctx, http.MethodPost, "/backfills/", trigger, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetBackfillStatus reads the backfills of a source connector.
func (c *Client) GetBackfillStatus(ctx context.Context, sourceConnectorID string) (*BackfillStatus, error) {
	query := url.Values{"source_connector_id": {sourceConnectorID}}
	var result BackfillStatus
	if err := c.backfillCall(ctx, http.MethodGet, "/backfills/status?"+query.Encode(), nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// LockBackfills serializes the triggers of one provider process and returns
// the unlock. A source connector has one active run: triggers sent together
// for its tables would race to open it.
func (c *Client) LockBackfills() func() {
	c.backfillMu.Lock()
	return c.backfillMu.Unlock
}

func (c *Client) backfillCall(ctx context.Context, method, path string, body, result any) error {
	resp, err := c.doRequest(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if err := checkResponse(resp); err != nil {
		return err
	}
	return decodeJSON(resp.Body, result)
}
