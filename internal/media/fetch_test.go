// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/outbound"
)

// fetchSeen is what the test server saw of one request.
type fetchSeen struct {
	method, path string
	header       http.Header
}

func TestAudioFetch(t *testing.T) {
	const token = "sig=t0ken-s3cret"
	const max = 1 << 20
	var mu sync.Mutex
	var seen []fetchSeen
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, fetchSeen{r.Method, r.URL.Path, r.Header.Clone()})
		mu.Unlock()
		switch r.URL.Path {
		case "/a.wav":
			w.Header().Set("Content-Type", "audio/wav; rate=16000")
			_, _ = w.Write([]byte("RIFF-bytes"))
		case "/plain":
			w.Header()["Content-Type"] = nil // no type
			_, _ = w.Write([]byte("bytes"))
		case "/moved":
			http.Redirect(w, r, "/a.wav", http.StatusFound)
		case "/missing":
			http.NotFound(w, r)
		case "/declared-large":
			w.Header().Set("Content-Length", strconv.Itoa(max+1))
			w.WriteHeader(http.StatusOK)
		case "/chunked-large":
			fl := w.(http.Flusher)
			chunk := make([]byte, 64<<10)
			for sent := 0; sent <= max; sent += len(chunk) {
				if _, err := w.Write(chunk); err != nil {
					return
				}
				fl.Flush() // no Content-Length: the body is chunked
			}
		case "/exact":
			_, _ = w.Write(make([]byte, max))
		case "/empty":
			w.WriteHeader(http.StatusOK)
		case "/slow":
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}
	}))
	defer srv.Close()
	defer close(release)

	ctx := context.Background()
	fetch := Fetcher(outbound.NewClient(false), max, false)
	data, typ, err := fetch(ctx, srv.URL+"/a.wav?"+token)
	if err != nil || string(data) != "RIFF-bytes" || typ != "audio/wav" {
		t.Fatalf("fetch: %q %q %v", data, typ, err)
	}
	mu.Lock()
	first := seen[0]
	mu.Unlock()
	if first.method != http.MethodGet || first.header.Get("User-Agent") != "bobr" || first.header.Get("Accept") != "*/*" ||
		first.header.Get("Authorization") != "" || first.header.Get("Traceparent") != "" {
		t.Fatalf("the server saw %s with %v", first.method, first.header)
	}
	for name := range first.header {
		if strings.HasPrefix(strings.ToLower(name), "x-bobr") {
			t.Fatalf("the server saw header %s", name)
		}
	}
	if data, typ, err = fetch(ctx, srv.URL+"/plain"); err != nil || string(data) != "bytes" || typ != "" {
		t.Fatalf("no content type: %q %q %v", data, typ, err)
	}
	if data, _, err = fetch(ctx, srv.URL+"/exact"); err != nil || len(data) != max {
		t.Fatalf("max bytes: %d %v", len(data), err)
	}

	wantBadRequest := func(name, url, want string) {
		t.Helper()
		data, _, err := fetch(ctx, url)
		var ve *core.VendorError
		if data != nil || !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest || ve.Message != want {
			t.Fatalf("%s: %q %v, want bad_request %q", name, data, err, want)
		}
		if strings.Contains(err.Error(), token) || strings.Contains(err.Error(), srv.URL) {
			t.Fatalf("%s: the message quotes the URL: %v", name, err)
		}
	}
	mu.Lock()
	before := len(seen)
	mu.Unlock()
	wantBadRequest("redirect", srv.URL+"/moved?"+token,
		"bobr: the media url answered a redirect (HTTP 302); bobr does not follow redirects, send the final URL")
	mu.Lock()
	if len(seen) != before+1 || seen[before].path != "/moved" {
		t.Fatalf("the redirect was followed: %+v", seen[before:])
	}
	mu.Unlock()
	wantBadRequest("404", srv.URL+"/missing?"+token, "bobr: the media url answered HTTP 404")
	wantBadRequest("declared large", srv.URL+"/declared-large?"+token, "bobr: the media is larger than 1 MiB (BOBR_MEDIA_MAX_BYTES)")
	wantBadRequest("chunked large", srv.URL+"/chunked-large?"+token, "bobr: the media is larger than 1 MiB (BOBR_MEDIA_MAX_BYTES)")
	wantBadRequest("empty", srv.URL+"/empty?"+token, "bobr: the media url answered no bytes")
	wantBadRequest("not http", "ftp://example.com/a?"+token, "bobr: the media url must be an http or https URL")
	wantBadRequest("user info", "https://u:p@example.com/a?"+token, "bobr: the media url must be an http or https URL")

	// A cap that is not a whole number of MiB is named in bytes.
	small := Fetcher(outbound.NewClient(false), 4, false)
	if _, _, err := small(ctx, srv.URL+"/a.wav"); err == nil || !strings.HasSuffix(err.Error(), "bobr: the media is larger than 4 bytes (BOBR_MEDIA_MAX_BYTES)") {
		t.Fatalf("small cap: %v", err)
	}

	// The fetch timeout gives its own message. The call's own context ending is timeout or canceled, as for
	// any attempt, never a raw context error (the pipeline would make that a server_error, which counts
	// toward opening the vendor's circuit).
	saved := fetchTimeout
	fetchTimeout = 50 * time.Millisecond
	wantBadRequest("timeout", srv.URL+"/slow?"+token, "bobr: the media url took longer than 2 minutes to fetch")
	fetchTimeout = saved
	wantKind := func(name string, cctx context.Context, kind core.ErrorKind) {
		t.Helper()
		data, _, err := fetch(cctx, srv.URL+"/slow?"+token)
		var ve *core.VendorError
		if data != nil || !errors.As(err, &ve) || ve.Kind != kind || strings.Contains(err.Error(), token) {
			t.Fatalf("%s: %q %v, want kind %s", name, data, err, kind)
		}
	}
	dctx, dcancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer dcancel()
	wantKind("the call's deadline", dctx, core.ErrTimeout)
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := time.AfterFunc(50*time.Millisecond, cancel) // the caller hangs up during the fetch
	defer stop.Stop()
	wantKind("the caller hung up", cctx, core.ErrCanceled)

	// The default media client refuses loopback.
	deny := Fetcher(outbound.NewClient(true), max, false)
	data, _, err = deny(ctx, srv.URL+"/a.wav?"+token)
	var ve *core.VendorError
	if data != nil || !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest ||
		ve.Message != "bobr: the media url could not be fetched: no connection, or its address is one bobr may not fetch" ||
		strings.Contains(err.Error(), token) {
		t.Fatalf("loopback: %q %v", data, err)
	}

	// off returns no function.
	if Fetcher(outbound.NewClient(true), max, true) != nil {
		t.Fatal("off returned a fetch function")
	}

	// A client that follows redirects is made not to.
	follow := Fetcher(&http.Client{}, max, false)
	if _, _, err := follow(ctx, srv.URL+"/moved"); err == nil || !strings.Contains(err.Error(), "answered a redirect (HTTP 302)") {
		t.Fatalf("a following client: %v", err)
	}
}
