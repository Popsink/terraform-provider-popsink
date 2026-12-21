package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

// What the popsink_backfill action and the popsink_backfill_run resource
// share: they start the same backfill and wait for it the same way.

const (
	attrTimeout = "timeout"

	// backfillModeAppend loads the table over the rows already delivered.
	backfillModeAppend = "append"
	// backfillModeTruncate empties the destination table first.
	backfillModeTruncate = "truncate"

	defaultBackfillTimeout = "1h"
	backfillPollInterval   = 5 * time.Second
	// backfillProgressEvery spaces the progress messages of a load whose
	// status does not change.
	backfillProgressEvery = 30 * time.Second
	// backfillMaxPollFailures is how many status reads in a row may fail, or
	// miss a table, before the wait gives up: a load can outlast a restart of
	// the data-plane.
	backfillMaxPollFailures = 5
	// backfillBusyRetries is how many times a trigger is sent again while the
	// data-plane is updating the run it would join (HTTP 409).
	backfillBusyRetries = 5
)

const (
	backfillSubscriptionDescription = "The subscription to load: its source table into its destination. " +
		"Exactly one of `subscription_id` and `datamodel_id` is required."
	backfillDatamodelDescription = "The datamodel (source table) to load, into every target it is subscribed to " +
		"or only `target_connector_id`."
	backfillTargetDescription = "With `datamodel_id`, load only into this target connector."
	backfillModeDescription   = "`append` (default) loads the table over the rows already delivered; `truncate` " +
		"empties the destination table first, which deletes its data. Not every target can be emptied: the " +
		"data-plane refuses `truncate` on Iceberg, for one."
	backfillTimeoutDescription = "How long to wait for the end of the load, as a Go duration. Defaults to `" +
		defaultBackfillTimeout + "`. A load that outlasts it goes on in the data-plane."
)

// backfillRequest is one backfill to start and wait for.
type backfillRequest struct {
	SubscriptionID    string
	DatamodelID       string
	TargetConnectorID string
	Truncate          bool
	Timeout           time.Duration
}

func newBackfillRequest(subscription, datamodel, target, mode, timeout types.String) (backfillRequest, error) {
	d, err := parseBackfillTimeout(timeout.ValueString())
	return backfillRequest{
		SubscriptionID:    subscription.ValueString(),
		DatamodelID:       datamodel.ValueString(),
		TargetConnectorID: target.ValueString(),
		Truncate:          mode.ValueString() == backfillModeTruncate,
		Timeout:           d,
	}, err
}

func (r backfillRequest) selection() client.BackfillSelection {
	if r.SubscriptionID != "" {
		return client.BackfillSelection{SubscriptionIDs: []string{r.SubscriptionID}}
	}
	s := client.BackfillSelection{DatamodelIDs: []string{r.DatamodelID}}
	if r.TargetConnectorID != "" {
		s.TargetConnectorIDs = []string{r.TargetConnectorID}
	}
	return s
}

// backfillResult is a backfill whose every table loaded.
type backfillResult struct {
	RunID string
	// RowsWritten is nil when the data-plane did not measure every table.
	RowsWritten *int64
}

// backfillRunner starts a backfill and waits for its end.
type backfillRunner struct {
	client *client.Client
	// pollInterval overrides the status-poll cadence; zero uses the default.
	pollInterval time.Duration
	// progress, when set, receives messages for the practitioner.
	progress func(string)
}

// run starts the backfill and waits until every table it queued is loaded. It
// reports an error diagnostic, and no result, when the data-plane refuses the
// backfill, when a table fails or when the timeout elapses.
func (r *backfillRunner) run(ctx context.Context, req backfillRequest) (*backfillResult, diag.Diagnostics) {
	var diags diag.Diagnostics

	triggered, err := r.start(ctx, req)
	if err != nil {
		diags.AddError("Backfill Refused", err.Error())
		return nil, diags
	}
	if len(triggered.RunIDs) == 0 || len(triggered.Resolution.Pairs) == 0 {
		diags.AddError("Backfill Refused", "The data-plane accepted the backfill but queued no table.")
		return nil, diags
	}
	if skipped := triggered.Resolution.Skipped; len(skipped) > 0 {
		diags.AddWarning("Backfill Skipped Some Destinations",
			"The backfill runs, but the data-plane left these out:\n"+describeSkips(skipped))
	}

	// A selection is one table or one subscription, so it has one source and
	// the data-plane opens one run.
	runID := triggered.RunIDs[0]
	r.report(fmt.Sprintf("Backfill run %s started", runID))
	items, err := r.wait(ctx, runID, triggered.Resolution.Pairs, req.Timeout)
	if err != nil {
		diags.AddError("Backfill Not Finished", fmt.Sprintf("Backfill run %s: %s", runID, err))
		return nil, diags
	}

	result := &backfillResult{RunID: runID}
	var rows int64
	measured := true
	var failures, reused []string
	for _, item := range items {
		if item.Status != client.BackfillItemCompleted {
			failures = append(failures, describeFailure(item))
			continue
		}
		if item.AlreadyLoaded {
			reused = append(reused, "  - "+describeTables(item))
		}
		if item.RowsWritten == nil {
			measured = false
			continue
		}
		rows += *item.RowsWritten
	}
	if len(failures) > 0 {
		diags.AddError("Backfill Failed", fmt.Sprintf("Backfill run %s did not load every table:\n%s", runID, strings.Join(failures, "\n")))
		return nil, diags
	}
	if len(reused) > 0 {
		diags.AddWarning("Backfill Read No Row",
			"The data-plane kept the rows an earlier run had already loaded, and read nothing again for:\n"+strings.Join(reused, "\n"))
	}
	if measured {
		result.RowsWritten = &rows
	}
	return result, diags
}

// start checks what the selection reaches, then triggers it. The check comes
// first because the trigger refuses a selection that reaches nothing without
// saying why, and because a load that joins the source's active run takes that
// run's truncate choice rather than its own.
func (r *backfillRunner) start(ctx context.Context, req backfillRequest) (*client.BackfillTriggered, error) {
	defer r.client.LockBackfills()()

	resolution, err := r.client.PreviewBackfill(ctx, req.selection())
	if err != nil {
		return nil, backfillRefusal(err)
	}
	if len(resolution.Pairs) == 0 {
		if len(resolution.Skipped) == 0 {
			return nil, errors.New("the data-plane found nothing to load: check that the subscription or " +
				"datamodel exists, and that the datamodel is subscribed to target_connector_id when it is set")
		}
		return nil, fmt.Errorf("the data-plane cannot load this selection:\n%s", describeSkips(resolution.Skipped))
	}

	status, err := r.client.GetBackfillStatus(ctx, resolution.Pairs[0].SourceConnectorID)
	if err != nil {
		return nil, backfillRefusal(err)
	}
	if err := checkActiveRunMode(status, req.Truncate); err != nil {
		return nil, err
	}

	trigger := client.BackfillTrigger{BackfillSelection: req.selection(), TruncateHistory: req.Truncate}
	for attempt := 0; ; attempt++ {
		triggered, err := r.client.TriggerBackfill(ctx, trigger)
		if err == nil {
			return triggered, nil
		}
		var apiErr *client.APIError
		if attempt >= backfillBusyRetries || !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusConflict {
			return nil, backfillRefusal(err)
		}
		if err := r.sleep(ctx); err != nil {
			return nil, err
		}
	}
}

// checkActiveRunMode refuses to join an active run that made the other
// truncate choice: an append would empty its destination, or a truncate would
// keep the rows. A run that only creates destinations has made no choice.
func checkActiveRunMode(status *client.BackfillStatus, truncate bool) error {
	if status.Banner == nil || status.Banner.TruncateHistory == truncate {
		return nil
	}
	for _, item := range status.LiveItems() {
		if item.ProvisionOnly {
			continue
		}
		active := backfillModeAppend
		if status.Banner.TruncateHistory {
			active = backfillModeTruncate
		}
		return fmt.Errorf("the source connector is already running a backfill (run %s) in mode %q, and a table "+
			"added to it would be loaded in that mode. Apply again once it ends, or use the same mode",
			status.Banner.RunID, active)
	}
	return nil
}

// wait polls the source connector until the item of every pair has ended, and
// returns the items in the order of the pairs.
func (r *backfillRunner) wait(ctx context.Context, runID string, pairs []client.BackfillPair, timeout time.Duration) ([]client.BackfillItem, error) {
	tracked := make([]client.BackfillItem, len(pairs))
	deadline := time.Now().Add(timeout)
	failures := 0
	lastMessage, lastStatuses := time.Time{}, ""

	for {
		status, err := r.client.GetBackfillStatus(ctx, pairs[0].SourceConnectorID)
		missing := ""
		if err == nil {
			missing = trackItems(tracked, status, runID, pairs)
		}
		switch {
		case ctx.Err() != nil:
			return nil, fmt.Errorf("stopped waiting; the load goes on in the data-plane: %w", ctx.Err())
		case err != nil && !isTransient(err):
			return nil, fmt.Errorf("could not read its status: %w", err)
		case err != nil || missing != "":
			failures++
			if failures >= backfillMaxPollFailures {
				if err == nil {
					err = fmt.Errorf("the data-plane no longer lists the load of %s", missing)
				}
				return nil, fmt.Errorf("could not follow it: %w", err)
			}
		default:
			failures = 0
			if allEnded(tracked) {
				return tracked, nil
			}
			message, statuses := describeProgress(tracked, status.Banner)
			if statuses != lastStatuses || time.Since(lastMessage) >= backfillProgressEvery {
				r.report(message)
				lastMessage, lastStatuses = time.Now(), statuses
			}
		}

		if !time.Now().Before(deadline) {
			last := "its status could not be read"
			if status != nil {
				last, _ = describeProgress(tracked, status.Banner)
			}
			return nil, fmt.Errorf("still not finished after %s (%s). The load goes on in the data-plane; "+
				"raise timeout to wait longer", timeout, last)
		}
		if err := r.sleep(ctx); err != nil {
			return nil, err
		}
	}
}

// trackItems refreshes the item followed for each pair, and returns the source
// table of a pair the status does not list. The first read picks the pair's
// item: the one waiting or loading, else the last one that ended in the run,
// since a run may hold an older load of the same subscription. Later reads
// follow that item by its id. An item that ended is final.
func trackItems(tracked []client.BackfillItem, status *client.BackfillStatus, runID string, pairs []client.BackfillPair) string {
	candidates := make([]client.BackfillItem, 0, len(status.Past)+len(status.Queue)+1)
	if status.Banner != nil && status.Banner.RunID == runID {
		candidates = append(candidates, status.LiveItems()...)
	}
	for _, item := range status.Past {
		if item.RunID != nil && *item.RunID == runID {
			candidates = append(candidates, item)
		}
	}

	missing := ""
	for i, pair := range pairs {
		if hasEnded(tracked[i]) {
			continue
		}
		found := false
		for _, item := range candidates {
			if item.ProvisionOnly || item.SubscriptionID != pair.SubscriptionID {
				continue
			}
			if tracked[i].ID == "" || tracked[i].ID == item.ID {
				tracked[i], found = item, true
				break
			}
		}
		if !found {
			missing = pair.SourceTableName
		}
	}
	return missing
}

func (r *backfillRunner) report(message string) {
	if r.progress != nil {
		r.progress(message)
	}
}

func (r *backfillRunner) sleep(ctx context.Context) error {
	interval := r.pollInterval
	if interval == 0 {
		interval = backfillPollInterval
	}
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("stopped waiting; a load already started goes on in the data-plane: %w", ctx.Err())
	case <-timer.C:
		return nil
	}
}

func hasEnded(item client.BackfillItem) bool {
	switch item.Status {
	case client.BackfillItemCompleted, client.BackfillItemFailed, client.BackfillItemCancelled:
		return true
	default:
		return false
	}
}

func allEnded(items []client.BackfillItem) bool {
	for _, item := range items {
		if !hasEnded(item) {
			return false
		}
	}
	return true
}

// isTransient reports whether a failed status read is worth another try: no
// answer, or an answer that blames the server or the rate.
func isTransient(err error) bool {
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) {
		return true
	}
	return apiErr.StatusCode >= http.StatusInternalServerError || apiErr.StatusCode == http.StatusTooManyRequests
}

// backfillRefusal keeps only the data-plane's sentence of a refusal it words
// itself; any other error is returned as it is.
func backfillRefusal(err error) error {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusBadRequest || apiErr.StatusCode == http.StatusConflict) {
		if detail := apiErr.Detail(); detail != "" {
			return errors.New(detail)
		}
	}
	return err
}

// skipReasons words the data-plane's skip codes. A code missing here, from a
// newer data-plane, is shown as it is.
var skipReasons = map[string]string{
	"not_subscribed":        "the table has no subscription",
	"subscription_paused":   "the subscription is paused",
	"source_table_unknown":  "the source connector no longer captures the table",
	"table_paused":          "the table is paused",
	"source_paused":         "the source connector is not running",
	"target_paused":         "the target connector is not running",
	"not_loadable":          "no backfill loader covers this source and target as they are configured",
	"no_dedup_key":          "the subscription has no key to merge the loaded rows on",
	"not_streamed":          "the source connector does not stream the table yet",
	"source_not_running":    "the source connector is not running",
	"counts_copies":         "the subscription keeps identical rows, so it can only be loaded in mode \"truncate\"",
	"truncating_run_active": "the source connector is running a backfill that empties its destinations",
}

func describeSkips(skips []client.BackfillSkip) string {
	lines := make([]string, 0, len(skips))
	for _, skip := range skips {
		reason, ok := skipReasons[skip.Reason]
		if !ok {
			reason = skip.Reason
		}
		line := fmt.Sprintf("  - %s: %s", skip.DatamodelName, reason)
		if skip.Detail != nil && *skip.Detail != "" {
			line += fmt.Sprintf(" (%s)", *skip.Detail)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func describeTables(item client.BackfillItem) string {
	return fmt.Sprintf("%s to %s", item.SourceTableName, item.TargetTableName)
}

func describeFailure(item client.BackfillItem) string {
	reason := "the data-plane gave no reason"
	if item.Status == client.BackfillItemCancelled {
		reason = "cancelled before it started"
	}
	if item.ErrorReason != nil && *item.ErrorReason != "" {
		reason = *item.ErrorReason
	}
	line := fmt.Sprintf("  - %s: %s", describeTables(item), reason)
	if item.TruncatedAt != nil {
		line += fmt.Sprintf(" (the destination was emptied at %s and is not fully reloaded)", *item.TruncatedAt)
	}
	return line
}

// describeProgress returns a message for the practitioner, and the part of it
// that only changes with a status.
func describeProgress(items []client.BackfillItem, banner *client.BackfillBanner) (message, statuses string) {
	messages := make([]string, 0, len(items))
	keys := make([]string, 0, len(items))
	for _, item := range items {
		if item.ID == "" {
			continue
		}
		key := fmt.Sprintf("%s: %s", describeTables(item), item.Status)
		line := key
		if item.RowsWritten != nil && item.Status == client.BackfillItemRunning {
			line += fmt.Sprintf(", %d rows written", *item.RowsWritten)
			if item.ApproximateRows != nil {
				line += fmt.Sprintf(" of about %d", *item.ApproximateRows)
			}
		}
		messages = append(messages, line)
		keys = append(keys, key)
	}
	if banner != nil && banner.StalledReason != nil {
		stall := "run stalled: " + *banner.StalledReason
		if banner.StalledDetail != nil {
			stall += " (" + *banner.StalledDetail + ")"
		}
		messages = append(messages, stall)
		keys = append(keys, stall)
	}
	return strings.Join(messages, "; "), strings.Join(keys, "; ")
}

func parseBackfillTimeout(v string) (time.Duration, error) {
	if v == "" {
		v = defaultBackfillTimeout
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("timeout must be a Go duration such as \"30m\" or \"4h\": %w", err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("timeout must be positive, got %q", v)
	}
	return d, nil
}

// backfillTimeoutValidator refuses a timeout at plan time rather than once the
// apply has started.
type backfillTimeoutValidator struct{}

func (backfillTimeoutValidator) Description(context.Context) string {
	return "value must be a positive Go duration, such as \"30m\" or \"4h\""
}

func (v backfillTimeoutValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (backfillTimeoutValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if _, err := parseBackfillTimeout(req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid timeout", err.Error())
	}
}
