// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ErrorFormat is how a route writes its errors.
type ErrorFormat int

const (
	FormatAdmin     ErrorFormat = iota // {"error": {"code", "message"}}
	FormatOpenAI                       // {"error": {"message", "type", "param": null, "code"}}
	FormatAnthropic                    // {"type": "error", "error": {"type", "message"}}
)

type adminError struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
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

// writeJSON writes v as JSON with the status and Content-Type: application/json.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError writes one error in format f.
func writeError(w http.ResponseWriter, f ErrorFormat, status int, code, message string) {
	switch f {
	case FormatOpenAI:
		var e openAIError
		e.Error.Message, e.Error.Code, e.Error.Type = message, code, "invalid_request_error"
		if status >= 500 {
			e.Error.Type = "server_error"
		}
		writeJSON(w, status, e)
	case FormatAnthropic:
		var e anthropicError
		e.Type, e.Error.Type, e.Error.Message = "error", anthropicType(status), message
		writeJSON(w, status, e)
	default:
		writeJSON(w, status, adminError{Error: errorDetail{Code: code, Message: message}})
	}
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

// writeStoreError maps a store error: ErrNotFound 404 not_found, ErrInvalid 400 invalid,
// ErrExists and ErrVersionConflict 409 conflict (message: err.Error()), anything else 500 internal
// with a generic message, after logging the error.
func (a *API) writeStoreError(w http.ResponseWriter, f ErrorFormat, err error) {
	switch {
	case errors.Is(err, core.ErrNotFound):
		writeError(w, f, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, core.ErrInvalid):
		writeError(w, f, http.StatusBadRequest, "invalid", err.Error())
	case errors.Is(err, core.ErrExists), errors.Is(err, core.ErrVersionConflict):
		writeError(w, f, http.StatusConflict, "conflict", err.Error())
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
