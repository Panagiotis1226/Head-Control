package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/panagiotis1226/head-control/internal/dnsrecords"
	"github.com/panagiotis1226/head-control/internal/hsclient"
	"github.com/panagiotis1226/head-control/internal/policy"
)

// apiError is the single error envelope the SPA consumes.
type apiError struct {
	Error apiErrorBody `json:"error"`
}

type apiErrorBody struct {
	// Code is Head-Control's own code, or headscale's problem code (such as
	// name_taken or policy_invalid) when headscale refused the request.
	Code    string `json:"code"`
	Message string `json:"message"`
	// HeadscaleCode and HeadscaleStatus are set when the error came from
	// headscale, whatever Code says.
	HeadscaleCode   string `json:"headscaleCode,omitempty"`
	HeadscaleStatus int    `json:"headscaleStatus,omitempty"`
	// Fields lists the request fields headscale refused.
	Fields []hsclient.FieldError `json:"fields,omitempty"`
	// Details is headscale's own detail object for the code: the problems
	// and failed tests of policy_invalid, the nodes of user_has_nodes, the
	// tags of tags_not_permitted.
	Details map[string]json.RawMessage `json:"details,omitempty"`
	// RequestID is headscale's ID of the request, to find it in its log.
	RequestID string `json:"requestId,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, apiError{Error: apiErrorBody{Code: code, Message: message}})
}

// upstreamError maps an error from the headscale client (or the policy and
// DNS managers) onto the SPA envelope and the status to answer with.
//
// Headscale's own 401 becomes a 502: an invalid upstream API key must never
// read as "your UI session expired". What headscale refused because of the
// request itself (400, 409, 422) keeps its status and its code, so the UI
// can tell name_taken from policy_invalid.
func upstreamError(err error) (int, apiErrorBody) {
	var nw *policy.NotWritableError
	if errors.As(err, &nw) {
		return http.StatusConflict, apiErrorBody{Code: "policy_not_writable", Message: nw.Reason}
	}
	var conflict *dnsrecords.ConflictError
	if errors.As(err, &conflict) {
		return http.StatusConflict, apiErrorBody{Code: "conflict", Message: conflict.Error()}
	}

	he, ok := hsclient.AsError(err)
	if !ok {
		return http.StatusBadGateway, apiErrorBody{Code: "upstream_error", Message: err.Error()}
	}
	e := apiErrorBody{
		Message: he.Message(), HeadscaleCode: he.Code, HeadscaleStatus: he.HTTPStatus,
		Fields: he.Fields, Details: he.Details, RequestID: he.RequestID,
	}
	switch {
	case hsclient.IsUnauthenticated(err):
		e.Code = "headscale_unauthenticated"
		e.Message = "headscale rejected this server's API key (expired or revoked). Create a new key with `headscale api keys create` and update HEADSCALE_API_KEY."
		return http.StatusBadGateway, e
	case hsclient.IsRateLimited(err):
		e.Code = "headscale_rate_limited"
		e.Message = "headscale's rate limit refused the request (api.rate_limit in its configuration). Try again in a moment."
		if secs := int(he.RetryAfter.Seconds()); secs > 0 {
			e.Message = fmt.Sprintf("headscale's rate limit refused the request (api.rate_limit in its configuration). Try again in %d seconds.", secs)
		}
		return http.StatusTooManyRequests, e
	case hsclient.IsNotFound(err):
		e.Code = "not_found"
		if e.Message == "" {
			e.Message = "headscale does not know this object"
		}
		return http.StatusNotFound, e
	case hsclient.IsConflict(err):
		e.Code = "conflict"
		return http.StatusConflict, e
	case he.Code == hsclient.CodeForbidden:
		e.Code = "headscale_forbidden"
		return http.StatusBadGateway, e
	case he.Code != "" && (he.HTTPStatus == http.StatusBadRequest || he.HTTPStatus == http.StatusConflict ||
		he.HTTPStatus == http.StatusUnprocessableEntity):
		e.Code = he.Code
		return he.HTTPStatus, e
	case he.HTTPStatus == http.StatusBadRequest:
		// The legacy API answers without a problem code.
		e.Code = "invalid_argument"
		return http.StatusBadRequest, e
	case he.Code == hsclient.CodeUnhealthy:
		e.Code = "headscale_unhealthy"
		return http.StatusBadGateway, e
	}
	e.Code = "headscale_error"
	if e.Message == "" {
		e.Message = "headscale returned an unexpected response"
	}
	return http.StatusBadGateway, e
}

// writeUpstreamErr answers with what upstreamError makes of err.
func writeUpstreamErr(w http.ResponseWriter, err error) {
	writeUpstreamErrWith(w, err, nil)
}

// writeUpstreamErrWith is writeUpstreamErr with further members beside
// "error", such as the fresh object after a conflict.
func writeUpstreamErrWith(w http.ResponseWriter, err error, extra map[string]any) {
	status, body := upstreamError(err)
	if he, ok := hsclient.AsError(err); ok && he.RetryAfter > 0 && status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", strconv.Itoa(int(he.RetryAfter.Seconds())))
	}
	out := map[string]any{"error": body}
	for k, v := range extra {
		out[k] = v
	}
	writeJSON(w, status, out)
}

// writeAuthErr is writeUpstreamErr for a call about a registration auth ID:
// the ID never goes back in full, whatever the error says.
func writeAuthErr(w http.ResponseWriter, err error, authID string) {
	status, body := upstreamError(err)
	body.Message = scrubAuthID(body.Message, authID)
	if he, ok := hsclient.AsError(err); ok && he.RetryAfter > 0 && status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", strconv.Itoa(int(he.RetryAfter.Seconds())))
	}
	writeJSON(w, status, map[string]any{"error": body})
}

// decodeBody reads a JSON request body into v (1MB cap).
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeBodyLimit(w, r, v, 1<<20)
}

// decodeBodyLimit reads a JSON request body of at most limit bytes into v.
func decodeBodyLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body: "+err.Error())
		return false
	}
	return true
}
