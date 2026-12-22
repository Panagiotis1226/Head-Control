package hsclient

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Problem codes of headscale's API v0 that Head-Control acts on. The server
// may add codes in any release; an unknown one is shown with its text.
const (
	CodeAuthRequestKind     = "auth_request_kind"
	CodeEmailTaken          = "email_taken"
	CodeExpiryInPast        = "expiry_in_past"
	CodeExpiryRequired      = "expiry_required"
	CodeForbidden           = "forbidden"
	CodeInternal            = "internal"
	CodeInvalidField        = "invalid_field"
	CodeInvalidRequest      = "invalid_request"
	CodeInvalidScope        = "invalid_scope"
	CodeNameTaken           = "name_taken"
	CodeNotFound            = "not_found"
	CodePolicyInvalid       = "policy_invalid"
	CodePolicyReadOnly      = "policy_read_only"
	CodePreconditionFailed  = "precondition_failed"
	CodeRateLimited         = "rate_limited"
	CodeRegistrationRefused = "registration_refused"
	CodeScopeRequiresTags   = "scope_requires_tags"
	CodeTagsNotPermitted    = "tags_not_permitted"
	CodeUnauthorized        = "unauthorized"
	CodeUnhealthy           = "unhealthy"
	CodeUpdateRefused       = "update_refused"
	CodeUserChanged         = "user_changed"
	CodeUserHasNodes        = "user_has_nodes"
	CodeUserManagedByOIDC   = "user_managed_by_oidc"
)

// FieldError is one refused field of a request.
type FieldError struct {
	Location string `json:"location"`
	Message  string `json:"message"`
}

// ProblemObject names the object a problem is about, when there is one.
type ProblemObject struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Error is a failure reported by headscale, decoded from its
// application/problem+json body (RFC 9457 with headscale's members).
type Error struct {
	HTTPStatus int `json:"httpStatus"`
	// Code is headscale's stable name for the failure, such as name_taken.
	// It is empty when the answer was not a problem document (a reverse
	// proxy's error page, for example).
	Code   string `json:"code"`
	Title  string `json:"title,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Fields lists the request fields the server refused.
	Fields []FieldError `json:"errors,omitempty"`
	// Details depends on Code; PolicyInvalid decodes the one of
	// policy_invalid.
	Details   map[string]json.RawMessage `json:"details,omitempty"`
	Object    *ProblemObject             `json:"object,omitempty"`
	RequestID string                     `json:"requestId,omitempty"`
	// RetryAfter is the wait a 429 or 503 asked for, zero when it named none.
	RetryAfter time.Duration `json:"-"`
	Raw        string        `json:"-"`
}

// Message is the sentence to show a person: the detail, the field errors
// when the detail says nothing about them, or the title.
func (e *Error) Message() string {
	msg := e.Detail
	if msg == "" {
		msg = e.Title
	}
	if len(e.Fields) > 0 {
		parts := make([]string, 0, len(e.Fields))
		for _, f := range e.Fields {
			if f.Location != "" {
				parts = append(parts, f.Location+": "+f.Message)
			} else {
				parts = append(parts, f.Message)
			}
		}
		fields := strings.Join(parts, "; ")
		if msg == "" {
			msg = fields
		} else if !strings.Contains(msg, e.Fields[0].Message) {
			msg += " (" + fields + ")"
		}
	}
	return msg
}

func (e *Error) Error() string {
	if msg := e.Message(); msg != "" {
		if e.Code != "" {
			return fmt.Sprintf("headscale: %s (%s, http %d)", msg, e.Code, e.HTTPStatus)
		}
		return fmt.Sprintf("headscale: %s (http %d)", msg, e.HTTPStatus)
	}
	return fmt.Sprintf("headscale: http %d: %s", e.HTTPStatus, truncate(e.Raw, 200))
}

// AsError returns the headscale *Error inside err, if there is one.
func AsError(err error) (*Error, bool) {
	var he *Error
	if errors.As(err, &he) {
		return he, true
	}
	return nil, false
}

// IsCode reports whether err is a headscale problem with this code.
func IsCode(err error, code string) bool {
	he, ok := AsError(err)
	return ok && he.Code == code
}

// IsNotFound reports whether headscale answered that the object does not
// exist.
func IsNotFound(err error) bool {
	he, ok := AsError(err)
	return ok && (he.Code == CodeNotFound || (he.Code == "" && he.HTTPStatus == http.StatusNotFound))
}

// IsUnauthenticated reports whether headscale rejected our API key.
func IsUnauthenticated(err error) bool {
	he, ok := AsError(err)
	return ok && (he.Code == CodeUnauthorized || he.HTTPStatus == http.StatusUnauthorized)
}

// IsConflict reports whether a write was refused because the object changed
// since the revision or ETag the caller sent.
func IsConflict(err error) bool { return IsCode(err, CodePreconditionFailed) }

// IsRateLimited reports whether headscale's rate limit refused the call.
func IsRateLimited(err error) bool {
	he, ok := AsError(err)
	return ok && (he.Code == CodeRateLimited || he.HTTPStatus == http.StatusTooManyRequests)
}

// IsPolicyReadOnly reports whether a policy write was refused because
// headscale reads its policy from a file (policy.mode: file).
func IsPolicyReadOnly(err error) bool { return IsCode(err, CodePolicyReadOnly) }

// PolicyError is one problem headscale found in a policy. Line and Column
// are 1-based and nil when the problem has no position.
type PolicyError struct {
	Message string `json:"message"`
	Line    *int   `json:"line"`
	Column  *int   `json:"column"`
}

// FailedTest is one test of the policy's tests or sshTests that did not
// hold.
type FailedTest struct {
	Kind   string  `json:"kind"` // "acl" or "ssh"
	Index  int     `json:"index"`
	Src    string  `json:"src"`
	Dst    string  `json:"dst"`
	User   *string `json:"user"`
	Want   string  `json:"want"`
	Got    string  `json:"got"`
	Line   *int    `json:"line"`
	Column *int    `json:"column"`
}

// PolicyInvalidDetails is what headscale found wrong with a policy. The
// lists hold the first problems up to the server's cap; the counts are of
// all of them.
type PolicyInvalidDetails struct {
	PolicyErrors     []PolicyError `json:"policyErrors"`
	PolicyErrorCount int           `json:"policyErrorCount"`
	FailedTests      []FailedTest  `json:"failedTests"`
	FailedTestCount  int           `json:"failedTestCount"`
	TestsNotRun      int           `json:"testsNotRun"`
}

// PolicyInvalid returns the details of a policy_invalid problem.
func PolicyInvalid(err error) (*PolicyInvalidDetails, bool) {
	he, ok := AsError(err)
	if !ok || he.Code != CodePolicyInvalid {
		return nil, false
	}
	d := &PolicyInvalidDetails{PolicyErrors: []PolicyError{}, FailedTests: []FailedTest{}}
	decodeDetail(he, "policyErrors", &d.PolicyErrors)
	decodeDetail(he, "policyErrorCount", &d.PolicyErrorCount)
	decodeDetail(he, "failedTests", &d.FailedTests)
	decodeDetail(he, "failedTestCount", &d.FailedTestCount)
	decodeDetail(he, "testsNotRun", &d.TestsNotRun)
	return d, true
}

// DetailStrings returns a list of strings from a problem's details, such as
// the tags of tags_not_permitted.
func DetailStrings(err error, key string) []string {
	he, ok := AsError(err)
	if !ok {
		return nil
	}
	var out []string
	decodeDetail(he, key, &out)
	return out
}

// DetailString returns one string from a problem's details, such as the
// reason of update_refused; "" when the problem has none.
func DetailString(err error, key string) string {
	he, ok := AsError(err)
	if !ok {
		return ""
	}
	var out string
	decodeDetail(he, key, &out)
	return out
}

// DetailNodes returns the nodes a problem names, such as those of
// user_has_nodes.
func DetailNodes(err error) []NodeRef {
	he, ok := AsError(err)
	if !ok {
		return nil
	}
	var out []NodeRef
	decodeDetail(he, "nodes", &out)
	return out
}

func decodeDetail(e *Error, key string, into any) {
	if raw, ok := e.Details[key]; ok && string(raw) != "null" {
		_ = json.Unmarshal(raw, into)
	}
}

// parseError builds an *Error from a non-2xx response, tolerating bodies
// that are not problem documents (HTML from a misconfigured reverse proxy,
// or the gRPC-style JSON of the legacy /api/v1).
func parseError(resp *http.Response, body []byte) *Error {
	e := &Error{HTTPStatus: resp.StatusCode, Raw: string(body)}
	var doc struct {
		Code      json.RawMessage `json:"code"`
		Title     string          `json:"title"`
		Detail    string          `json:"detail"`
		Message   string          `json:"message"` // legacy /api/v1
		Errors    []FieldError    `json:"errors"`
		Details   json.RawMessage `json:"details"`
		Object    *ProblemObject  `json:"object"`
		RequestID string          `json:"requestId"`
	}
	if json.Unmarshal(body, &doc) == nil {
		// v0 sends a string code; the legacy API a gRPC number, which is not
		// a problem code and is left out.
		var code string
		if json.Unmarshal(doc.Code, &code) == nil {
			e.Code = code
		}
		e.Title, e.Detail = doc.Title, doc.Detail
		if e.Detail == "" {
			e.Detail = doc.Message
		}
		e.Fields, e.Object, e.RequestID = doc.Errors, doc.Object, doc.RequestID
		var details map[string]json.RawMessage
		if json.Unmarshal(doc.Details, &details) == nil && len(details) > 0 {
			e.Details = details
		}
	}
	if e.Code == "" {
		// No problem document: name the common cases so callers can still
		// tell them apart.
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			e.Code = CodeUnauthorized
		case http.StatusTooManyRequests:
			e.Code = CodeRateLimited
		}
	}
	if ra := resp.Header.Get("Retry-After"); ra != "" {
		if secs, err := strconv.Atoi(strings.TrimSpace(ra)); err == nil && secs >= 0 {
			e.RetryAfter = time.Duration(secs) * time.Second
		} else if at, err := http.ParseTime(ra); err == nil {
			if d := time.Until(at); d > 0 {
				e.RetryAfter = d
			}
		}
	}
	return e
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
