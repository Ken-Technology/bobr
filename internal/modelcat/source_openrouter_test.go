// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

// gatewayIDs is the ids of a batch's offers, in order; it fails the test when one is not of provider or links
// an identity.
func gatewayIDs(t *testing.T, b core.SourceBatch, provider string) []string {
	t.Helper()
	var ids []string
	for _, o := range b.Offers {
		ids = append(ids, o.ProviderModel)
		if o.Provider != provider || o.ModelID != "" || o.LinkedBy != "" {
			t.Errorf("offer %s/%s links %q by %q, want provider %s, no identity and no linked_by",
				o.Provider, o.ProviderModel, o.ModelID, o.LinkedBy, provider)
		}
	}
	return ids
}

// gatewayReason is the one reason a parse of a list of one entry skipped it for, or "" when it kept it.
func gatewayReason(t *testing.T, parse func([]byte) (core.SourceBatch, map[string]int, error), entry string) string {
	t.Helper()
	b, skips, err := parse([]byte(`{"data": [` + entry + `]}`))
	if err != nil {
		t.Fatalf("%s: %v", entry, err)
	}
	got := ""
	for reason, n := range skips {
		if n > 0 {
			got = reason
		}
	}
	if (got == "") != (len(b.Offers) == 1) {
		t.Errorf("%s: skipped as %q with %d offers", entry, got, len(b.Offers))
	}
	return got
}

func TestOpenRouterParse(t *testing.T) {
	b, err := openRouterSource{}.Parse(demoFile(t, "openrouter-sample.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"acme/swift-2", "acme/swift-2:free", "acme/swift-3", "acme/swift-4", "router/auto"}
	if got := gatewayIDs(t, b, "openrouter"); !slices.Equal(got, want) {
		t.Fatalf("offers %q, want %q", got, want)
	}
	if len(b.Models) != 0 || !b.AttachOnly {
		t.Errorf("%d identities, attach only %v: want none and true", len(b.Models), b.AttachOnly)
	}
	if b.PriceProvider != "openrouter" {
		t.Errorf("price provider %q, want openrouter: the batch prices OpenRouter's own offers", b.PriceProvider)
	}
	if vb, err := (vercelSource{}).Parse(demoFile(t, "vercel-sample.json")); err != nil || vb.PriceProvider != "" {
		t.Errorf("vercel price provider %q %v, want none: vercel stays a cross-check", vb.PriceProvider, err)
	}
	_, skips, err := parseOpenRouter(demoFile(t, "openrouter-sample.json"))
	if want := map[string]int{"moving_alias": 3, "invalid": 1, "duplicate": 1}; err != nil || !reflect.DeepEqual(skips, want) {
		t.Errorf("skips %v %v, want %v", skips, err, want)
	}
	// Of two entries with one id the first wins.
	if p := llOffer(t, b, "openrouter", "acme/swift-3").Price; p.Input != 3 || p.Output != 12 {
		t.Errorf("acme/swift-3 price %+v, want the first entry's 3 / 12", p)
	}

	long := strings.Repeat("a", 195)
	for _, c := range []struct{ entry, reason string }{
		{`null`, "invalid"},
		{`"acme/x"`, "invalid"},
		{`{}`, "invalid"},
		{`{"id": 7}`, "invalid"},
		{`{"id": null}`, "invalid"},
		{`{"id": ""}`, "invalid"},
		{`{"id": "acme/` + long + `"}`, ""}, // 200 bytes
		{`{"id": "acme/` + long + `b"}`, "invalid"},
		{`{"id": "acme/swift x"}`, "invalid"},
		{`{"id": "acme/swift\tx"}`, "invalid"},
		{`{"id": "acme/swift\u0085x"}`, "invalid"},
		{`{"id": "acme/x", "pricing": "free"}`, "invalid"},
		{`{"id": "acme/x", "pricing": {"prompt": 0.5}}`, "invalid"},
		{`{"id": "acme/x", "pricing": {"completion": true}}`, "invalid"},
		{`{"id": "acme/x", "expiration_date": 20270331}`, "invalid"},
		{`{"id": "acme/x", "pricing": null, "expiration_date": null}`, ""},
		{`{"id": "acme/x", "pricing": {"prompt": null, "image": 5}}`, ""}, // a price key this source does not read
		{`{"id": "acme/x", "alias_target": null}`, ""},
		{`{"id": "acme/x", "alias_target": {"name": "X", "slug": "acme/y"}}`, "moving_alias"},
		{`{"id": "~acme/x"}`, "moving_alias"},
		{`{"id": "acme/x-latest"}`, "moving_alias"},
		{`{"id": "acme/x-LATEST"}`, "moving_alias"},
		{`{"id": "acme/latest-x"}`, ""},
		{`{"id": "acme/x", "top_provider": 7, "architecture": "y", "released": "z"}`, ""},
	} {
		if got := gatewayReason(t, parseOpenRouter, c.entry); got != c.reason {
			t.Errorf("%s: skipped as %q, want %q", c.entry, got, c.reason)
		}
	}
}

func TestOpenRouterDates(t *testing.T) {
	b, err := openRouterSource{}.Parse(demoFile(t, "openrouter-sample.json"))
	if err != nil {
		t.Fatal(err)
	}
	if o := llOffer(t, b, "openrouter", "acme/swift-2"); o.RetiresAt != "2027-03-31" || o.DeprecatedAt != "" {
		t.Errorf("acme/swift-2 retires %q, deprecated %q: want 2027-03-31 and none", o.RetiresAt, o.DeprecatedAt)
	}
	for _, id := range []string{"acme/swift-3", "acme/swift-4"} {
		if o := llOffer(t, b, "openrouter", id); o.RetiresAt != "" {
			t.Errorf("%s retires %q, want none", id, o.RetiresAt)
		}
	}
	for _, d := range []string{"soon", "2027-02-30", "2027-3-31", "2027-03-31T00:00:00Z", "0000-01-01", ""} {
		b, _, err := parseOpenRouter([]byte(`{"data": [{"id": "acme/x", "expiration_date": "` + d + `"}]}`))
		if err != nil || len(b.Offers) != 1 || b.Offers[0].RetiresAt != "" {
			t.Errorf("expiration_date %q: %+v %v, want the entry kept with no retire date", d, b.Offers, err)
		}
	}
}

func TestOpenRouterCrossPrices(t *testing.T) {
	b, err := openRouterSource{}.Parse(demoFile(t, "openrouter-sample.json"))
	if err != nil {
		t.Fatal(err)
	}
	if p := llOffer(t, b, "openrouter", "acme/swift-2").Price; !reflect.DeepEqual(p, core.Price{Input: 2, Output: 8, CacheRead: 0.2}) {
		t.Errorf("acme/swift-2 price %+v, want exactly input 2, output 8, cache read 0.2", p)
	}
	for _, id := range []string{"acme/swift-2:free", "router/auto", "acme/swift-4"} {
		if p := llOffer(t, b, "openrouter", id).Price; !p.IsZero() {
			t.Errorf("%s price %+v, want none", id, p)
		}
	}
	for _, c := range []struct {
		pricing string
		want    core.Price
	}{
		{`{"prompt": "0.0000011", "completion": "0.0000044", "input_cache_read": "0.000000125", "input_cache_write": "0.00000375",
			"internal_reasoning": "0.00001", "request": "0.5"}`, core.Price{Input: 1.1, Output: 4.4, CacheRead: 0.125, CacheWrite: 3.75, Reasoning: 10}},
		{`{"prompt": "0", "completion": "-1", "input_cache_read": "0.0000001"}`, core.Price{}},
		{`{"input_cache_read": "0.0000001"}`, core.Price{}},
		{`{"prompt": "0.000001", "completion": "abc", "internal_reasoning": "-1"}`, core.Price{Input: 1}},
		{`{"prompt": "0", "completion": "0.000002"}`, core.Price{Output: 2}},
		{`{"prompt": "1e300", "completion": "NaN", "input_cache_read": "Inf"}`, core.Price{}},
	} {
		b, err := openRouterSource{}.Parse([]byte(`{"data": [{"id": "acme/x", "pricing": ` + c.pricing + `}]}`))
		if err != nil || len(b.Offers) != 1 {
			t.Fatalf("pricing %s: %+v %v", c.pricing, b.Offers, err)
		}
		if p := b.Offers[0].Price; !reflect.DeepEqual(p, c.want) {
			t.Errorf("pricing %s: %+v, want %+v", c.pricing, p, c.want)
		}
	}
}

func TestCrossPerMillion(t *testing.T) {
	for _, c := range []struct {
		s    string
		want float64
	}{{"0.000003", 3}, {"0.000015", 15}, {"0.0000002", 0.2}, {"3e-06", 3}, {"0", 0}, {"-0", 0}, {"0.0000000000001", 0}} {
		if got, ok := crossPerMillion(c.s); !ok || got != c.want {
			t.Errorf("crossPerMillion(%q) = %v %v, want exactly %v", c.s, got, ok, c.want)
		}
	}
	for _, s := range []string{"-1", "-0.000001", "abc", "", " 0.1", "NaN", "Inf", "1e400", "1e300"} {
		if got, ok := crossPerMillion(s); ok {
			t.Errorf("crossPerMillion(%q) = %v, true; want false", s, got)
		}
	}
}

// gatewayKinds are the two gateway sources: kind, parse, sample and the reader for a service and location.
var gatewayKinds = []struct {
	kind   string
	parse  func([]byte) (core.SourceBatch, map[string]int, error)
	sample string
	reader func(s *Service, location string) core.SourceReader
}{
	{"openrouter", parseOpenRouter, "openrouter-sample.json",
		func(s *Service, loc string) core.SourceReader {
			return openRouterSource{s: s, name: "openrouter", location: loc}
		}},
	{"vercel", parseVercel, "vercel-sample.json",
		func(s *Service, loc string) core.SourceReader {
			return vercelSource{s: s, name: "vercel", location: loc}
		}},
}

func TestGatewaySourcesBadTopLevel(t *testing.T) {
	var big bytes.Buffer
	big.WriteString(`{"data": [`)
	for i := range 50001 {
		if i > 0 {
			big.WriteString(",")
		}
		big.WriteString("{}")
	}
	big.WriteString("]}")
	limit := big.Bytes()[:big.Len()-len(",{}]}")]
	limit = append(slices.Clip(limit), "]}"...) // 50,000 entries

	for _, g := range gatewayKinds {
		for _, bad := range []string{`[]`, `{"data": {}}`, big.String(), `null`, `{}`, `{"data": null}`, `{"data": "x"}`, ``,
			`"x"`, `{"data": []} {}`, `{"data": [}`} {
			if _, _, err := g.parse([]byte(bad)); err == nil {
				t.Errorf("%s: %.40q gives no error", g.kind, bad)
			} else if !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), g.kind+": ") {
				t.Errorf("%s: %.40q gives %v", g.kind, bad, err)
			}
		}
		if _, _, err := g.parse(big.Bytes()); err == nil || err.Error() != g.kind+": the list has more than 50000 entries" {
			t.Errorf("%s: 50,001 entries: %v", g.kind, err)
		}
		// data is read one entry at a time: entry 50,001 fails the parse before the rest is read, so a list cut
		// short after it still gives the cap's error, not a JSON one.
		cut := append(slices.Clip(big.Bytes()[:big.Len()-len("]}")]), `,{"id": "x`...)
		if _, _, err := g.parse(cut); err == nil || !errors.Is(err, core.ErrInvalid) || err.Error() != g.kind+": the list has more than 50000 entries" {
			t.Errorf("%s: 50,001 entries, then a cut: %v", g.kind, err)
		}
		if b, skips, err := g.parse(limit); err != nil || len(b.Offers) != 0 || skips["invalid"] != 50000 {
			t.Errorf("%s: 50,000 entries: %d offers, %v, %v", g.kind, len(b.Offers), skips, err)
		}
		if b, skips, err := g.parse([]byte(` {"data": []} `)); err != nil || len(b.Offers) != 0 || !b.AttachOnly ||
			!reflect.DeepEqual(skips, map[string]int{"moving_alias": 0, "invalid": 0, "duplicate": 0}) {
			t.Errorf("%s: an empty list: %+v %v %v", g.kind, b, skips, err)
		}
	}
}

func TestGatewaySourcesFetch(t *testing.T) {
	for _, g := range gatewayKinds {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			if r.Header.Get("If-None-Match") == `"v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"v1"`)
			w.Header().Set("Last-Modified", "Tue, 24 Nov 2026 09:00:00 GMT")
			w.Write(demoFile(t, g.sample))
		}))
		t.Cleanup(srv.Close)
		loc := srv.URL + "/v1/models?mirror=1"
		s := fetchService(t, config.Config{})
		// 01:30 on the 21st three hours east of UTC is 22:30 on the 20th in UTC.
		s.clock = fakeClock{time.Date(2026, 11, 21, 1, 30, 0, 0, time.FixedZone("east", 3*3600))}
		src := g.reader(s, loc)
		want, _, err := g.parse(demoFile(t, g.sample))
		if err != nil {
			t.Fatal(err)
		}
		if g.kind == "openrouter" {
			// OpenRouter writes its own offers' prices, so each one says where it was read, without the
			// mirror's query, and the run's UTC day; Vercel's are cross-checks, never written.
			for i := range want.Offers {
				if p := &want.Offers[i].Price; !p.IsZero() {
					p.SourceURL, p.AsOf = srv.URL+"/v1/models", "2026-11-20"
				}
			}
		}
		b, err := src.Fetch(context.Background(), core.SourceState{})
		if err != nil || !reflect.DeepEqual(b.Offers, want.Offers) || !b.AttachOnly || len(b.Models) != 0 || b.ETag != `"v1"` ||
			b.LastModified != "Tue, 24 Nov 2026 09:00:00 GMT" || len(b.SHA256) != 64 || b.URL != loc || b.NotModified {
			t.Fatalf("%s: first fetch %+v %v", g.kind, b, err)
		}
		b, err = src.Fetch(context.Background(), core.SourceState{ETag: b.ETag, LastModified: b.LastModified})
		if err != nil || !b.NotModified || !b.AttachOnly || b.ETag != `"v1"` || b.URL != loc || len(b.Offers) != 0 {
			t.Fatalf("%s: second fetch %+v %v, want not modified", g.kind, b, err)
		}
		if src.Name() != g.kind || hits.Load() != 2 {
			t.Errorf("%s: name %q, %d requests", g.kind, src.Name(), hits.Load())
		}
		if _, err := g.reader(fetchService(t, config.Config{CatalogOffline: true}), srv.URL).Fetch(context.Background(),
			core.SourceState{}); err == nil || hits.Load() != 2 {
			t.Errorf("%s: offline: %v after %d requests, want refused with no request", g.kind, err, hits.Load())
		}
		if _, err := g.reader(fetchService(t, config.Config{}), srv.URL).(core.SourceParser).Parse([]byte(`[]`)); err == nil {
			t.Errorf("%s: the reader's Parse takes a list that is not an object", g.kind)
		}
	}
}

// TestGatewaySourcesOffByDefault reads the sources as GET /admin/v1/catalog/sources answers them (it serves
// Service.Sources for the caller's project): both gateways are built, and off until an admin turns them on.
func TestGatewaySourcesOffByDefault(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	infos, err := e.s.Sources(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]SourceInfo{}
	for _, in := range infos {
		byName[in.Name] = in
	}
	for _, c := range []struct{ name, location string }{
		{"openrouter", "https://openrouter.ai/api/v1/models"},
		{"vercel", "https://ai-gateway.vercel.sh/v1/models"},
	} {
		in, ok := byName[c.name]
		if !ok || in.Kind != c.name || in.Enabled || in.Skipped == "not built yet" || in.Skipped != "disabled" ||
			!in.BuiltIn || in.Location != c.location || in.EverySeconds != 21600 {
			t.Errorf("%s = %+v, want listed, built, off and every 6 hours", c.name, in)
		}
		if k, ok := sourceKinds[c.name]; !ok || !k.Public {
			t.Errorf("%s registered %v, public %v", c.name, ok, k.Public)
		}
		if _, err := e.s.Run(ctx, c.name, "", RunOptions{}); !errors.Is(err, core.ErrInvalid) ||
			err.Error() != "catalog source "+c.name+" is disabled" {
			t.Errorf("a run of %s while off: %v", c.name, err)
		}
	}
	if m := byName["modelsdev"]; !m.Enabled {
		t.Errorf("modelsdev = %+v, want on", m)
	}
	if n := e.count(t, "catalog_runs", ""); n != 0 {
		t.Errorf("%d runs, want none while the gateways are off", n)
	}
}

func TestGatewaySourcesAttachOnly(t *testing.T) {
	withSteps(t) // guards and after-run steps are other tasks' behavior; this test is the attach-only write
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	seed := `version: 1
models:
  - id: acme/swift-2
    offers:
      - provider: openrouter
        id: acme/swift-2
        price: {input: 1, output: 4}
      - provider: vercel
        id: acme/swift-2
        price: {input: 1, output: 4}
`
	if err := os.WriteFile(filepath.Join(e.dir, "demo.yaml"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	if rr, err := e.s.Run(ctx, "demo", "", RunOptions{}); err != nil || rr.Run.Status != "ok" {
		t.Fatalf("seed run: %+v %v", rr.Run, err)
	}
	stored := func(provider string) core.Offer {
		t.Helper()
		offers, err := e.st.OffersFor(ctx, provider, "")
		if err != nil || len(offers) != 1 {
			t.Fatalf("%s offers %+v %v, want one", provider, offers, err)
		}
		return offers[0]
	}
	for _, p := range []string{"openrouter", "vercel"} {
		if o := stored(p); o.RetiresAt != "" || o.DeprecatedAt != "" || o.LinkedBy != "file" || o.Price.Input != 1 || o.Price.Output != 4 {
			t.Fatalf("seeded %s offer %+v", p, o)
		}
	}
	models, offers := e.count(t, "catalog_models", ""), e.count(t, "catalog_offers", "")

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write(demoFile(t, strings.TrimPrefix(r.URL.Path, "/")+"-sample.json"))
	}))
	t.Cleanup(srv.Close)
	for _, c := range []struct {
		kind            string
		offers, missing int
	}{{"openrouter", 5, 4}, {"vercel", 2, 1}} {
		e.put(t, "demo", c.kind, `{"kind": "`+c.kind+`", "enabled": true, "location": "`+srv.URL+`/`+c.kind+`"}`)
		before := hits.Load()
		rr, err := e.s.Run(ctx, c.kind, "", RunOptions{})
		if err != nil || rr.Run.Status != "ok" || hits.Load() != before+1 {
			t.Fatalf("%s run: %+v %v after %d requests", c.kind, rr.Run, err, hits.Load()-before)
		}
		if n := rr.Run.Counts; n["offers"] != c.offers || n["unattached"] != c.missing || n["offers_created"] != 0 ||
			n["models_created"] != 0 || n["offers_changed"] != 1 || n["models"] != 0 {
			t.Errorf("%s counts %v, want %d offers, %d unattached, 1 changed and nothing created", c.kind, n, c.offers, c.missing)
		}
	}
	if m, o := e.count(t, "catalog_models", ""), e.count(t, "catalog_offers", ""); m != models || o != offers {
		t.Errorf("%d identities and %d offers after, %d and %d before: want the same", m, o, models, offers)
	}
	if n := e.count(t, "catalog_offers", "provider_model <> 'acme/swift-2' OR linked_by IN ('openrouter', 'vercel')"); n != 0 {
		t.Errorf("%d offers created or linked by a gateway, want 0", n)
	}
	if o := stored("openrouter"); o.RetiresAt != "2027-03-31" || o.DeprecatedAt != "" {
		t.Errorf("openrouter/acme/swift-2 = %+v, want retires 2027-03-31 filled", o)
	}
	if o := stored("vercel"); o.DeprecatedAt != "2027-01-01" || o.RetiresAt != "" {
		t.Errorf("vercel/acme/swift-2 = %+v, want deprecated 2027-01-01 filled", o)
	}
	for _, p := range []string{"openrouter", "vercel"} {
		if o := stored(p); o.ModelID != "acme/swift-2" || o.LinkedBy != "file" || o.Price.Input != 1 || o.Price.Output != 4 ||
			o.Price.CacheRead != 0 {
			t.Errorf("%s/acme/swift-2 = %+v, want its link and its price 1 / 4 kept", p, o)
		}
	}
}
