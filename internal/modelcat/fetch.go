// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The limits of every catalog fetch.
const (
	fetchTimeout   = 20 * time.Second
	maxPublicBody  = 32 << 20 // a public catalog
	maxListingBody = 5 << 20  // a vendor's model list
	maxRedirects   = 3
	maxHeaderValue = 1024 // an ETag or Last-Modified longer than this is not kept
)

// fetchResult is what a public fetch learned besides the body.
type fetchResult struct {
	NotModified  bool
	ETag         string
	LastModified string
	SHA256       string // hex SHA-256 of the body
}

// safeURL is u as an error text may show it: scheme, host and path, never user info or a query.
func safeURL(u *url.URL) string {
	return u.Scheme + "://" + u.Host + u.Path
}

// statusError is an answer other than 200 or 304. Its text is "GET <safe URL>: HTTP <code>", as before it
// was typed; CheckKey reads Code to tell a refused key (401, 403) from a vendor that failed.
type statusError struct {
	where string // "GET " + safeURL
	Code  int
}

func (e *statusError) Error() string { return fmt.Sprintf("%s: HTTP %d", e.where, e.Code) }

// get fetches rawURL with header through a copy of the outbound client: a 20-second limit, redirects only to
// the same host and never from https to http, at most three of them, and a body of at most limit bytes. An
// answer other than 200 or 304 is an error naming the status. No error text holds the body or the query.
func (s *Service) get(ctx context.Context, rawURL string, header http.Header, limit int64) (*http.Response, []byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, nil, core.Errorf(core.ErrInvalid, "a catalog fetch needs an http or https URL with a host")
	}
	where := "GET " + safeURL(u)
	c := *s.client
	c.Timeout = fetchTimeout
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		switch {
		case len(via) > maxRedirects:
			return fmt.Errorf("more than %d redirects", maxRedirects)
		case req.URL.Host != via[0].URL.Host:
			return errors.New("a redirect to another host is refused")
		}
		for _, v := range via {
			if v.URL.Scheme == "https" && req.URL.Scheme != "https" {
				return errors.New("a redirect from https to http is refused")
			}
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %v", where, err)
	}
	for k, vs := range header {
		req.Header[k] = vs
	}
	resp, err := c.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, nil, fmt.Errorf("%s: %v", where, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotModified:
		return resp, nil, nil
	default:
		return nil, nil, &statusError{where: where, Code: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, nil, fmt.Errorf("%s: reading the answer: %v", where, err)
	}
	if int64(len(body)) > limit {
		return nil, nil, fmt.Errorf("%s: the answer is larger than %d bytes", where, limit)
	}
	return resp, body, nil
}

// headerValue is a response header kept in the source state, or "" when it is too long to keep.
func headerValue(h http.Header, name string) string {
	v := h.Get(name)
	if len(v) > maxHeaderValue {
		return ""
	}
	return v
}

// fetchPublic fetches a public catalog: the URL a source's settings name, conditional on the last fetch's
// ETag and Last-Modified. A 304 answers NotModified and no body. While BOBR_CATALOG_OFFLINE is set nothing
// is fetched.
func (s *Service) fetchPublic(ctx context.Context, rawURL string, prev core.SourceState) (body []byte, res fetchResult, err error) {
	if s.cfg.CatalogOffline {
		return nil, fetchResult{}, core.Errorf(core.ErrInvalid, "BOBR_CATALOG_OFFLINE is set: no public catalog is fetched")
	}
	h := http.Header{}
	if prev.ETag != "" {
		h.Set("If-None-Match", prev.ETag)
	}
	if prev.LastModified != "" {
		h.Set("If-Modified-Since", prev.LastModified)
	}
	resp, body, err := s.get(ctx, rawURL, h, maxPublicBody)
	if err != nil {
		return nil, fetchResult{}, err
	}
	if resp.StatusCode == http.StatusNotModified {
		return nil, fetchResult{NotModified: true, ETag: cmp.Or(headerValue(resp.Header, "ETag"), prev.ETag),
			LastModified: cmp.Or(headerValue(resp.Header, "Last-Modified"), prev.LastModified)}, nil
	}
	sum := sha256.Sum256(body)
	return body, fetchResult{ETag: headerValue(resp.Header, "ETag"), LastModified: headerValue(resp.Header, "Last-Modified"),
		SHA256: hex.EncodeToString(sum[:])}, nil
}

// fetchListing fetches a vendor's list: GET t.BaseURL + path, with the lister's header, then the vendor's key,
// then the vendor's headers, so a vendor header can replace any of them, as on a call. The key goes in the
// vendor's key_header when set, else in keyHeader, the lister's own default ("" means Authorization: Bearer):
// the list endpoint is the lister's API, whatever the vendor's adapter is. The key goes only to that base URL,
// and no error text holds it. A vendor whose secret is not a header key (another auth mode, a service-account
// key say) or that is on a platform is refused before any request: its secret must never be sent as a key.
func (s *Service) fetchListing(ctx context.Context, t core.Target, path string, header http.Header, keyHeader string) ([]byte, error) {
	if (t.VendorSpec.Auth != "" && t.VendorSpec.Auth != core.AuthHeader) || t.VendorSpec.Platform != "" {
		return nil, errors.New("bobr lists only vendors whose key goes in a header") // the listers name the vendor
	}
	h := http.Header{}
	for k, vs := range header {
		h[http.CanonicalHeaderKey(k)] = vs
	}
	if t.APIKey != "" {
		switch {
		case t.KeyHeader != "":
			h.Set(t.KeyHeader, t.APIKey)
		case keyHeader != "":
			h.Set(keyHeader, t.APIKey)
		default:
			h.Set("Authorization", "Bearer "+t.APIKey)
		}
	}
	for k, v := range t.Headers {
		h.Set(k, v)
	}
	resp, body, err := s.get(ctx, strings.TrimRight(t.BaseURL, "/")+path, h, maxListingBody)
	if err == nil && resp.StatusCode != http.StatusOK {
		u, _ := url.Parse(strings.TrimRight(t.BaseURL, "/") + path)
		err = fmt.Errorf("GET %s: HTTP %d", safeURL(u), resp.StatusCode)
	}
	if err != nil {
		return nil, scrubKey(err, t.APIKey)
	}
	return body, nil
}

// scrubKey is err with every copy of key in its text replaced, so a key never reaches a log or a run row.
func scrubKey(err error, key string) error {
	if err == nil || key == "" || !strings.Contains(err.Error(), key) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), key, "[key]"))
}
