package client

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListTeamsWalksEveryPage(t *testing.T) {
	var pagesSeen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/teams/" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if got := r.URL.Query().Get("size"); got != "100" {
			t.Errorf("size = %q, want 100", got)
		}
		p := r.URL.Query().Get("page")
		pagesSeen = append(pagesSeen, p)
		_, _ = fmt.Fprintf(w, `{"items":[{"id":"t%s","name":"team-%s"}],"total":2,"page":%s,"size":100,"pages":2}`, p, p, p)
	}))
	defer server.Close()

	teams, err := NewClient(server.URL, "tok", false).ListTeams(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(teams) != 2 || teams[0].ID != "t1" || teams[1].Name != "team-2" {
		t.Errorf("teams = %+v", teams)
	}
	if len(pagesSeen) != 2 {
		t.Errorf("pages requested = %v, want [1 2]", pagesSeen)
	}
}

func TestListConnectorsQueriesSourcesAndTargetsOfTheEnv(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("env_id"); got != "env-1" {
			t.Errorf("env_id = %q, want env-1", got)
		}
		switch r.URL.Path {
		case "/connectors/source-config":
			_, _ = w.Write([]byte(`{"items":[{"id":"s1","name":"src"}],"pages":1}`))
		case "/connectors/target-config":
			_, _ = w.Write([]byte(`{"items":[{"id":"d1","name":"dst"}],"pages":1}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	got, err := NewClient(server.URL, "tok", false).ListConnectors(context.Background(), "env-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 || got[0].ID != "s1" || got[1].ID != "d1" {
		t.Errorf("connectors = %+v", got)
	}
}

func TestListEnvsStopsOnEmptyPage(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"items":[],"pages":0}`))
	}))
	defer server.Close()

	envs, err := NewClient(server.URL, "tok", false).ListEnvs(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(envs) != 0 || calls != 1 {
		t.Errorf("envs = %+v after %d calls", envs, calls)
	}
}
