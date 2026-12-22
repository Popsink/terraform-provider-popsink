package provider

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

// fakeConnector is a data-plane holding one connector. Like the real one it
// adds a default and a key of its own, redacts the password, replaces the
// configuration on PATCH but keeps an omitted password, and never drops a table.
type fakeConnector struct {
	mu      sync.Mutex
	stored  map[string]any
	exists  bool
	patches int
	orphans int // connectors created while the previous one still existed
	noHash  bool
	kind    string // connector type; IBMI_SOURCE when empty
}

func (f *fakeConnector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var body struct {
		JsonConfiguration map[string]any `json:"json_configuration"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	switch r.Method + " " + r.URL.Path {
	case "POST /connectors/":
		if f.exists {
			f.orphans++
		}
		f.exists = true
		f.stored = f.normalize(body.JsonConfiguration)
	case "PATCH /connectors/c1":
		if body.JsonConfiguration != nil {
			f.patches++
			tables := splitTables(f.stored["whitelist"])
			for _, table := range splitTables(body.JsonConfiguration["whitelist"]) {
				if !slices.Contains(tables, table) {
					tables = append(tables, table)
				}
			}
			password := f.stored["password"]
			// auto_add_tables is merged field by field, kept when left out, removed by null.
			if previous, ok := f.stored[configAutoAddTables].(map[string]any); ok {
				sent, present := body.JsonConfiguration[configAutoAddTables]
				if block, ok := sent.(map[string]any); ok || !present {
					merged := maps.Clone(previous)
					maps.Copy(merged, block)
					body.JsonConfiguration[configAutoAddTables] = merged
				}
			}
			f.stored = f.normalize(body.JsonConfiguration)
			if len(tables) > 0 {
				f.stored["whitelist"] = strings.Join(tables, ",")
			}
			if _, sent := f.stored["password"]; !sent && password != nil {
				f.stored["password"] = password
			}
		}
	case "DELETE /connectors/c1":
		f.exists = false
		w.WriteHeader(http.StatusNoContent)
		return
	case "GET /connectors/c1":
	default:
		http.NotFound(w, r)
		return
	}
	if !f.exists {
		http.NotFound(w, r)
		return
	}
	_ = json.NewEncoder(w).Encode(f.read())
}

func (f *fakeConnector) normalize(config map[string]any) map[string]any {
	stored := map[string]any{"snapshot_mode": "initial", "_topic_prefix": "abc"}
	for key, value := range config {
		stored[key] = value
	}
	// The option's block is stored whole, its defaults filled in.
	if block, ok := stored[configAutoAddTables].(map[string]any); ok {
		full := map[string]any{"manually_excluded": []any{}, "max_tables": nil}
		maps.Copy(full, autoAddTablesDefaults)
		maps.Copy(full, block)
		template := map[string]any{
			"target_table_name": nil, "smt_config": nil, "error_table_enabled": false, "error_table_name": "",
			"apply_mapper": nil, "follow_schema": nil, "excluded_columns": nil,
		}
		if sent, ok := full[attrSubscriptionTemplate].(map[string]any); ok {
			maps.Copy(template, sent)
		}
		full[attrSubscriptionTemplate] = template
		stored[configAutoAddTables] = full
	}
	return stored
}

func (f *fakeConnector) read() client.ConnectorRead {
	shown := map[string]any{}
	for key, value := range f.stored {
		shown[key] = value
	}
	if _, literal := shown["password"].(string); literal {
		shown["password"] = redactedValue
	}
	read := client.ConnectorRead{
		ID: "c1", Name: "c", ConnectorType: cmp.Or(f.kind, "IBMI_SOURCE"), TeamID: "team-1", Status: "paused",
		JsonConfiguration: shown, TopicsConfigKey: "whitelist",
	}
	if !f.noHash {
		read.ConfigHash = hashJSON(f.stored)
	}
	return read
}

// change edits the stored configuration, as the UI would.
func (f *fakeConnector) change(edit func(config map[string]any)) func() {
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		edit(f.stored)
	}
}

type memoryPrivate map[string][]byte

func (m memoryPrivate) GetKey(_ context.Context, key string) ([]byte, diag.Diagnostics) {
	return m[key], nil
}

func (m memoryPrivate) SetKey(_ context.Context, key string, value []byte) diag.Diagnostics {
	m[key] = value
	return nil
}

func decode(t *testing.T, raw string) map[string]any {
	t.Helper()
	var config map[string]any
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		t.Fatal(err)
	}
	return config
}

func TestRefreshConfiguration(t *testing.T) {
	cases := map[string]struct {
		configured, before, after string
		set                       func(m *connectorResourceModel)
		writeOnly                 []string
		want                      string
	}{
		"nothing changed, whatever the server added": {
			configured: `{"port":446}`,
			before:     `{"port":"446","ssl":false,"password":"<redacted>"}`,
			after:      `{"port":"446","ssl":false,"password":"<redacted>"}`,
			want:       `{"port":446}`,
		},
		"a configured field": {
			configured: `{"host":"a","ratio":0.1}`, before: `{"host":"a","ratio":0.1}`, after: `{"host":"b","ratio":0.2}`,
			want: `{"host":"b","ratio":0.2}`,
		},
		"a default the configuration leaves out": {
			configured: `{"host":"a"}`, before: `{"host":"a","mode":"initial"}`, after: `{"host":"a","mode":"never"}`,
			want: `{"host":"a","mode":"never"}`,
		},
		"an option added, and blanks saved by the form": {
			configured: `{"host":"a"}`, before: `{"host":"a"}`,
			after: `{"host":"a","ssl":true,"note":"","extra":null,"tags":[],"opts":{}}`,
			want:  `{"host":"a","ssl":true}`,
		},
		"a configured field removed": {
			configured: `{"host":"a","ssl":true}`, before: `{"host":"a","ssl":true}`, after: `{"host":"a"}`,
			want: `{"host":"a"}`,
		},
		"one field of a nested object": {
			configured: `{"advanced":{"resources":{"cpu":"1","memory":"2Gi"}}}`,
			before:     `{"advanced":{"resources":{"cpu":"1","memory":"2Gi"},"shards":1}}`,
			after:      `{"advanced":{"resources":{"cpu":"4","memory":"2Gi"},"shards":1}}`,
			want:       `{"advanced":{"resources":{"cpu":"4","memory":"2Gi"}}}`,
		},
		"a nested object emptied": {
			configured: `{"host":"a","advanced":{"cpu":"1"}}`, before: `{"host":"a","advanced":{"cpu":"1"}}`, after: `{"host":"a"}`,
			want: `{"host":"a"}`,
		},
		"a key holding a slash": {
			configured: `{"labels":{"popsink.io/team":"a"}}`, before: `{"labels":{"popsink.io/team":"a"}}`,
			after: `{"labels":{"popsink.io/team":"b"}}`, want: `{"labels":{"popsink.io/team":"b"}}`,
		},
		"a list": {
			configured: `{"schemas":["A"]}`, before: `{"schemas":["A"]}`, after: `{"schemas":["A","B"]}`,
			want: `{"schemas":["A","B"]}`,
		},
		"a table added": {
			configured: `{"whitelist":"A, B"}`, before: `{"whitelist":"A,B"}`, after: `{"whitelist":"A,B,C"}`,
			want: `{"whitelist":"A, B"}`,
		},
		"a table removed": {
			configured: `{"whitelist":"A, B"}`, before: `{"whitelist":"A,B"}`, after: `{"whitelist":"B,C"}`,
			want: `{"whitelist":"B"}`,
		},
		"keys the server manages": {
			configured: `{"host":"a"}`,
			before:     `{"host":"a","_sync_state":{"x":1},"configuration":"{}","auto_add_tables":{"enabled":true,"manually_excluded":[]}}`,
			after:      `{"host":"a","_sync_state":{"x":2},"configuration":"{1}","auto_add_tables":{"enabled":true,"manually_excluded":["t"]}}`,
			want:       `{"host":"a"}`,
		},
		"a server key the configuration sets": {
			configured: `{"configuration":"{}"}`, before: `{"configuration":"{}"}`, after: `{"configuration":"{1}"}`,
			want: `{"configuration":"{1}"}`,
		},
		"a redacted value never reaches the state": {
			configured: `{"host":"a","password":"p"}`, before: `{"host":"a","password":"p"}`, after: `{"host":"a","password":"<redacted>"}`,
			want: `{"host":"a","password":"p"}`,
		},
		"secrets, even those the server shows": {
			configured: `{"host":"a"}`,
			before:     `{"host":"a","user":"u","token":"t","key":{"valueFrom":{"secretName":"s"}}}`,
			after:      `{"host":"a","user":"u2","token":"t2","key":{"valueFrom":{"secretName":"s2"}}}`,
			set: func(m *connectorResourceModel) {
				m.SensitiveConfiguration = stringMap(map[string]string{"user": "u"})
				m.SecretRefs = secretRefs(map[string][2]string{"key": {"s", "k"}})
			},
			writeOnly: []string{"token"},
			want:      `{"host":"a"}`,
		},
		"write-only keys unknown to an adopted baseline": {
			configured: `{"host":"a"}`, before: `{"host":"a","token":"t"}`, after: `{"host":"b","token":"t2"}`,
			set:  func(m *connectorResourceModel) { m.SensitiveConfigurationWOVersion = types.Int64Value(1) },
			want: `{"host":"b"}`,
		},
	}
	for name, tc := range cases {
		for _, attribute := range []string{attrConfiguration, attrJSONConfiguration} {
			t.Run(name+"/"+attribute, func(t *testing.T) {
				ctx := context.Background()
				model := connectorModel("IBMI_SOURCE")
				if attribute == attrConfiguration {
					model.Configuration = types.DynamicValue(jsonToTerraform(ctx, decode(t, tc.configured), nil))
				} else {
					model.JsonConfiguration = types.StringValue(tc.configured)
				}
				if tc.set != nil {
					tc.set(model)
				}
				read := func(config string) *client.ConnectorRead {
					return &client.ConnectorRead{ID: "c1", JsonConfiguration: decode(t, config), ConfigHash: hashJSON(config)}
				}

				private := memoryPrivate{}
				if d := newConnectorBaseline(read(tc.before), tc.writeOnly).save(ctx, private); d.HasError() {
					t.Fatal(d)
				}
				if raw := string(private[connectorBaselineKey]); strings.Contains(raw, `"t"`) || strings.Contains(raw, "initial") {
					t.Errorf("the baseline must hold hashes, not values: %s", raw)
				}
				baseline, d := loadConnectorBaseline(ctx, private)
				if d.HasError() || baseline == nil {
					t.Fatalf("baseline not loaded: %v", d)
				}
				if d := refreshConfiguration(ctx, model, read(tc.after), baseline); d.HasError() {
					t.Fatal(d)
				}

				value, _ := configuredValue(ctx, model)
				got, err := terraformValueToJSON(ctx, value)
				if err != nil {
					t.Fatal(err)
				}
				if hashJSON(got) != hashJSON(decode(t, tc.want)) {
					raw, _ := json.Marshal(got)
					t.Errorf("got %s, want %s", raw, tc.want)
				}
			})
		}
	}
}

// TestRefreshConfigurationKeepsTypes: a field set back on the data-plane
// compares equal to the configuration again, typed collections included.
func TestRefreshConfigurationKeepsTypes(t *testing.T) {
	ctx := context.Background()
	list := types.ListValueMust(types.StringType, []attr.Value{types.StringValue("A")})
	labels := types.MapValueMust(types.StringType, map[string]attr.Value{"env": types.StringValue("prod")})
	fields := map[string]attr.Value{"schemas": list, "labels": labels, "ratio": jsonToTerraform(ctx, 0.1, nil)}
	original := types.DynamicValue(objectOf(ctx, fields))

	model := connectorModel("IBMI_SOURCE")
	model.Configuration = original
	before := &client.ConnectorRead{JsonConfiguration: decode(t, `{"schemas":["A"],"labels":{"env":"prod"},"ratio":0.1}`)}
	after := &client.ConnectorRead{JsonConfiguration: decode(t, `{"schemas":["B"],"labels":{"env":"dev"},"ratio":0.2}`)}

	refreshConfiguration(ctx, model, after, newConnectorBaseline(before, nil))
	if model.Configuration.Equal(original) {
		t.Fatal("expected the drift in the state")
	}
	refreshConfiguration(ctx, model, before, newConnectorBaseline(after, nil))
	if !model.Configuration.Equal(original) {
		t.Errorf("got %s, want %s", model.Configuration, original)
	}
}

func TestLoadConnectorBaselineUnusable(t *testing.T) {
	for name, raw := range map[string]string{"absent": "", "not ours": `{}`, "invalid": `[`} {
		private := memoryPrivate{connectorBaselineKey: []byte(raw)}
		if baseline, d := loadConnectorBaseline(context.Background(), private); baseline != nil || d.HasError() {
			t.Errorf("%s: got %v, %v", name, baseline, d)
		}
	}
}
