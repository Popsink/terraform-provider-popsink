package client

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestValidationProblems(t *testing.T) {
	cases := map[string]struct {
		status int
		body   string
		want   []ValidationProblem
	}{
		"fastapi request validation": {
			status: 422,
			body: `{"detail":[{"type":"missing","loc":["body","schemas"],"msg":"Field required"},` +
				`{"type":"int_parsing","loc":["body","json_configuration","ports",1],"msg":"Input should be a valid integer"}]}`,
			want: []ValidationProblem{
				{Location: []string{"schemas"}, Message: "Field required"},
				{Location: []string{"json_configuration", "ports", "1"}, Message: "Input should be a valid integer"},
			},
		},
		"model validator has no field": {
			status: 422,
			body:   `{"detail":[{"type":"value_error","loc":["body"],"msg":"Value error, a rest catalog needs: oauth2_client_secret"}]}`,
			want:   []ValidationProblem{{Location: []string{}, Message: "a rest catalog needs: oauth2_client_secret"}},
		},
		"domain refusal is a string": {
			status: 422,
			body:   `{"detail":"'schemas' must be a list of IBM i library names"}`,
			want:   []ValidationProblem{{Message: "'schemas' must be a list of IBM i library names"}},
		},
		"not a 422":      {status: 400, body: `{"detail":"bad"}`},
		"not json":       {status: 422, body: `oops`},
		"no detail":      {status: 422, body: `{}`},
		"unknown detail": {status: 422, body: `{"detail":{"a":1}}`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := (&APIError{StatusCode: tc.status, Body: []byte(tc.body)}).ValidationProblems()
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestValidationProblemField(t *testing.T) {
	cases := map[string][]string{
		"schemas":                       {"schemas"},
		"schemas[0]":                    {"schemas", "0"},
		"collection_schemas.orders._id": {"collection_schemas", "orders", "_id"},
		"":                              nil,
	}
	for want, location := range cases {
		if got := (ValidationProblem{Location: location}).Field(); got != want {
			t.Errorf("Field(%v) = %q, want %q", location, got, want)
		}
	}
}

// TestCheckResponseIsAPIError locks in that callers can read the status and
// body of a refusal, and that the message is unchanged.
func TestCheckResponseIsAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"detail":"nope"}`))
	}))
	defer server.Close()

	_, err := NewClient(server.URL, "tok", false).CreateConnector(t.Context(), &ConnectorCreate{})
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected an *APIError, got %T: %v", err, err)
	}
	if apiErr.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("status = %d", apiErr.StatusCode)
	}
	if want := "API request POST /connectors/ failed with status 422: {\"detail\":\"nope\"}"; err.Error() != want {
		t.Errorf("message = %q, want %q", err.Error(), want)
	}
	if !strings.Contains((&APIError{StatusCode: 403}).Error(), "no permission") {
		t.Error("expected the 403 message to explain the missing role")
	}
}
