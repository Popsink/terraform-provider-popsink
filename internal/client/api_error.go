package client

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// APIError is a non-2xx answer from the data-plane.
type APIError struct {
	// StatusCode is the HTTP status of the answer.
	StatusCode int
	// Request is "METHOD /path?query", empty when unknown.
	Request string
	// Body is the response body, verbatim.
	Body []byte
}

func (e *APIError) Error() string {
	request := "API request"
	if e.Request != "" {
		request = "API request " + e.Request
	}
	if e.StatusCode == http.StatusForbidden {
		return fmt.Sprintf("%s failed with status 403 (forbidden): %s. The provider's credentials "+
			"have no permission for this operation: with an organization API key, give the key a role on "+
			"the environment (admin to create or change resources)", request, string(e.Body))
	}
	return fmt.Sprintf("%s failed with status %d: %s", request, e.StatusCode, string(e.Body))
}

// Detail returns the reason the data-plane gives as a plain string,
// {"detail": "..."}, or "" when the body has another shape.
func (e *APIError) Detail() string {
	var envelope struct {
		Detail json.RawMessage `json:"detail"`
	}
	var text string
	if json.Unmarshal(e.Body, &envelope) != nil || json.Unmarshal(envelope.Detail, &text) != nil {
		return ""
	}
	return text
}

// ValidationProblem is one reason the data-plane refused a request body.
type ValidationProblem struct {
	// Location is the path to the refused value inside the request body, without
	// FastAPI's leading "body" step: ["json_configuration", "schemas"] for a
	// create, ["schemas"] for a check-credentials call. Empty when the
	// data-plane did not say which value it refused (a model-level rule, or a
	// detail sent as a plain string).
	Location []string
	// Message is the data-plane's reason, without pydantic's "Value error, "
	// prefix.
	Message string
}

// Field renders Location as a dotted path, list indexes in brackets:
// "schemas[0]", "collection_schemas.orders._id". Empty when Location is.
func (p ValidationProblem) Field() string {
	var b strings.Builder
	for _, step := range p.Location {
		if isIndex(step) {
			b.WriteString("[" + step + "]")
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('.')
		}
		b.WriteString(step)
	}
	return b.String()
}

func isIndex(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// ValidationProblems reads a 422 answer. The data-plane sends two shapes:
// FastAPI's own request validation, {"detail": [{"loc": [...], "msg": "..."}]},
// and its domain refusals, {"detail": "..."}. It returns nil for any other
// status or for a body in neither shape.
func (e *APIError) ValidationProblems() []ValidationProblem {
	if e.StatusCode != http.StatusUnprocessableEntity {
		return nil
	}
	var envelope struct {
		Detail json.RawMessage `json:"detail"`
	}
	if err := json.Unmarshal(e.Body, &envelope); err != nil || len(envelope.Detail) == 0 {
		return nil
	}

	var text string
	if err := json.Unmarshal(envelope.Detail, &text); err == nil {
		if text == "" {
			return nil
		}
		return []ValidationProblem{{Message: text}}
	}

	var items []struct {
		Loc []any  `json:"loc"`
		Msg string `json:"msg"`
	}
	if err := json.Unmarshal(envelope.Detail, &items); err != nil {
		return nil
	}
	problems := make([]ValidationProblem, 0, len(items))
	for _, item := range items {
		loc := make([]string, 0, len(item.Loc))
		for i, step := range item.Loc {
			s := fmt.Sprint(step)
			if f, ok := step.(float64); ok {
				s = fmt.Sprintf("%d", int64(f))
			}
			if i == 0 && s == "body" {
				continue
			}
			loc = append(loc, s)
		}
		problems = append(problems, ValidationProblem{
			Location: loc,
			Message:  strings.TrimPrefix(item.Msg, "Value error, "),
		})
	}
	return problems
}
