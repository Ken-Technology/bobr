// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/langfuse"
)

// ErrorFormat is how a route writes its errors.
type ErrorFormat int

const (
	FormatAdmin     ErrorFormat = iota // {"error": {"code", "message"}}
	FormatOpenAI                       // {"error": {"message", "type", "param": null, "code"}}
	FormatAnthropic                    // {"type": "error", "error": {"type", "message"}}
	FormatLangfuse                     // Langfuse's {"message", "error"}; its key check also reads Basic auth
)

type adminError struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string             `json:"code"`
	Message string             `json:"message"`
	Kind    core.ErrorKind     `json:"kind,omitempty"`   // with code vendor_error, budget_exceeded or privacy_unmet: the last attempt's error kind; with a refusal's code, its kind
	Checks  []core.CheckResult `json:"checks,omitempty"` // with code check_failed: every check of the refused move
}

type openAIError struct {
	Error struct {
		Message string  `json:"message"`
		Type    string  `json:"type"`
		Param   *string `json:"param"`
		Code    string  `json:"code"`
	} `json:"error"`
}

type anthropicError struct {
	Type  string `json:"type"`
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// writeJSON writes v as JSON with the status and Content-Type: application/json. The status goes out first,
// so a value JSON cannot encode leaves the body empty: the route's log line then carries the error.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		if rec, ok := w.(*recorder); ok {
			rec.err = err
		}
	}
}

// writeError writes one error in format f.
func writeError(w http.ResponseWriter, f ErrorFormat, status int, code, message string) {
	switch f {
	case FormatOpenAI:
		var e openAIError
		e.Error.Message, e.Error.Code, e.Error.Type = message, code, "invalid_request_error"
		switch {
		case code == codeBudget:
			e.Error.Type = "insufficient_quota" // what OpenAI answers for a spent quota
		case status >= 500:
			e.Error.Type = "server_error"
		}
		writeJSON(w, status, e)
	case FormatAnthropic:
		var e anthropicError
		e.Type, e.Error.Type, e.Error.Message = "error", anthropicType(status), message
		writeJSON(w, status, e)
	case FormatLangfuse: // code is not sent: Langfuse names an error by its status
		writeJSON(w, status, langfuse.Error{Message: message, Error: langfuseErrorName(status)})
	default:
		writeJSON(w, status, adminError{Error: errorDetail{Code: code, Message: message}})
	}
}

// The codes of the call errors bobr's own hooks cause: a spent budget, and a privacy rule no vendor met.
const (
	codeBudget  = "budget_exceeded"
	codePrivacy = "privacy_unmet"
)

// errHops is the error of a call that has passed through too many bobr gateways.
var errHops = errors.New("the call passed through more than 2 bobr gateways; a vendor's base URL points back at bobr")

// refusalOf answers err's *core.Refusal when its Status is a 4xx or 5xx. Any other Status (0 when the code that
// built it left it out) is a bug there: the refusal is not answered as one, so the call answers 500 internal and is
// logged, instead of WriteHeader panicking.
func refusalOf(err error) *core.Refusal {
	var rf *core.Refusal
	if errors.As(err, &rf) && rf.Status >= 400 && rf.Status <= 599 {
		return rf
	}
	return nil
}

// callErrorStatus maps a CallResult's error to an HTTP status and an error code.
// Every call route takes its status from it, whatever its error format; the
// code is the one the OpenAI-compatible and Anthropic-compatible routes answer.
// A vendor error answers its answerKind.
func callErrorStatus(err error) (status int, code string) {
	if rf := refusalOf(err); rf != nil { // tenancy: a refusal names its own status and code
		return rf.Status, rf.Code
	}
	var ve *core.VendorError
	switch {
	case errors.Is(err, errHops):
		return http.StatusLoopDetected, "loop"
	case errors.Is(err, core.ErrInvalid):
		return http.StatusBadRequest, "invalid"
	case errors.Is(err, core.ErrNotFound):
		return http.StatusNotFound, "not_found"
	case errors.Is(err, core.ErrUnreadable):
		return http.StatusServiceUnavailable, "unavailable"
	case !errors.As(err, &ve):
		return http.StatusInternalServerError, "internal"
	}
	switch kind := answerKind(ve); kind {
	case core.ErrRateLimit:
		return http.StatusTooManyRequests, string(kind)
	case core.ErrBudget:
		return http.StatusTooManyRequests, codeBudget
	case core.ErrPrivacy:
		return http.StatusBadRequest, codePrivacy
	case core.ErrTimeout, core.ErrExpired:
		return http.StatusGatewayTimeout, string(kind)
	case core.ErrCanceled:
		return 499, string(kind)
	case core.ErrBadRequest, core.ErrRefused, core.ErrContextLength:
		return http.StatusBadRequest, string(kind)
	case core.ErrCircuitOpen, core.ErrLimited:
		return http.StatusServiceUnavailable, string(kind)
	case core.ErrServer, core.ErrAuth, core.ErrBilling, core.ErrEmptyOutput, core.ErrBadOutput, core.ErrUnavailable:
		return http.StatusBadGateway, string(kind)
	}
	return http.StatusInternalServerError, "internal"
}

// writeCallError answers a failed call in format f. Every call route answers
// the error of a call that ran through it, after setCallHeaders, and writes no
// error answer of its own. It sets x-should-retry on every answer ("true" only
// for limited and circuit_open, unless a route vendor's retry_ms ran out in
// the call: VendorError.Waited) and Retry-After (whole seconds, at least 1)
// for rate_limit, limited and circuit_open, and for budget when the refusal
// says when to try again.
//
// The status is callErrorStatus's in every format, except that on the
// Anthropic route unavailable answers 404, which its SDK never retries. The
// OpenAI and Anthropic formats carry callErrorStatus's code; FormatAdmin (the
// native and rerank routes) answers a vendor error with code vendor_error and
// its answerKind in "kind", except budget and privacy, which keep their own
// code (budget_exceeded, privacy_unmet) beside the kind.
//
// The caller's message never holds an address or a key: an auth or billing
// failure gets fixed text, and the vendor's own words stay on the ledger row.
//
// A *core.Refusal (a pick, a tenant key, a key bound to another tenant) is
// answered with its own status, code and message in every format, its kind in
// "kind" in FormatAdmin, and x-should-retry: false. A refusal with a
// RetryAfter (a rate limit) answers Retry-After and x-should-retry: true.
//
// A call whose last attempt failed on a tenant's key (tenantKeyRejected) answers
// 502 tenant_key_rejected in every format, with the row's kind in "kind" in
// FormatAdmin, x-should-retry: false and no Retry-After: it says whose credential
// failed, and an SDK never retries it.
func (a *API) writeCallError(w http.ResponseWriter, f ErrorFormat, res *CallResult) {
	if rf := refusalOf(res.Err); rf != nil { // tenancy: a refusal is answered with its own status, code, kind and message
		retry := "false"
		if rf.RetryAfter > 0 { // rate limits: bobr held the call back and no vendor saw it
			w.Header().Set("Retry-After", strconv.FormatInt(max(1, int64(math.Ceil(rf.RetryAfter.Seconds()))), 10))
			retry = "true"
		}
		w.Header().Set(core.HeaderShouldRetry, retry)
		if f == FormatAdmin {
			writeJSON(w, rf.Status, adminError{Error: errorDetail{Code: rf.Code, Message: rf.Message, Kind: rf.Kind}})
			return
		}
		writeError(w, f, rf.Status, rf.Code, rf.Message)
		return
	}
	if msg, kind, ok := tenantKeyRejected(res); ok { // tenancy: whose credential failed; never retried, nor on the operator's key
		w.Header().Set(core.HeaderShouldRetry, "false")
		if f == FormatAdmin {
			writeJSON(w, http.StatusBadGateway, adminError{Error: errorDetail{Code: core.CodeTenantKeyRejected, Message: msg, Kind: kind}})
			return
		}
		writeError(w, f, http.StatusBadGateway, core.CodeTenantKeyRejected, msg)
		return
	}
	status, code := callErrorStatus(res.Err)
	msg := res.Err.Error()
	retry := "false"
	var ve *core.VendorError
	switch {
	case status == http.StatusInternalServerError:
		a.p.Log.Error("call failed", "call_id", res.CallID, "err", res.Err)
		msg = "internal error; the server log has the details"
	case errors.As(res.Err, &ve):
		switch ve.Kind {
		case core.ErrRateLimit, core.ErrLimited, core.ErrCircuitOpen:
			secs := max(1, int64(math.Ceil(ve.RetryAfter.Seconds())))
			w.Header().Set("Retry-After", strconv.FormatInt(secs, 10))
			if ve.Kind != core.ErrRateLimit && !ve.Waited { // bobr already waited what the route allows
				retry = "true"
			}
		case core.ErrBudget:
			if ve.RetryAfter > 0 {
				secs := max(1, int64(math.Ceil(ve.RetryAfter.Seconds())))
				w.Header().Set("Retry-After", strconv.FormatInt(secs, 10))
			}
		}
		msg = callErrorMessage(res)
		kind := answerKind(ve)
		if f == FormatAnthropic && kind == core.ErrUnavailable {
			status = http.StatusNotFound
		}
		if f == FormatAdmin {
			adminCode := "vendor_error"
			if kind == core.ErrBudget || kind == core.ErrPrivacy {
				adminCode = code
			}
			w.Header().Set(core.HeaderShouldRetry, retry)
			writeJSON(w, status, adminError{Error: errorDetail{Code: adminCode, Message: msg, Kind: kind}})
			return
		}
	}
	w.Header().Set(core.HeaderShouldRetry, retry)
	writeError(w, f, status, code, msg)
}

// tenantKeyRejected answers the code of a call whose last attempt failed on a tenant's key: the vendor refused
// the key (auth, billing), or the key's account circuit, which such an answer opened, is open. A breaker that
// server errors or timeouts opened is not the key's fault: its circuit_open answers as on the operator's key.
// A skip for the input's size after it (core.LastTried) sent nothing, so the key's failure is still the call's.
// ok is false for every other call.
func tenantKeyRejected(res *CallResult) (msg string, kind core.ErrorKind, ok bool) {
	row, tried := core.LastTried(res.Rows)
	if !tried {
		return "", "", false
	}
	switch {
	case row.TenantKeyID == "":
		return "", "", false
	case row.ErrorKind == core.ErrAuth, row.ErrorKind == core.ErrBilling, row.ErrorKind == core.ErrCircuitOpen && res.accountRefused:
		return fmt.Sprintf("the tenant's key for %s was refused by the vendor (%s)", row.Vendor, row.ErrorKind), row.ErrorKind, true
	}
	return "", "", false
}

// answerKind is the kind a failed call answers for its last vendor error ve: bad_request when that vendor does not
// take a field the caller set (Declined), since the request has to change before any vendor can serve it, as when a
// single vendor refuses it, and ve's own kind otherwise. The attempt's row keeps ve's kind and the fact declined.
func answerKind(ve *core.VendorError) core.ErrorKind {
	if ve.Declined != "" {
		return core.ErrBadRequest
	}
	return ve.Kind
}

// callErrorMessage is the message of a failed call whose error is a *core.VendorError:
// "vendor <vendor>: <kind>: <detail>", where the kind is its answerKind and the detail is the vendor's message, or
// fixed text for auth and billing, so the caller never sees an address or a key. For any other error it is the
// error's own text.
func callErrorMessage(res *CallResult) string {
	var ve *core.VendorError
	if !errors.As(res.Err, &ve) {
		return res.Err.Error()
	}
	detail := ve.Message
	switch ve.Kind {
	case core.ErrAuth:
		detail = "the vendor did not accept the key bobr holds for it"
	case core.ErrBilling:
		detail = "the vendor account is out of credit or over its quota"
	}
	msg := string(answerKind(ve))
	if res.Vendor != "" {
		msg = "vendor " + res.Vendor + ": " + msg
	}
	if detail != "" {
		msg += ": " + detail
	}
	return msg
}

// anthropicType is the Anthropic error type for an HTTP status.
func anthropicType(status int) string {
	switch status {
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusNotFound:
		return "not_found_error"
	case http.StatusRequestEntityTooLarge:
		return "request_too_large"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	case 529:
		return "overloaded_error"
	}
	if status >= 500 {
		return "api_error"
	}
	return "invalid_request_error"
}

// langfuseErrorName is the name Langfuse gives an error of this status.
func langfuseErrorName(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "InvalidRequestError"
	case http.StatusUnauthorized:
		return "UnauthorizedError"
	case http.StatusForbidden:
		return "ForbiddenError"
	case http.StatusNotFound:
		return "LangfuseNotFoundError"
	case http.StatusMethodNotAllowed:
		return "MethodNotAllowedError"
	case http.StatusConflict:
		return "LangfuseConflictError"
	case http.StatusServiceUnavailable:
		return "ServiceUnavailableError"
	}
	if status >= 500 {
		return "InternalServerError"
	}
	return "InvalidRequestError"
}

// writeStoreError maps a store error: a *core.CheckError 409 check_failed with its checks in the admin
// format, any other ErrCheckFailed 409 check_failed, ErrForbidden 403 forbidden, ErrNotFound 404 not_found,
// ErrInvalid 400 invalid, ErrExists, ErrVersionConflict and ErrConflict 409 conflict, ErrUnreadable 503
// unavailable (message: err.Error()), a database refusing a character it cannot store (SQLSTATE 22P05, a NUL
// in a JSON column) 400 invalid, anything else 500 internal with a generic message, after logging the error.
func (a *API) writeStoreError(w http.ResponseWriter, f ErrorFormat, err error) {
	var ce *core.CheckError
	var sqlErr interface{ SQLState() string } // a *pgconn.PgError, without the api package importing the driver
	switch {
	case errors.As(err, &ce) && f == FormatAdmin:
		writeJSON(w, http.StatusConflict, adminError{Error: errorDetail{Code: "check_failed", Message: err.Error(), Checks: ce.Checks}})
	case errors.Is(err, core.ErrCheckFailed):
		writeError(w, f, http.StatusConflict, "check_failed", err.Error())
	case errors.Is(err, core.ErrForbidden):
		writeError(w, f, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, core.ErrNotFound):
		writeError(w, f, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, core.ErrInvalid):
		writeError(w, f, http.StatusBadRequest, "invalid", err.Error())
	case errors.Is(err, core.ErrExists), errors.Is(err, core.ErrVersionConflict), errors.Is(err, core.ErrConflict):
		writeError(w, f, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, core.ErrUnreadable):
		writeError(w, f, http.StatusServiceUnavailable, "unavailable", err.Error())
	case errors.As(err, &sqlErr) && sqlErr.SQLState() == "22P05":
		writeError(w, f, http.StatusBadRequest, "invalid", `the request holds a character that cannot be stored, like a NUL (\u0000)`)
	default:
		a.p.Log.Error("request failed", "err", err)
		writeError(w, f, http.StatusInternalServerError, "internal", "internal error; the server log has the details")
	}
}

// readJSON decodes the body (at most limit bytes, unknown fields refused) into v.
// Its error text is safe to return as a 400 invalid message.
func readJSON(w http.ResponseWriter, r *http.Request, limit int64, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			return fmt.Errorf("the body is larger than %d bytes", limit)
		case errors.Is(err, io.EOF):
			return errors.New("the body is empty; send a JSON object")
		}
		return fmt.Errorf("the body is not the JSON this route takes: %v", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("the body has data after the JSON object")
	}
	return nil
}
