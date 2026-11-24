// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/outbound"
)

// fetchTimeout bounds one media fetch. A variable so a test can shorten it.
var fetchTimeout = 2 * time.Minute

// Fetcher returns the function a route puts in MediaInput.Fetch: a GET with hc that reads at most max bytes.
// off returns nil, so MediaInput.Bytes refuses a URL. hc is Parts.MediaClient: it never follows a redirect
// and refuses loopback, private and link-local addresses. A nil hc is outbound.NewClient(true).
//
// The request carries only Accept and User-Agent: no key, no bobr header, no trace header. Every failure is a
// final bad_request *core.VendorError whose message never quotes the URL, except the end of the call's own
// context: canceled (a caller who hung up, which never counts against the vendor's circuit) or timeout,
// the kinds an attempt gets for it everywhere else.
func Fetcher(hc *http.Client, max int64, off bool) func(ctx context.Context, url string) ([]byte, string, error) {
	if off {
		return nil
	}
	if hc == nil {
		hc = outbound.NewClient(true)
	}
	c := *hc // whatever client the route was given: never follow a redirect, never send a cookie
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.Jar = nil
	return func(ctx context.Context, url string) ([]byte, string, error) {
		if !httpURL(url) {
			return nil, "", fetchError("bobr: the media url must be an http or https URL")
		}
		fctx, cancel := context.WithTimeout(ctx, fetchTimeout)
		defer cancel()
		// failed is the error of a transport failure: the call's own end, the fetch timeout, or no connection.
		// The call's own end is a VendorError, as the adapters make it: a raw ctx.Err() would become a
		// server_error, which counts toward opening the vendor's circuit.
		failed := func() error {
			switch {
			case errors.Is(ctx.Err(), context.Canceled):
				return &core.VendorError{Kind: core.ErrCanceled, Message: "canceled"}
			case ctx.Err() != nil:
				return &core.VendorError{Kind: core.ErrTimeout, Message: "timed out"}
			case errors.Is(fctx.Err(), context.DeadlineExceeded):
				return fetchError("bobr: the media url took longer than 2 minutes to fetch")
			}
			return fetchError("bobr: the media url could not be fetched: no connection, or its address is one bobr may not fetch")
		}
		req, err := http.NewRequestWithContext(fctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, "", fetchError("bobr: the media url must be an http or https URL")
		}
		req.Header.Set("Accept", "*/*")
		req.Header.Set("User-Agent", "bobr")
		resp, err := c.Do(req)
		if err != nil {
			return nil, "", failed()
		}
		defer resp.Body.Close()
		switch {
		case resp.StatusCode >= 300 && resp.StatusCode < 400:
			return nil, "", fetchError("bobr: the media url answered a redirect (HTTP " + strconv.Itoa(resp.StatusCode) +
				"); bobr does not follow redirects, send the final URL")
		case resp.StatusCode < 200 || resp.StatusCode >= 300:
			return nil, "", fetchError("bobr: the media url answered HTTP " + strconv.Itoa(resp.StatusCode))
		}
		tooLarge := fetchError("bobr: the media is larger than " + sizeText(max) + " (BOBR_MEDIA_MAX_BYTES)")
		if resp.ContentLength > max {
			return nil, "", tooLarge
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
		if err != nil {
			return nil, "", failed()
		}
		if int64(len(data)) > max {
			return nil, "", tooLarge
		}
		if len(data) == 0 {
			return nil, "", fetchError("bobr: the media url answered no bytes")
		}
		return data, bareType(resp.Header.Get("Content-Type")), nil
	}
}

// fetchError is a fetch failure: the caller's input, so bad_request, which stops the call.
func fetchError(msg string) error {
	return &core.VendorError{Kind: core.ErrBadRequest, Message: msg}
}

// sizeText is a byte count as a message names it: "<n> MiB" when n is a whole number of MiB, else "<n> bytes".
func sizeText(n int64) string {
	if n > 0 && n%(1<<20) == 0 {
		return strconv.FormatInt(n>>20, 10) + " MiB"
	}
	return strconv.FormatInt(n, 10) + " bytes"
}
