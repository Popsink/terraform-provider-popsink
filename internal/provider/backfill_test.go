package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

const (
	fakeRunID    = "run-1"
	fakeSourceID = "source-1"
)

// fakeBackfills is the backfill part of a data-plane: one table, subscribed
// once. Each trigger queues an item, which goes through the statuses of
// `script`, one per status read, and stays on the last one.
type fakeBackfills struct {
	mu sync.Mutex

	// previewSkipped, when set, makes the selection reach nothing.
	previewSkipped string
	// triggerRefusals answers the first triggers with this status and detail.
	triggerRefusals []fakeRefusal
	// banner overrides the active run read before the trigger.
	bannerBefore string
	script       []string
	statusErrors int

	triggers []map[string]any
	reads    int
	paths    []string
}

type fakeRefusal struct {
	status int
	detail string
}

func fakeItem(id, status, extra string) string {
	return fmt.Sprintf(`{"id":%q,"subscription_id":"sub-1","source_table_name":"MYLIB.ORDERS","target_table_name":"orders","status":%q%s}`, id, status, extra)
}

func (f *fakeBackfills) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paths = append(f.paths, r.Method+" "+r.URL.RequestURI())

	pairs := `[{"source_connector_id":"` + fakeSourceID + `","subscription_id":"sub-1","source_table_name":"MYLIB.ORDERS","target_table_name":"orders"}]`
	switch r.Method + " " + r.URL.Path {
	case "POST /backfills/preview":
		if f.previewSkipped != "" {
			_, _ = fmt.Fprintf(w, `{"pairs":[],"skipped":[%s]}`, f.previewSkipped)
			return
		}
		_, _ = fmt.Fprintf(w, `{"pairs":%s,"skipped":[]}`, pairs)
	case "POST /backfills/":
		if len(f.triggerRefusals) > 0 {
			refusal := f.triggerRefusals[0]
			f.triggerRefusals = f.triggerRefusals[1:]
			w.WriteHeader(refusal.status)
			_ = json.NewEncoder(w).Encode(map[string]string{"detail": refusal.detail})
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.triggers = append(f.triggers, body)
		f.reads = 0
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, `{"run_ids":[%q],"queued_pairs":1,"resolution":{"pairs":%s,"skipped":[]}}`, fakeRunID, pairs)
	case "GET /backfills/status":
		f.serveStatus(w)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeBackfills) serveStatus(w http.ResponseWriter) {
	if len(f.triggers) == 0 {
		if f.bannerBefore != "" {
			_, _ = fmt.Fprint(w, f.bannerBefore)
			return
		}
		_, _ = fmt.Fprint(w, `{"banner":null,"in_progress":null,"queue":[],"past":[]}`)
		return
	}
	if f.statusErrors > 0 {
		f.statusErrors--
		w.WriteHeader(http.StatusBadGateway)
		return
	}

	item := f.script[min(f.reads, len(f.script)-1)]
	f.reads++
	banner := `{"run_id":"` + fakeRunID + `","truncate_history":false}`
	switch {
	case strings.Contains(item, `"status":"queued"`):
		_, _ = fmt.Fprintf(w, `{"banner":%s,"in_progress":null,"queue":[%s],"past":[]}`, banner, item)
	case strings.Contains(item, `"status":"running"`):
		// An older load of the same subscription in the same run is not ours.
		_, _ = fmt.Fprintf(w, `{"banner":%s,"in_progress":%s,"queue":[],"past":[%s]}`, banner, item,
			fakeItem("older", "failed", `,"error_reason":"old failure","run_id":"`+fakeRunID+`"`))
	default:
		_, _ = fmt.Fprintf(w, `{"banner":null,"in_progress":null,"queue":[],"past":[%s]}`, item)
	}
}

func completedItem(rows int) string {
	return fakeItem("item-1", "completed", fmt.Sprintf(`,"rows_written":%d,"run_id":%q`, rows, fakeRunID))
}

func runFakeBackfill(t *testing.T, f *fakeBackfills, req backfillRequest) (*backfillResult, diag.Diagnostics, []string) {
	t.Helper()
	server := httptest.NewServer(f)
	defer server.Close()
	if req.Timeout == 0 {
		req.Timeout = 10 * time.Second
	}
	if req.SubscriptionID == "" && req.DatamodelID == "" {
		req.SubscriptionID = "sub-1"
	}
	var messages []string
	r := &backfillRunner{
		client:       client.NewClient(server.URL, "tok", false),
		pollInterval: time.Millisecond,
		progress:     func(m string) { messages = append(messages, m) },
	}
	result, diags := r.run(context.Background(), req)
	return result, diags, messages
}

func requireDiag(t *testing.T, diags diag.Diagnostics, summary string, details ...string) {
	t.Helper()
	for _, d := range diags {
		if d.Summary() != summary {
			continue
		}
		for _, want := range details {
			if !strings.Contains(d.Detail(), want) {
				t.Errorf("%s: expected %q in %q", summary, want, d.Detail())
			}
		}
		return
	}
	t.Fatalf("expected a %q diagnostic, got %v", summary, diags)
}

func TestBackfillWaitsForItsOwnItem(t *testing.T) {
	f := &fakeBackfills{
		script: []string{
			fakeItem("item-1", "queued", ""),
			fakeItem("item-1", "running", `,"rows_written":10,"approximate_row_count":42`),
			completedItem(42),
		},
		// A restart of the data-plane while waiting is ridden out.
		statusErrors: 2,
	}
	result, diags, messages := runFakeBackfill(t, f, backfillRequest{})
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if result.RunID != fakeRunID || result.RowsWritten == nil || *result.RowsWritten != 42 {
		t.Errorf("unexpected result: %+v", result)
	}
	if got := strings.Join(messages, "\n"); !strings.Contains(got, "queued") || !strings.Contains(got, "10 rows written of about 42") {
		t.Errorf("unexpected progress:\n%s", got)
	}
	body, _ := json.Marshal(f.triggers)
	if string(body) != `[{"subscription_ids":["sub-1"],"truncate_history":false}]` {
		t.Errorf("unexpected trigger: %s", body)
	}
	if f.paths[1] != "GET /backfills/status?source_connector_id="+fakeSourceID {
		t.Errorf("expected the source's active run to be read before the trigger, got %v", f.paths)
	}
}

func TestBackfillTriggerBody(t *testing.T) {
	f := &fakeBackfills{script: []string{completedItem(1)}}
	_, diags, _ := runFakeBackfill(t, f, backfillRequest{DatamodelID: "dm-1", TargetConnectorID: "target-1", Truncate: true})
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	body, _ := json.Marshal(f.triggers)
	if string(body) != `[{"datamodel_ids":["dm-1"],"target_connector_ids":["target-1"],"truncate_history":true}]` {
		t.Errorf("unexpected trigger: %s", body)
	}
}

func TestBackfillRefusals(t *testing.T) {
	loading := fakeItem("other", "running", "")
	provisioning := fakeItem("other", "queued", `,"provision_only":true`)
	truncating := `{"banner":{"run_id":"run-0","truncate_history":true},"in_progress":%s,"queue":[],"past":[]}`

	for name, tc := range map[string]struct {
		fake   *fakeBackfills
		detail []string
	}{
		"missing loader": {
			&fakeBackfills{previewSkipped: `{"datamodel_name":"ORDERS","reason":"not_loadable","detail":"No loader covers DB2 to KAFKA."}`},
			[]string{"ORDERS", "no backfill loader", "No loader covers DB2 to KAFKA."},
		},
		"code of a newer data-plane": {
			&fakeBackfills{previewSkipped: `{"datamodel_name":"ORDERS","reason":"on_the_moon","detail":null}`},
			[]string{"ORDERS: on_the_moon"},
		},
		"trigger refused": {
			&fakeBackfills{triggerRefusals: []fakeRefusal{{http.StatusBadRequest, "lake: Iceberg cannot be emptied."}}},
			[]string{"lake: Iceberg cannot be emptied."},
		},
		"no permission": {
			&fakeBackfills{triggerRefusals: []fakeRefusal{{http.StatusForbidden, "nope"}}},
			[]string{"403", "nope"},
		},
		"active run empties its destinations": {
			&fakeBackfills{bannerBefore: fmt.Sprintf(truncating, loading)},
			[]string{"run-0", `mode "truncate"`},
		},
	} {
		t.Run(name, func(t *testing.T) {
			result, diags, _ := runFakeBackfill(t, tc.fake, backfillRequest{})
			if result != nil {
				t.Errorf("expected no result, got %+v", result)
			}
			requireDiag(t, diags, "Backfill Refused", tc.detail...)
			if len(tc.fake.triggers) != 0 {
				t.Errorf("expected nothing started, got %v", tc.fake.triggers)
			}
		})
	}

	// A run that only creates destinations takes the mode of the load joining it.
	f := &fakeBackfills{bannerBefore: fmt.Sprintf(truncating, provisioning), script: []string{completedItem(1)}}
	if _, diags, _ := runFakeBackfill(t, f, backfillRequest{}); diags.HasError() {
		t.Errorf("expected a provisioning run to be joined, got %v", diags)
	}
}

func TestBackfillRetriesABusyRun(t *testing.T) {
	busy := fakeRefusal{http.StatusConflict, "retry in a few seconds"}
	f := &fakeBackfills{triggerRefusals: []fakeRefusal{busy, busy}, script: []string{completedItem(1)}}
	if _, diags, _ := runFakeBackfill(t, f, backfillRequest{}); diags.HasError() {
		t.Errorf("unexpected diagnostics: %v", diags)
	}
}

func TestBackfillFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		item   string
		detail []string
	}{
		"size limit at launch": {
			fakeItem("item-1", "failed", `,"error_reason":"The table is over the size limit.","run_id":"run-1"`),
			[]string{"MYLIB.ORDERS to orders", "The table is over the size limit."},
		},
		"emptied then failed": {
			fakeItem("item-1", "failed", `,"error_reason":"boom","truncated_at":"2026-12-21T10:00:00Z","run_id":"run-1"`),
			[]string{"boom", "emptied at 2026-12-21T10:00:00Z"},
		},
		"cancelled": {
			fakeItem("item-1", "cancelled", `,"run_id":"run-1"`),
			[]string{"cancelled before it started"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			result, diags, _ := runFakeBackfill(t, &fakeBackfills{script: []string{tc.item}}, backfillRequest{})
			if result != nil {
				t.Errorf("expected no result, got %+v", result)
			}
			requireDiag(t, diags, "Backfill Failed", tc.detail...)
		})
	}
}

func TestBackfillUnmeasuredAndReusedRows(t *testing.T) {
	item := fakeItem("item-1", "completed", `,"already_loaded":true,"run_id":"run-1"`)
	result, diags, _ := runFakeBackfill(t, &fakeBackfills{script: []string{item}}, backfillRequest{})
	if result == nil || result.RowsWritten != nil {
		t.Errorf("expected unmeasured rows to stay nil, got %+v", result)
	}
	requireDiag(t, diags, "Backfill Read No Row", "MYLIB.ORDERS to orders")
}

func TestBackfillStopsWaiting(t *testing.T) {
	running := []string{fakeItem("item-1", "running", "")}
	_, diags, _ := runFakeBackfill(t, &fakeBackfills{script: running}, backfillRequest{Timeout: 20 * time.Millisecond})
	requireDiag(t, diags, "Backfill Not Finished", "still not finished after 20ms", "MYLIB.ORDERS to orders: running", "goes on in the data-plane")

	_, diags, _ = runFakeBackfill(t, &fakeBackfills{script: running, statusErrors: 1000}, backfillRequest{})
	requireDiag(t, diags, "Backfill Not Finished", "could not follow it", "502")

	// The run's items are of another run: ours is gone.
	other := []string{fakeItem("item-1", "completed", `,"run_id":"run-9"`)}
	_, diags, _ = runFakeBackfill(t, &fakeBackfills{script: other}, backfillRequest{})
	requireDiag(t, diags, "Backfill Not Finished", "no longer lists the load of MYLIB.ORDERS")
}

func TestParseBackfillTimeout(t *testing.T) {
	if d, err := parseBackfillTimeout(""); err != nil || d != time.Hour {
		t.Errorf("expected the 1h default, got %v, %v", d, err)
	}
	for _, v := range []string{"soon", "0s", "-1m"} {
		if _, err := parseBackfillTimeout(v); err == nil {
			t.Errorf("expected %q to be refused", v)
		}
	}
}
