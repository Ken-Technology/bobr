// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package wire speaks bobr's own JSON protocol: the canonical types at {base_url}/{type}.
//
// Every request carries X-Bobr-Wire: 1 and the vendor key (Authorization: Bearer <key> unless key_header says
// otherwise). Every answer carries usage in the canonical form. An error answer is
// {"error": {"kind": "<a bobr error kind>", "message": "..."}} with any status. A wire vendor is untrusted:
// its answers are size-capped and decoded strictly, and the route checks them like any vendor's.
package wire

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/adapter/auth"
	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/core"
)

// Adapter is the wire adapter. Task 08 adds the other types in its own files.
type Adapter struct {
	base.Base
	hc *http.Client
}

var _ core.Adapter = (*Adapter)(nil)

// New returns the adapter. hc is the outbound client.
func New(hc *http.Client) *Adapter {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Adapter{hc: hc}
}

// Name is "wire".
func (a *Adapter) Name() string { return "wire" }

func init() {
	core.RegisterAdapter(core.AdapterInfo{Name: "wire", Types: []core.OperationType{core.TypeEvaluation}})
}

// maxAnswer is the largest answer body read from a wire vendor: 32 MiB, the cap on every answer but speech. A
// variable so a test can lower it.
var maxAnswer int64 = 32 << 20

// maxRetryAfter caps the wait a vendor asks for.
const maxRetryAfter = time.Hour

// vendorKinds are the error kinds a wire vendor may name. bobr's own kinds (budget, circuit_open, limited,
// canceled, ...) are left out: a vendor cannot claim them.
var vendorKinds = map[core.ErrorKind]bool{
	core.ErrRateLimit: true, core.ErrServer: true, core.ErrTimeout: true, core.ErrEmptyOutput: true,
	core.ErrBadOutput: true, core.ErrBilling: true, core.ErrRefused: true, core.ErrAuth: true,
	core.ErrBadRequest: true, core.ErrContextLength: true, core.ErrUnavailable: true,
}

// post sends body as JSON to the target's base URL plus path, and decodes a 2xx answer strictly into out.
// Every failure but an auth.Apply error is a *core.VendorError, and no message holds the URL or the key.
func (a *Adapter) post(ctx context.Context, t core.Target, path string, body, out any) error {
	raw, ve := encode(t, body)
	if ve != nil {
		return ve
	}
	u := strings.TrimRight(t.BaseURL, "/") + path
	if len(t.VendorSpec.Query) > 0 {
		q := url.Values{}
		for k, v := range t.VendorSpec.Query {
			q.Set(k, v)
		}
		u += "?" + q.Encode()
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(raw))
	if err != nil {
		return &core.VendorError{Kind: core.ErrServer, Message: "bobr: the wire vendor's base URL is not valid"}
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "application/json")
	hr.Header.Set(VersionHeader, Version)
	for k, v := range t.Headers {
		hr.Header.Set(k, v)
	}
	if err := auth.Apply(ctx, a.hc, hr, t); err != nil { // the key goes last, so a header cannot replace it
		return err
	}
	resp, err := a.hc.Do(hr)
	if err != nil {
		return transportError(ctx, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return transportError(ctx, err)
	}
	if int64(len(data)) > maxAnswer {
		return &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: resp.StatusCode, Message: "bobr: the wire answer is larger than 32 MiB"}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return classify(resp.StatusCode, resp.Header, data)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	err = dec.Decode(out)
	if err == nil && dec.Decode(&struct{}{}) != io.EOF {
		err = errors.New("data after the JSON value")
	}
	if err != nil {
		return &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: resp.StatusCode,
			Message: "bobr: the wire answer does not match the protocol: " + cleanMessage(err.Error(), 300)}
	}
	return nil
}

// encode is body as JSON with a met privacy claim's body fields (t.ExtraBody) at its top level. tenancy: a field
// the body already holds, a protocol field such as model or the caller's extra, must hold the claim's value; another
// value fails closed with kind privacy, and the caller sends nothing (NotSent: the attempt's row is refused).
func encode(t core.Target, body any) ([]byte, *core.VendorError) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the wire request could not be encoded"}
	}
	if raw, err = base.WithClaimBody(raw, t.ExtraBody); err != nil {
		return nil, &core.VendorError{Kind: core.ErrPrivacy, NotSent: true,
			Message: fmt.Sprintf("bobr: the wire request %v: the call was not sent", err)}
	}
	return raw, nil
}

// transportError is a request that got no answer, or lost it half way. Go's own message names the address
// bobr dialed, so the message is fixed text.
func transportError(ctx context.Context, err error) *core.VendorError {
	var ne net.Error
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return &core.VendorError{Kind: core.ErrTimeout, Message: "timed out"}
	case errors.Is(ctx.Err(), context.Canceled), errors.Is(err, context.Canceled):
		return &core.VendorError{Kind: core.ErrCanceled, Message: "canceled"}
	}
	return &core.VendorError{Kind: core.ErrServer, Message: "bobr: the wire vendor could not be reached"}
}

// classify turns a non-2xx wire answer into a VendorError: the kind the body names when it is a vendor kind,
// else the kind of the status by the standard table.
func classify(status int, h http.Header, body []byte) *core.VendorError {
	var e struct {
		Error struct {
			Kind    string `json:"kind"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	ve := &core.VendorError{HTTPStatus: status, RetryAfter: retryAfter(h), Kind: statusKind(status)}
	if k := core.ErrorKind(e.Error.Kind); vendorKinds[k] {
		ve.Kind = k
	}
	ve.Message = cleanMessage(e.Error.Message, 500)
	if ve.Message == "" {
		ve.Message = "HTTP " + strconv.Itoa(status)
	}
	return ve
}

// statusKind is the error kind of a non-2xx status by the standard table: 429 rate_limit, 408 and 504 timeout,
// other 5xx server_error, 401 and 403 auth, 404 unavailable, other 4xx bad_request. Any other status is
// server_error.
func statusKind(status int) core.ErrorKind {
	switch {
	case status == http.StatusTooManyRequests:
		return core.ErrRateLimit
	case status == http.StatusRequestTimeout, status == http.StatusGatewayTimeout:
		return core.ErrTimeout
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		return core.ErrAuth
	case status == http.StatusNotFound:
		return core.ErrUnavailable
	case status >= 400 && status < 500:
		return core.ErrBadRequest
	}
	return core.ErrServer
}

// retryAfter reads Retry-After in seconds, between 0 and one hour. An HTTP date is not read.
func retryAfter(h http.Header) time.Duration {
	s, err := strconv.ParseFloat(strings.TrimSpace(h.Get("Retry-After")), 64)
	if err != nil || !(s > 0) {
		return 0
	}
	return time.Duration(min(s, maxRetryAfter.Seconds()) * float64(time.Second))
}

// cleanMessage is s without control characters, cut to at most n bytes on a character boundary.
func cleanMessage(s string, n int) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || r == utf8.RuneError {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > n {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}
