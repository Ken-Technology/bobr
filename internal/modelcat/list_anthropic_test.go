// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// recorder is a local vendor that answers each request with answer and keeps what it was asked.
type recorder struct {
	mu   sync.Mutex
	reqs []*http.Request
	srv  *httptest.Server
}

func newRecorder(t *testing.T, answer func(n int, r *http.Request) (status int, body string)) *recorder {
	t.Helper()
	rec := &recorder{}
	rec.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.mu.Lock()
		rec.reqs = append(rec.reqs, r.Clone(context.Background()))
		n := len(rec.reqs)
		rec.mu.Unlock()
		status, body := answer(n, r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(rec.srv.Close)
	return rec
}

func (r *recorder) requests() []*http.Request {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.reqs)
}

func anthropicList(t *testing.T, tg core.Target) ([]core.ListedModel, error) {
	t.Helper()
	return listers["anthropic"](fetchService(t, config.Config{})).List(context.Background(), tg)
}

func TestAnthropicListerOnFakeVendor(t *testing.T) {
	b := fakevendor.Start(t)
	b.Key = "sk-fake-b"
	b.SetModels(fakevendor.Model{ID: "swift-3"})
	tg := core.Target{Vendor: "fake-b", Adapter: "anthropic", BaseURL: b.URL, APIKey: "sk-fake-b"}

	got, err := anthropicList(t, tg)
	if err != nil {
		t.Fatal(err)
	}
	if want := []core.ListedModel{{ID: "swift-3", Status: "ga"}}; !slices.Equal(got, want) {
		t.Fatalf("listed %+v, want %+v", got, want)
	}
	reqs := b.Requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want one", len(reqs))
	}
	q, _ := url.ParseQuery(reqs[0].Query)
	if r := reqs[0]; r.Method != "GET" || r.Path != "/v1/models" || r.Header.Get("anthropic-version") != "2023-06-01" ||
		r.Header.Get("x-api-key") != "sk-fake-b" || q.Get("limit") != "1000" || q.Has("after_id") {
		t.Fatalf("request %s %s?%s %v", r.Method, r.Path, r.Query, r.Header)
	}

	tg.APIKey = "wrong"
	_, err = anthropicList(t, tg)
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") || !strings.Contains(err.Error(), "fake-b") || strings.Contains(err.Error(), "wrong") {
		t.Fatalf("a wrong key: %v, want HTTP 401 naming fake-b, with no key in the text", err)
	}
}

func TestAnthropicListerPages(t *testing.T) {
	rec := newRecorder(t, func(_ int, r *http.Request) (int, string) {
		if r.URL.Query().Get("after_id") == "" {
			return 200, `{"data":[{"id":"m-1","type":"model"},{"id":"m-2","type":"model"}],"has_more":true,"first_id":"m-1","last_id":"m-2"}`
		}
		return 200, `{"data":[{"id":"m-3","type":"model"},{"id":"m-4","type":"model"}],"has_more":false,"first_id":"m-3","last_id":"m-4"}`
	})
	got, err := anthropicList(t, core.Target{Vendor: "v", Adapter: "anthropic", BaseURL: rec.srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if want := []core.ListedModel{{ID: "m-1", Status: "ga"}, {ID: "m-2", Status: "ga"}, {ID: "m-3", Status: "ga"}, {ID: "m-4", Status: "ga"}}; !slices.Equal(got, want) {
		t.Fatalf("listed %+v, want %+v", got, want)
	}
	reqs := rec.requests()
	if len(reqs) != 2 {
		t.Fatalf("%d requests, want two", len(reqs))
	}
	if q := reqs[1].URL.Query(); q.Get("after_id") != "m-2" || q.Get("limit") != "1000" || reqs[1].URL.Path != "/v1/models" {
		t.Fatalf("second request %s", reqs[1].URL)
	}

	// has_more with no last_id ends the list: there is no page to ask for.
	rec = newRecorder(t, func(int, *http.Request) (int, string) {
		return 200, `{"data":[{"id":"m-1"}],"has_more":true,"first_id":null,"last_id":null}`
	})
	got, err = anthropicList(t, core.Target{Vendor: "v", Adapter: "anthropic", BaseURL: rec.srv.URL})
	if err != nil || len(got) != 1 || len(rec.requests()) != 1 {
		t.Fatalf("has_more with no last_id: %+v %v after %d requests, want m-1 after one", got, err, len(rec.requests()))
	}

	// A list that never ends is refused after ten pages.
	rec = newRecorder(t, func(n int, _ *http.Request) (int, string) {
		return 200, fmt.Sprintf(`{"data":[{"id":"m-%d"}],"has_more":true,"last_id":"m-%d"}`, n, n)
	})
	_, err = anthropicList(t, core.Target{Vendor: "v", Adapter: "anthropic", BaseURL: rec.srv.URL})
	if err == nil || !strings.Contains(err.Error(), "anthropic list: more than 10 pages") {
		t.Fatalf("an endless list: %v, want the 10-page error", err)
	}
	if n := len(rec.requests()); n != 10 {
		t.Fatalf("an endless list: %d requests, want 10", n)
	}
}

func TestAnthropicListerLifecycle(t *testing.T) {
	cases := []struct {
		entry string
		want  core.ListedModel
	}{
		{`{"id":"a-absent"}`, core.ListedModel{ID: "a-absent", Status: "ga"}},
		{`{"id":"a-null","lifecycle":null,"deprecated_at":null,"retires_at":null}`, core.ListedModel{ID: "a-null", Status: "ga"}},
		{`{"id":"a-empty","lifecycle":""}`, core.ListedModel{ID: "a-empty", Status: "ga"}},
		{`{"id":"a-active","lifecycle":"active"}`, core.ListedModel{ID: "a-active", Status: "ga"}},
		{`{"id":"a-dep","lifecycle":"deprecated","deprecated_at":"2027-01-31T00:00:00Z","retires_at":"2027-02-15"}`,
			core.ListedModel{ID: "a-dep", Status: "deprecated", DeprecatedAt: "2027-01-31", RetiresAt: "2027-02-15"}},
		{`{"id":"a-retires","lifecycle":null,"retires_at":"2027-02-15T23:30:00-05:00"}`,
			core.ListedModel{ID: "a-retires", Status: "deprecated", RetiresAt: "2027-02-16"}},
		{`{"id":"a-beta","lifecycle":"beta"}`, core.ListedModel{ID: "a-beta", Status: "preview"}},
		{`{"id":"a-preview","lifecycle":"preview"}`, core.ListedModel{ID: "a-preview", Status: "preview"}},
		{`{"id":"a-sunset","lifecycle":"sunset"}`, core.ListedModel{ID: "a-sunset", Status: "preview"}},
		{`{"id":"a-retired","lifecycle":"retired"}`, core.ListedModel{ID: "a-retired", Status: "retired"}},
		{`{"id":"a-retired-on","lifecycle":"retired","deprecated_at":"2026-01-05","retires_at":"2026-04-05T00:00:00Z"}`,
			core.ListedModel{ID: "a-retired-on", Status: "retired", DeprecatedAt: "2026-01-05", RetiresAt: "2026-04-05"}},
		{`{"id":"a-case","lifecycle":"Deprecated"}`, core.ListedModel{ID: "a-case", Status: "preview"}},
		{`{"id":"a-soon","lifecycle":"deprecated","deprecated_at":"soon","retires_at":"2027-13-01"}`,
			core.ListedModel{ID: "a-soon", Status: "deprecated"}},
		// Nothing else is read: an alias's canonical_id names no base id and no successor, and one that is not an
		// identity (<lab>/<model>) is not kept.
		{`{"id":"swift-3","type":"model","display_name":"Swift 3","created_at":"2026-11-20T00:00:00Z","canonical_id":"swift-3-20261120",
			"max_input_tokens":200000,"max_tokens":8192,"capabilities":{"tools":true},"lifecycle":"active"}`,
			core.ListedModel{ID: "swift-3", Status: "ga"}},
		// A canonical_id that is an identity is kept: the offer rule links the id to it.
		{`{"id":"swift-two","canonical_id":"acme/swift-2"}`, core.ListedModel{ID: "swift-two", Status: "ga", Canonical: "acme/swift-2"}},
		{`{"id":"swift-bad","canonical_id":"acme/swift 2"}`, core.ListedModel{ID: "swift-bad", Status: "ga"}},
	}
	var entries []string
	var want []core.ListedModel
	for _, c := range cases {
		entries = append(entries, c.entry)
		want = append(want, c.want)
	}
	rec := newRecorder(t, func(int, *http.Request) (int, string) {
		return 200, `{"data":[` + strings.Join(entries, ",") + `],"has_more":false}`
	})
	got, err := anthropicList(t, core.Target{Vendor: "v", Adapter: "anthropic", BaseURL: rec.srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("listed %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %s: got %+v, want %+v", cases[i].entry, got[i], want[i])
		}
	}
}

func TestAnthropicListerHeaders(t *testing.T) {
	rec := newRecorder(t, func(int, *http.Request) (int, string) { return 200, `{"data":[],"has_more":false}` })
	tg := core.Target{Vendor: "v", Adapter: "anthropic", BaseURL: rec.srv.URL + "/", APIKey: "sk-h", KeyHeader: "x-custom-key",
		Headers: map[string]string{"x-team": "t1"}}
	got, err := anthropicList(t, tg)
	if err != nil || len(got) != 0 {
		t.Fatalf("listed %+v %v, want an empty list", got, err)
	}
	reqs := rec.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want one", len(reqs))
	}
	h := reqs[0].Header
	if reqs[0].URL.Path != "/v1/models" || h.Get("x-custom-key") != "sk-h" || h.Get("x-api-key") != "" || h.Get("x-team") != "t1" ||
		h.Get("anthropic-version") != "2023-06-01" || h.Get("Authorization") != "" {
		t.Fatalf("request %s %v", reqs[0].URL, h)
	}
	if tg.BaseURL != rec.srv.URL+"/" {
		t.Errorf("the lister changed the caller's target: %q", tg.BaseURL)
	}
}

// TestListerKeyHeaderFollowsTheLister: the key goes in key_header when set, else in the lister's own header
// (x-api-key for anthropic, Authorization: Bearer for openai), whatever the vendor's adapter is; and the
// vendor's headers come after the key, so one can replace it, as on a call.
func TestListerKeyHeaderFollowsTheLister(t *testing.T) {
	rec := newRecorder(t, func(_ int, r *http.Request) (int, string) {
		if r.URL.Path == "/v1/models" {
			return 200, `{"data":[],"has_more":false}`
		}
		return 200, `{"object":"list","data":[]}`
	})
	for _, c := range []struct {
		name, lister, adapter string
		headers               map[string]string
		want                  map[string]string // header to value; "" means absent
	}{
		{"anthropic lister on an openai vendor", "anthropic", "openai", nil,
			map[string]string{"x-api-key": "sk-1", "Authorization": ""}},
		{"openai lister on an anthropic vendor", "openai", "anthropic", nil,
			map[string]string{"Authorization": "Bearer sk-1", "x-api-key": ""}},
		{"openai lister on a gemini vendor", "openai", "gemini", nil,
			map[string]string{"Authorization": "Bearer sk-1", "x-goog-api-key": ""}},
		{"a vendor header replaces the anthropic key", "anthropic", "anthropic", map[string]string{"x-api-key": "sk-vendor"},
			map[string]string{"x-api-key": "sk-vendor"}},
		{"a vendor header replaces the openai key", "openai", "openai", map[string]string{"Authorization": "Bearer sk-vendor"},
			map[string]string{"Authorization": "Bearer sk-vendor"}},
		{"a vendor header replaces anthropic-version", "anthropic", "anthropic", map[string]string{"anthropic-version": "2099-01-01"},
			map[string]string{"anthropic-version": "2099-01-01", "x-api-key": "sk-1"}},
	} {
		tg := core.Target{Vendor: "v", Adapter: c.adapter, BaseURL: rec.srv.URL, APIKey: "sk-1", Headers: c.headers}
		before := len(rec.requests())
		if _, err := listers[c.lister](fetchService(t, config.Config{})).List(context.Background(), tg); err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		reqs := rec.requests()
		if len(reqs) != before+1 {
			t.Fatalf("%s: %d requests, want one", c.name, len(reqs)-before)
		}
		h := reqs[len(reqs)-1].Header
		for k, v := range c.want {
			if got := h.Get(k); got != v || (v == "" && len(h.Values(k)) != 0) {
				t.Errorf("%s: %s is %q, want %q", c.name, k, got, v)
			}
		}
	}
}

// TestAnthropicListerCanonicalMatches: an entry whose canonical_id is an identity of the catalog matches it by
// the offer rule, when no stored offer links the id; a stored link outranks it.
func TestAnthropicListerCanonicalMatches(t *testing.T) {
	rec := newRecorder(t, func(int, *http.Request) (int, string) {
		return 200, `{"data":[{"id":"swift-two","canonical_id":"acme/swift-2"},{"id":"swift-one","canonical_id":"acme/swift-2"},` +
			`{"id":"swift-nine","canonical_id":"acme/swift-9"},{"id":"swift-dated","canonical_id":"swift-2-20261120"}],"has_more":false}`
	})
	st := &catalogFake{models: map[string]bool{"acme/swift-1": true, "acme/swift-2": true}}
	s := New(Options{Store: st, Registry: registry.New(st, time.Minute, slog.New(slog.DiscardHandler)), Client: &http.Client{}})
	listed, err := listers["anthropic"](s).List(context.Background(), core.Target{Vendor: "fake-b", Adapter: "anthropic", BaseURL: rec.srv.URL})
	if err != nil || len(listed) != 4 {
		t.Fatalf("listed %+v %v, want four entries", listed, err)
	}
	vc := core.VendorCatalog{Provider: "demo-b"}
	offers := map[string]core.Offer{"swift-one": {Provider: "demo-b", ProviderModel: "swift-one", ModelID: "acme/swift-1", LinkedBy: "modelsdev"}}
	for i, want := range []struct{ identity, by, why string }{
		{"acme/swift-2", "offer", ""}, // the vendor's canonical id links it
		{"acme/swift-1", "offer", ""}, // models.dev's link outranks the vendor's canonical id
		{"", "", "no rule matched"},   // the canonical id names an identity the catalog does not have
		{"", "", "no rule matched"},   // a dated vendor id is not an identity
	} {
		identity, by, why, err := s.match(context.Background(), "fake-b", vc, listed[i], offers)
		if err != nil || identity != want.identity || by != want.by || why != want.why {
			t.Errorf("match(%+v) = %q %q %q %v; want %q %q %q", listed[i], identity, by, why, err, want.identity, want.by, want.why)
		}
	}
}

func TestAnthropicListerBadBody(t *testing.T) {
	for _, c := range []struct {
		status int
		body   string
		want   string
	}{
		{200, `{"data": "x", "has_more": false}`, "not an Anthropic model list"},
		{200, `[]`, "not an Anthropic model list"},
		{200, `{"has_more": false}`, "not an Anthropic model list"},
		{200, `{"data": [], "has_more": "no"}`, "not an Anthropic model list"},
		{200, `{"data": []}`, "not an Anthropic model list"},
		{500, `{"error": "secret-body-text"}`, "HTTP 500"},
	} {
		rec := newRecorder(t, func(int, *http.Request) (int, string) { return c.status, c.body })
		_, err := anthropicList(t, core.Target{Vendor: "fake-b", Adapter: "anthropic", BaseURL: rec.srv.URL})
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "fake-b") ||
			strings.Contains(err.Error(), "secret-body-text") {
			t.Errorf("%d %s: %v, want an error naming fake-b and %q", c.status, c.body, err, c.want)
		}
	}

	long := strings.Repeat("x", 200)
	rec := newRecorder(t, func(int, *http.Request) (int, string) {
		return 200, `{"data":[{"id":"ok-1"},{"id":"` + strings.Repeat("y", 201) + `"},{"id":"` + long + `"},{"id":""},{"id":"a b"},` +
			`{"id":"a\u0001b"},{"id":"a\u202eb"},{"id":"a\u200bb"},{"id":5},{"type":"model"},"an entry",{"id":"ok-2","lifecycle":7},{"id":"ok-3"}],"has_more":false}`
	})
	got, err := anthropicList(t, core.Target{Vendor: "v", Adapter: "anthropic", BaseURL: rec.srv.URL})
	if want := []core.ListedModel{{ID: "ok-1", Status: "ga"}, {ID: long, Status: "ga"}, {ID: "ok-3", Status: "ga"}}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("listed %+v %v, want ok-1, the 200-byte id and ok-3", got, err)
	}

	// More than 10,000 entries across pages is an error.
	rec = newRecorder(t, func(n int, _ *http.Request) (int, string) {
		ids := make([]string, 5001)
		for i := range ids {
			ids[i] = fmt.Sprintf(`{"id":"m-%d-%d"}`, n, i)
		}
		return 200, fmt.Sprintf(`{"data":[%s],"has_more":%t,"last_id":"m-%d"}`, strings.Join(ids, ","), n == 1, n)
	})
	_, err = anthropicList(t, core.Target{Vendor: "v", Adapter: "anthropic", BaseURL: rec.srv.URL})
	if err == nil || !strings.Contains(err.Error(), "more than 10000 entries") || len(rec.requests()) != 2 {
		t.Fatalf("10,002 entries over two pages: %v after %d requests, want the entries error", err, len(rec.requests()))
	}
}
