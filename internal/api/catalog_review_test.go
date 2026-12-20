// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// reviewItems is the answer of the review list.
type reviewItems struct {
	Items []core.ReviewItem `json:"items"`
}

// reviewAnswer is the answer of an accept or a reject.
type reviewAnswer struct {
	Item   core.ReviewItem  `json:"item"`
	Change *core.Change     `json:"change"`
	Run    *core.CatalogRun `json:"run"`
}

// reviewList reads GET /admin/v1/catalog/review with query, as key ("" for demo's admin key).
func reviewList(t *testing.T, srv *catalogServer, query, key string) []core.ReviewItem {
	t.Helper()
	header := []string{}
	if key != "" {
		header = append(header, "Authorization", "Bearer "+key)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/catalog/review"+query, "", header...)
	var out reviewItems
	if err := json.Unmarshal(body, &out); err != nil || resp.StatusCode != http.StatusOK || out.Items == nil {
		t.Fatalf("review list%s: %d %s", query, resp.StatusCode, body)
	}
	return out.Items
}

// bySubject is the item with that subject, or fails.
func bySubject(t *testing.T, items []core.ReviewItem, subject string) core.ReviewItem {
	t.Helper()
	i := slices.IndexFunc(items, func(it core.ReviewItem) bool { return it.Subject == subject })
	if i < 0 {
		t.Fatalf("no review item %s among %+v", subject, items)
	}
	return items[i]
}

// details decodes an item's details.
func details(t *testing.T, it core.ReviewItem) map[string]any {
	t.Helper()
	var d map[string]any
	if err := json.Unmarshal(it.Details, &d); err != nil {
		t.Fatalf("details of %s: %v: %s", it.Subject, err, it.Details)
	}
	return d
}

// reviewPost posts to an item's accept or reject route with a reason.
func reviewPost(t *testing.T, srv *catalogServer, id int64, action, query, body string, header ...string) (*http.Response, []byte) {
	t.Helper()
	path := fmt.Sprintf("/admin/v1/catalog/review/%d/%s%s", id, action, query)
	return srv.Do(t, "POST", path, body, append([]string{core.HeaderReason, "test"}, header...)...)
}

// mustReview posts like reviewPost and decodes a 200 answer.
func mustReview(t *testing.T, srv *catalogServer, id int64, action, query, body string, header ...string) reviewAnswer {
	t.Helper()
	resp, raw := reviewPost(t, srv, id, action, query, body, header...)
	return decodeReview(t, resp, raw)
}

func decodeReview(t *testing.T, resp *http.Response, body []byte) reviewAnswer {
	t.Helper()
	var out reviewAnswer
	if err := json.Unmarshal(body, &out); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	return out
}

// reviewNotices counts project's review.opened notices.
func reviewNotices(t *testing.T, srv *catalogServer, project string) []core.Notice {
	t.Helper()
	n, err := srv.Store.ListNotices(context.Background(), core.NoticeQuery{Project: project, Type: "review.opened"})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// step3 is acceptance step 3: fake-a, bound to demo-a, lists two exact ids and three near ones, then a vendors
// sync. It returns the open items.
func step3(t *testing.T) (*catalogServer, *fakevendor.Vendor, []core.ReviewItem) {
	t.Helper()
	srv, v := vendorSlice(t)
	setList(v, "swift-1", "swift-2", "Swift-2", "swift-2-0611", "swift-latest")
	srv.syncCLI(t, "vendors")
	var out reviewItems
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "catalog", "review", "list", "--json")), &out); err != nil {
		t.Fatal(err)
	}
	return srv, v, out.Items
}

// Acceptance step 3: a near id is never linked; the suggester names what a person may mean.
func TestReviewStep3NeverANearMatch(t *testing.T) {
	srv, _, items := step3(t)
	if len(items) != 3 {
		t.Fatalf("open items %+v, want three", items)
	}
	for _, it := range items {
		if it.Kind != "unmatched" || it.Status != "open" || it.Project != "demo" {
			t.Errorf("item %+v, want an open unmatched item of demo", it)
		}
	}
	alias := details(t, bySubject(t, items, "fake-a/swift-latest"))
	if alias["reason"] != "moving alias" || alias["suggestions"] != nil {
		t.Errorf("swift-latest: %v, want moving alias and no suggestions", alias)
	}
	for _, subject := range []string{"fake-a/Swift-2", "fake-a/swift-2-0611"} {
		d := details(t, bySubject(t, items, subject))
		if s, _ := d["suggestions"].([]any); d["reason"] != "no rule matched" || len(s) != 1 || s[0] != "acme/swift-2" {
			t.Errorf("%s: %v, want the suggestion acme/swift-2", subject, d)
		}
	}
	if d := srv.show(t, "acme/swift-2"); len(d.Offers) != 2 {
		t.Fatalf("acme/swift-2 has %d offers, want 2", len(d.Offers))
	}
	var stored []byte
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT details::text FROM review_items WHERE subject = 'fake-a/Swift-2'`).
		Scan(&stored); err != nil || strings.Contains(string(stored), "suggestions") {
		t.Errorf("stored details %s %v: suggestions are never stored", stored, err)
	}

	notices := reviewNotices(t, srv, "demo")
	if len(notices) != 1 {
		t.Fatalf("review.opened notices %+v, want one", notices)
	}
	var data map[string]any
	if err := json.Unmarshal(notices[0].Data, &data); err != nil || data["opened"] != 3.0 || data["source"] != "vendors" {
		t.Fatalf("notice data %s", notices[0].Data)
	}
	if !strings.HasSuffix(notices[0].Text, "opened 3 review items: 3 unmatched.\nSee them: bobr catalog review list") {
		t.Errorf("notice text %q", notices[0].Text)
	}
	srv.clock.Add(time.Minute)
	srv.syncCLI(t, "vendors")
	if n := reviewNotices(t, srv, "demo"); len(n) != 1 {
		t.Fatalf("a second identical sync: %d review.opened notices, want still one", len(n))
	}

	out := srv.MustCLI(t, "catalog", "review", "list")
	for _, want := range []string{"unmatched  fake-a/Swift-2", "suggest: acme/swift-2", "fake-a/swift-latest", "moving alias"} {
		if !strings.Contains(out, want) {
			t.Errorf("catalog review list printed:\n%s\nwant %q in it", out, want)
		}
	}
}

// The list says each item in the inbox's sentence, and of an unmatched id whether a route of the project sends it.
func TestReviewListSaysEachItem(t *testing.T) {
	srv, _, _ := step3(t)
	put(t, srv.Server, "model", "near-2", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"Swift-2"}]}]}`)
	if _, _, err := srv.Store.AddReview(context.Background(), core.ReviewItem{Project: "demo", Kind: "hold", Subject: "family:swift",
		OpenedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	routed := func(b *bool) string {
		if b == nil {
			return "unset"
		}
		return strconv.FormatBool(*b)
	}
	items := reviewList(t, srv, "?status=open", "")
	for _, c := range []struct{ subject, sentence, routed string }{
		{"fake-a/Swift-2", "fake-a lists Swift-2, and no catalog model matches it.", "true"},
		{"fake-a/swift-2-0611", "fake-a lists swift-2-0611, and no catalog model matches it.", "false"},
		{"family:swift", "The catalog review queue has a hold item about family:swift.", "unset"},
	} {
		it := bySubject(t, items, c.subject)
		if it.Sentence != c.sentence || routed(it.Routed) != c.routed {
			t.Errorf("%s: %q routed %s, want %q routed %s", c.subject, it.Sentence, routed(it.Routed), c.sentence, c.routed)
		}
	}
}

// A price guard's sentence says dollars, and the inbox says the same sentence, but the stored text does not change:
// the list's details and the CLI's table still read the guard's own words.
func TestReviewListKeepsTheGuardText(t *testing.T) {
	srv, _ := vendorSlice(t)
	text := "offer fake-a/swift-3 price.input would change from 3 to 3000: more than 3x"
	raw, _ := json.Marshal(map[string]any{"run_id": 7, "source": "demo", "guard": "price", "text": text})
	if _, _, err := srv.Store.AddReview(context.Background(), core.ReviewItem{Project: "demo", Kind: "guard",
		Subject: "demo:offer:fake-a/swift-3 price.input", Details: raw, OpenedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	it := bySubject(t, reviewList(t, srv, "?status=open", ""), "demo:offer:fake-a/swift-3 price.input")
	want := "The catalog source demo needs a check: offer fake-a/swift-3 input price would change from $3.00 to $3,000.00: more than 3x."
	if it.Sentence != want || it.Routed != nil {
		t.Errorf("list: %q routed %v, want %q and no routed", it.Sentence, it.Routed, want)
	}
	if got := details(t, it)["text"]; got != text {
		t.Errorf("details text %q, want %q", got, text)
	}
	if out := srv.MustCLI(t, "catalog", "review", "list"); !strings.Contains(out, text) || strings.Contains(out, "$") {
		t.Errorf("the CLI's table changed:\n%s", out)
	}
	p := inboxList(t, srv.Server, "?kind=catalog_review")
	if i := slices.IndexFunc(p.Items, func(x core.InboxItem) bool { return x.ID == fmt.Sprintf("catalog_review:%d", it.ID) }); i < 0 ||
		p.Items[i].Title != want {
		t.Errorf("the inbox does not say %q: %+v", want, p.Items)
	}
}

// The list takes source: only that source's guard items, whatever kind is asked for.
func TestReviewListBySource(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	ctx := context.Background()
	for _, it := range []core.ReviewItem{
		{Kind: "guard", Subject: "demo:size", Details: json.RawMessage(`{"run_id": 1, "source": "demo", "guard": "shrink", "text": "the batch is empty: it has no models and no offers"}`)},
		{Kind: "guard", Subject: "mirror:size", Details: json.RawMessage(`{"run_id": 2, "source": "mirror", "guard": "shrink", "text": "the batch is empty: it has no models and no offers"}`)},
		{Project: "demo", Kind: "hold", Subject: "family:swift", Details: json.RawMessage(`{"source": "demo"}`)},
	} {
		it.OpenedAt = time.Now()
		if _, _, err := srv.Store.AddReview(ctx, it); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{"?source=demo", "?status=open&kind=guard&source=demo"} {
		if got := reviewList(t, srv, q, ""); len(got) != 1 || got[0].Subject != "demo:size" {
			t.Errorf("%s: %+v, want demo:size alone", q, got)
		}
	}
	if got := reviewList(t, srv, "?kind=hold&source=demo", ""); len(got) != 0 {
		t.Errorf("a hold item has no source: %+v", got)
	}
}

// With source the list has no cap: every guard item of that source, past the 500 a list without it reads, and none
// of the unmatched ids or other sources' items around them.
func TestReviewListBySourceListsEveryOne(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	ctx := context.Background()
	add := func(it core.ReviewItem) {
		t.Helper()
		it.OpenedAt = time.Now()
		if _, _, err := srv.Store.AddReview(ctx, it); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 501 {
		add(core.ReviewItem{Kind: "guard", Subject: fmt.Sprintf("demo:offer:demo-a/m-%d price.input", i),
			Details: json.RawMessage(`{"run_id": 1, "source": "demo", "guard": "price", "text": "a price moved more than 3x"}`)})
		if i%100 == 0 {
			add(core.ReviewItem{Project: "demo", Kind: "unmatched", Subject: fmt.Sprintf("fake-a/odd-%d", i),
				Details: json.RawMessage(`{"vendor": "fake-a", "id": "odd", "source": "demo"}`)})
			add(core.ReviewItem{Kind: "guard", Subject: fmt.Sprintf("mirror:offer:demo-a/m-%d price.input", i),
				Details: json.RawMessage(`{"run_id": 2, "source": "mirror", "guard": "price", "text": "a price moved more than 3x"}`)})
		}
	}
	for _, q := range []string{"?source=demo", "?status=open&source=demo"} {
		got := reviewList(t, srv, q, "")
		if len(got) != 501 || slices.ContainsFunc(got, func(it core.ReviewItem) bool { return it.Kind != "guard" || !strings.HasPrefix(it.Subject, "demo:") }) {
			t.Errorf("%s: %d items, want demo's 501 guard items alone", q, len(got))
		}
	}
}

func TestReviewAcceptUnmatchedWritesTheMap(t *testing.T) {
	srv, _, items := step3(t)
	it := bySubject(t, items, "fake-a/Swift-2")
	audit := func() []core.Change {
		var out struct {
			Changes []core.Change `json:"changes"`
		}
		if err := json.Unmarshal([]byte(srv.MustCLI(t, "audit", "list", "--kind", "vendor", "--name", "fake-a", "--json")), &out); err != nil {
			t.Fatal(err)
		}
		return out.Changes
	}
	before := len(audit())

	resp, body := reviewPost(t, srv, it.ID, "accept", "", `{"identity": "acme/swift-2"}`, core.HeaderReason, "Swift-2 is swift-2")
	got := decodeReview(t, resp, body)
	if got.Item.ID != it.ID || got.Item.Status != "accepted" || got.Item.ResolvedBy != "admin" || got.Item.Reason != "Swift-2 is swift-2" ||
		got.Item.ResolvedAt.IsZero() || got.Change == nil || got.Change.ID == 0 || got.Change.Name != "fake-a" || got.Run != nil {
		t.Fatalf("accept: %s", body)
	}

	var obj core.Object
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "vendor", "fake-a", "--json")), &obj); err != nil {
		t.Fatal(err)
	}
	var spec core.VendorSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		t.Fatal(err)
	}
	if spec.Catalog == nil || spec.Catalog.Provider != "demo-a" || len(spec.Catalog.Map) != 1 || spec.Catalog.Map["Swift-2"] != "acme/swift-2" {
		t.Fatalf("fake-a catalog %+v", spec.Catalog)
	}
	changes := audit()
	if len(changes) != before+1 || changes[0].Reason != "Swift-2 is swift-2" || changes[0].Actor != "admin" {
		t.Fatalf("audit: %d changes (was %d), newest %+v", len(changes), before, changes[0])
	}

	srv.clock.Add(time.Minute)
	srv.syncCLI(t, "vendors")
	listings := srv.listings(t, "--vendor", "fake-a")
	i := slices.IndexFunc(listings, func(l core.Listing) bool { return l.VendorModel == "Swift-2" })
	if i < 0 || listings[i].ModelID != "acme/swift-2" || listings[i].MatchedBy != "person" {
		t.Fatalf("listings %+v, want Swift-2 on acme/swift-2 by person", listings)
	}
	if d := srv.show(t, "acme/swift-2"); len(d.Offers) != 2 {
		t.Fatalf("acme/swift-2 has %d offers, want still 2", len(d.Offers))
	}
}

func TestReviewAcceptDryRunWritesNothing(t *testing.T) {
	srv, _, items := step3(t)
	it := bySubject(t, items, "fake-a/Swift-2")
	version := func() int64 {
		var obj core.Object
		if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "vendor", "fake-a", "--json")), &obj); err != nil {
			t.Fatal(err)
		}
		return obj.Version
	}
	v := version()
	resp, body := reviewPost(t, srv, it.ID, "accept", "?dry_run=true", `{"identity": "acme/swift-2"}`)
	got := decodeReview(t, resp, body)
	if got.Item.Status != "accepted" || got.Change == nil || got.Change.ID != 0 {
		t.Fatalf("dry run: %s", body)
	}
	if after := bySubject(t, reviewList(t, srv, "?status=open", ""), "fake-a/Swift-2"); after.Status != "open" {
		t.Fatalf("after a dry run the item is %s", after.Status)
	}
	if after := version(); after != v {
		t.Fatalf("vendor version %d, was %d", after, v)
	}
}

func TestReviewAcceptRefusals(t *testing.T) {
	srv, _, items := step3(t)
	ctx := context.Background()
	near := bySubject(t, items, "fake-a/Swift-2")
	alias := bySubject(t, items, "fake-a/swift-latest")
	hold, _, err := srv.Store.AddReview(ctx, core.ReviewItem{Project: "demo", Kind: "hold", Subject: "family:swift", OpenedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := srv.Store.AddReview(ctx, core.ReviewItem{Project: "other", Kind: "unmatched", Subject: "fake-a/x", OpenedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	gone, _, err := srv.Store.AddReview(ctx, core.ReviewItem{Project: "demo", Kind: "unmatched", Subject: "fake-z/swift-2",
		Details: json.RawMessage(`{"vendor":"fake-z","id":"swift-2","reason":"no rule matched"}`), OpenedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		id         int64
		body, want string
	}{
		{near.ID, "", "identity is required to accept an unmatched id"},
		{near.ID, `{}`, "identity is required to accept an unmatched id"},
		{near.ID, `{"identity": "swift"}`, "identity must be <lab>/<model>"},
		{near.ID, `{"identity": "acme/swift-9"}`, "identity acme/swift-9 is not in the catalog"},
		{alias.ID, `{"identity": "acme/swift-2"}`,
			"fake-a/swift-latest is a moving alias: its target changes without notice, so it cannot be mapped; reject it instead"},
		{hold.ID, `{"identity": "acme/swift-2"}`, "identity is only taken when accepting an unmatched id"},
	} {
		resp, body := reviewPost(t, srv, c.id, "accept", "", c.body)
		wantError(t, resp, body, http.StatusBadRequest, "invalid", c.want)
	}
	resp, body := reviewPost(t, srv, near.ID, "accept", "", `{"identity": "acme/swift-2", "colour": 1}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	resp, body = reviewPost(t, srv, near.ID, "accept", "", `{"identity": "acme/swift-2"}`, core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)

	resp, body = reviewPost(t, srv, gone.ID, "accept", "", `{"identity": "acme/swift-2"}`)
	wantError(t, resp, body, http.StatusConflict, "conflict", "vendor fake-z no longer exists; reject the item instead")

	mustReview(t, srv, near.ID, "accept", "", `{"identity": "acme/swift-2"}`)
	resp, body = reviewPost(t, srv, near.ID, "accept", "", `{"identity": "acme/swift-2"}`)
	wantError(t, resp, body, http.StatusConflict, "conflict", fmt.Sprintf("review item %d is already accepted", near.ID))

	resp, body = reviewPost(t, srv, other.ID, "accept", "", `{"identity": "acme/swift-2"}`)
	wantError(t, resp, body, http.StatusNotFound, "not_found", fmt.Sprintf("review item %d does not exist", other.ID))
	for _, id := range []string{"abc", "0", "-3"} {
		resp, body = srv.Do(t, "POST", "/admin/v1/catalog/review/"+id+"/accept", "", core.HeaderReason, "r")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "review item id must be a positive whole number")
	}

	// Any other kind is only closed.
	got := mustReview(t, srv, hold.ID, "accept", "", "")
	if got.Item.Status != "accepted" || got.Change != nil || got.Run != nil {
		t.Fatalf("accepting a hold: %+v", got)
	}
}

// Acceptance step 16: a change key cannot accept, and can reject.
func TestReviewAcceptNeedsAdmin(t *testing.T) {
	srv, _, items := step3(t)
	it := bySubject(t, items, "fake-a/Swift-2")
	change := registryChangeKey(t, srv.Server)
	resp, body := reviewPost(t, srv, it.ID, "accept", "", `{"identity": "acme/swift-2"}`, rolesAs(change)...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "needs the admin role; the caller has change")

	admin := srv.Env["BOBR_KEY"]
	srv.Env["BOBR_KEY"] = change
	_, stderr, code := srv.CLI(t, "catalog", "review", "accept", strconv.FormatInt(it.ID, 10), "--identity", "acme/swift-2")
	srv.Env["BOBR_KEY"] = admin
	if code == 0 || !strings.Contains(stderr, "needs the admin role; the caller has change") {
		t.Fatalf("bobr catalog review accept with a change key: exit %d, %q", code, stderr)
	}
	if after := bySubject(t, reviewList(t, srv, "?status=open", ""), "fake-a/Swift-2"); after.Status != "open" {
		t.Fatalf("the item is %s", after.Status)
	}
	got := mustReview(t, srv, it.ID, "reject", "", "", rolesAs(change)...)
	if got.Item.Status != "rejected" || got.Item.ResolvedBy != "agent-1" {
		t.Fatalf("reject with a change key: %+v", got.Item)
	}
}

// A server-wide item needs the admin role in the catalog admin project (acceptance step 12).
func TestReviewServerItemNeedsAdminProject(t *testing.T) {
	srv := startCatalog(t, config.Config{}, func(p *api.Parts) { p.BootstrapToken = "tok" })
	resp, body := srv.Do(t, "POST", "/admin/v1/projects", `{"name":"other"}`, "Authorization", "Bearer tok")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("project other: %d %s", resp.StatusCode, body)
	}
	otherKey, _ := decode(t, body)["key"].(string)
	guard, _, err := srv.Store.AddReview(context.Background(), core.ReviewItem{Kind: "guard", Subject: "demo:source:demo",
		Details: json.RawMessage(`{"run_id": 1, "source": "demo", "guard": "price", "text": "..."}`), OpenedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if got := reviewList(t, srv, "", otherKey); len(got) != 1 || got[0].ID != guard.ID || got[0].Project != "" {
		t.Fatalf("other's list %+v, want the server's guard", got)
	}
	resp, body = reviewPost(t, srv, guard.ID, "accept", "", "", "Authorization", "Bearer "+otherKey)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "accepting a guard needs the admin role in project demo")
	resp, body = reviewPost(t, srv, guard.ID, "reject", "", "", "Authorization", "Bearer "+otherKey)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "rejecting a guard needs the admin role in project demo")

	change := registryChangeKey(t, srv.Server)
	admin := srv.Env["BOBR_KEY"]
	srv.Env["BOBR_KEY"] = change
	_, stderr, code := srv.CLI(t, "catalog", "review", "accept", strconv.FormatInt(guard.ID, 10))
	srv.Env["BOBR_KEY"] = admin
	if code == 0 || !strings.Contains(stderr, "needs the admin role; the caller has change") {
		t.Fatalf("step 12: accept a guard with a change key: exit %d, %q", code, stderr)
	}
	resp, body = reviewPost(t, srv, guard.ID, "reject", "", "", rolesAs(change)...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "rejecting a guard needs the admin role in project demo")
	if got := reviewList(t, srv, "?status=open", ""); len(got) != 1 || got[0].Status != "open" {
		t.Fatalf("the guard is no longer open: %+v", got)
	}
}

func TestReviewAcceptGuardRerunsTheSource(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	srv.demoSource(t)
	ctx := context.Background()
	var guards []core.ReviewItem
	for _, subject := range []string{"demo:offer:demo-a/swift-2", "demo:source:demo"} {
		it, _, err := srv.Store.AddReview(ctx, core.ReviewItem{Kind: "guard", Subject: subject,
			Details: json.RawMessage(`{"run_id": 1, "source": "demo", "guard": "price", "text": "..."}`), OpenedAt: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		guards = append(guards, it)
	}
	// The guarded data: the next version of the file.
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "catalog", "demo-v2.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srv.dir, "demo.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	got := mustReview(t, srv, guards[0].ID, "accept", "?dry_run=true", "")
	if got.Run == nil || got.Run.Status != "dry_run" || got.Run.Source != "demo" || got.Change != nil {
		t.Fatalf("dry run: %+v", got)
	}
	if open := reviewList(t, srv, "?status=open&kind=guard", ""); len(open) != 2 {
		t.Fatalf("after a dry run %d guards are open, want 2", len(open))
	}

	out := srv.MustCLI(t, "catalog", "review", "accept", strconv.FormatInt(guards[0].ID, 10), "--reason", "the new prices are right")
	if !strings.Contains(out, fmt.Sprintf("accepted review item %d", guards[0].ID)) || !strings.Contains(out, "ran demo again: run ") ||
		!strings.Contains(out, " ok") {
		t.Fatalf("accept printed %q", out)
	}
	for _, g := range guards {
		it := bySubject(t, reviewList(t, srv, "?kind=guard", ""), g.Subject)
		if it.Status != "accepted" || it.Reason != "the new prices are right" {
			t.Errorf("guard %s: %+v, want accepted", g.Subject, it)
		}
	}
	runs, err := srv.Store.ListRuns(ctx, "demo", "demo", 0, 1)
	if err != nil || len(runs) != 1 || runs[0].Status != "ok" {
		t.Fatalf("the newest demo run %+v %v, want ok", runs, err)
	}
}

func TestReviewRejectAndList(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	it, _, err := srv.Store.AddReview(context.Background(), core.ReviewItem{Project: "demo", Kind: "hold", Subject: "family:swift",
		OpenedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	resp, body := reviewPost(t, srv, it.ID, "reject", "", `{"x": 1}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "reject takes no body")
	resp, body = reviewPost(t, srv, it.ID, "reject", "?undo=maybe", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "undo must be true or false")

	resp, body = reviewPost(t, srv, it.ID, "reject", "", "", core.HeaderReason, "not this family")
	got := decodeReview(t, resp, body)
	if got.Item.Status != "rejected" || got.Item.Reason != "not this family" || got.Item.ResolvedBy != "admin" || got.Change != nil || got.Run != nil {
		t.Fatalf("reject: %+v", got)
	}
	if !strings.Contains(string(body), `"change":null,"run":null`) {
		t.Errorf("reject answered %s, want change and run null", body)
	}
	for query, want := range map[string]bool{"": true, "?status=all": true, "?status=open": false, "?status=rejected": true, "?kind=hold": true, "?kind=guard": false} {
		items := reviewList(t, srv, query, "")
		if has := slices.ContainsFunc(items, func(x core.ReviewItem) bool { return x.ID == it.ID }); has != want {
			t.Errorf("list%s holds the item: %v, want %v", query, has, want)
		}
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/catalog/review?status=x", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "status must be open, accepted, rejected, closed or all")
	resp, body = srv.Do(t, "GET", "/admin/v1/catalog/review?kind=x", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	resp, body = reviewPost(t, srv, it.ID, "reject", "", "")
	wantError(t, resp, body, http.StatusConflict, "conflict", fmt.Sprintf("review item %d is already rejected", it.ID))
}

func TestReviewRejectedUnmatchedStays(t *testing.T) {
	srv, _, items := step3(t)
	alias := bySubject(t, items, "fake-a/swift-latest")
	out := srv.MustCLI(t, "catalog", "review", "reject", strconv.FormatInt(alias.ID, 10), "--reason", "a moving alias")
	if strings.TrimSpace(out) != fmt.Sprintf("rejected review item %d", alias.ID) {
		t.Fatalf("reject printed %q", out)
	}
	srv.clock.Add(time.Minute)
	srv.syncCLI(t, "vendors")

	if it := bySubject(t, reviewList(t, srv, "", ""), "fake-a/swift-latest"); it.ID != alias.ID || it.Status != "rejected" || it.Reason != "a moving alias" {
		t.Fatalf("after another sync: %+v", it)
	}
	if slices.ContainsFunc(reviewList(t, srv, "?status=open", ""), func(it core.ReviewItem) bool { return it.Subject == "fake-a/swift-latest" }) {
		t.Fatal("swift-latest is open again")
	}
	var n int
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM review_items WHERE subject = 'fake-a/swift-latest'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d rows for fake-a/swift-latest, want 1 (%v)", n, err)
	}
	if got := reviewNotices(t, srv, "demo"); len(got) != 1 {
		t.Fatalf("%d review.opened notices, want only the first sync's", len(got))
	}
}

func TestReviewUndoReject(t *testing.T) {
	srv, _, items := step3(t)
	alias := bySubject(t, items, "fake-a/swift-latest")
	mustReview(t, srv, alias.ID, "reject", "", "", core.HeaderReason, "a moving alias")
	id := strconv.FormatInt(alias.ID, 10)
	out := srv.MustCLI(t, "catalog", "review", "reject", id, "--undo", "--reason", "t")
	if strings.TrimSpace(out) != "reopened review item "+id {
		t.Fatalf("reject --undo printed %q", out)
	}
	it := bySubject(t, reviewList(t, srv, "?status=open", ""), "fake-a/swift-latest")
	if it.ID != alias.ID || it.Status != "open" || !it.ResolvedAt.IsZero() || it.ResolvedBy != "" || it.Reason != "" {
		t.Fatalf("reopened item %+v", it)
	}
	resp, body := reviewPost(t, srv, alias.ID, "reject", "?undo=true", "")
	wantError(t, resp, body, http.StatusConflict, "conflict", "review item "+id+" is not a rejected unmatched item, so it cannot be reopened")
	_, stderr, code := srv.CLI(t, "catalog", "review", "reject", id, "--undo", "--reason", "t")
	if code == 0 || !strings.Contains(stderr, "is not a rejected unmatched item, so it cannot be reopened") {
		t.Fatalf("a second --undo: exit %d, %q", code, stderr)
	}
}

// A server-wide unmatched item, should one ever exist, is reopened only with the admin role in the catalog admin
// project, as any server-wide item is accepted or rejected.
func TestReviewUndoServerItemNeedsAdminProject(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	ctx := context.Background()
	it, _, err := srv.Store.AddReview(ctx, core.ReviewItem{Kind: "unmatched", Subject: "fake-a/swift-x",
		Details: json.RawMessage(`{"vendor": "fake-a", "id": "swift-x", "reason": "no rule matched"}`), OpenedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Store.ResolveReview(ctx, "", it.ID, "rejected", "admin", "r", time.Now()); err != nil {
		t.Fatal(err)
	}
	change := registryChangeKey(t, srv.Server)
	resp, body := reviewPost(t, srv, it.ID, "reject", "?undo=true", "", "Authorization", "Bearer "+change, core.HeaderOnBehalf, "OPS-1")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "reopening an unmatched needs the admin role in project demo")
	if got := bySubject(t, reviewList(t, srv, "", ""), "fake-a/swift-x"); got.Status != "rejected" {
		t.Fatalf("after a refused reopen the item is %s", got.Status)
	}
	if got := mustReview(t, srv, it.ID, "reject", "?undo=true", ""); got.Item.Status != "open" {
		t.Fatalf("reopen as demo's admin: %+v", got.Item)
	}
}

// A dry-run reopen logs nothing: only a reopen that was written is logged.
func TestReviewUndoDryRunLogsNothing(t *testing.T) {
	log := servertest.CaptureLog(t)
	srv, _, items := step3(t)
	alias := bySubject(t, items, "fake-a/swift-latest")
	mustReview(t, srv, alias.ID, "reject", "", "")
	const line = `"msg":"review item reopened"`
	if got := mustReview(t, srv, alias.ID, "reject", "?undo=true&dry_run=true", ""); got.Item.Status != "open" {
		t.Fatalf("dry-run reopen: %+v", got.Item)
	}
	if strings.Contains(log.String(), line) {
		t.Fatal("a dry-run reopen logged that the item was reopened")
	}
	mustReview(t, srv, alias.ID, "reject", "?undo=true", "")
	if !strings.Contains(log.String(), line) {
		t.Fatal("a reopen logged nothing")
	}
}

// Accepting a guard a real run tripped runs the source again with the guards skipped: the new price is written.
func TestReviewAcceptGuardSkipsTheGuards(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	if res := srv.demoSource(t); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("demo-v1: %+v", res.Runs)
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "catalog", "demo-v1.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	// demo-a/swift-2's input from 2 to 20: more than 3x, so the price guard trips.
	jumped := strings.Replace(string(data), "price: {input: 2, output: 8}", "price: {input: 20, output: 8}", 1)
	if err := os.WriteFile(filepath.Join(srv.dir, "demo.yaml"), []byte(jumped), 0o644); err != nil {
		t.Fatal(err)
	}
	srv.clock.Add(time.Minute)
	if res := srv.syncCLI(t, "demo"); len(res.Runs) != 1 || res.Runs[0].Status != "guarded" {
		t.Fatalf("the jumped price: %+v, want guarded", res.Runs)
	}
	guards := reviewList(t, srv, "?status=open&kind=guard", "")
	price := bySubject(t, guards, "demo:offer:demo-a/swift-2 price.input")

	got := mustReview(t, srv, price.ID, "accept", "", "", core.HeaderReason, "the new price is right")
	if got.Run == nil || got.Run.Status != "ok" {
		t.Fatalf("accept: run %+v, want ok", got.Run)
	}
	d := srv.show(t, "acme/swift-2")
	if i := slices.IndexFunc(d.Offers, func(o core.Offer) bool { return o.Provider == "demo-a" }); i < 0 || d.Offers[i].Price.Input != 20 {
		t.Fatalf("acme/swift-2 offers %+v, want demo-a at input 20", d.Offers)
	}
	if open := reviewList(t, srv, "?status=open&kind=guard", ""); len(open) != 0 {
		t.Errorf("guards still open after the accept: %+v", open)
	}
}

// heldCatalog writes demo.yaml with twelve models acme/swift-h0 to acme/swift-h11, one offer each at demo-a, priced
// input 1, output 4 except swift-h3 at input h3.
func heldCatalog(t *testing.T, srv *catalogServer, h3 float64) {
	t.Helper()
	var b strings.Builder
	b.WriteString("version: 1\nsource_url: https://example.com/acme/catalog\nmodels:\n")
	for i := range 12 {
		input := 1.0
		if i == 3 {
			input = h3
		}
		fmt.Fprintf(&b, "  - id: acme/swift-h%d\n    release_date: \"2026-01-15\"\n    status: ga\n    input_modalities: [text]\n"+
			"    output_modalities: [text]\n    offers:\n      - provider: demo-a\n        id: swift-h%d\n"+
			"        price: {input: %s, output: 4}\n        context_window: 128000\n        max_output: 8192\n", i, i, strconv.FormatFloat(input, 'f', -1, 64))
	}
	if err := os.WriteFile(filepath.Join(srv.dir, "demo.yaml"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// One refused price of twelve holds that price, the run ends ok, and accepting its item writes that price, runs
// nothing and answers run null.
func TestReviewAcceptHeldPrice(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	heldCatalog(t, srv, 1)
	if res := srv.demoSource(t); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("the first run: %+v", res.Runs)
	}
	heldCatalog(t, srv, 10) // from 1 to 10: more than 3x
	srv.clock.Add(time.Minute)
	res := srv.syncCLI(t, "demo")
	if len(res.Runs) != 1 || res.Runs[0].Status != "ok" || res.Runs[0].Counts["prices_held"] != 1 {
		t.Fatalf("the held price: %+v, want ok with 1 price held", res.Runs)
	}
	held := bySubject(t, reviewList(t, srv, "?status=open&kind=guard", ""), "demo:offer:demo-a/swift-h3 price")
	resp, raw := reviewPost(t, srv, held.ID, "accept", "", "", core.HeaderReason, "the new price is right")
	var ans map[string]json.RawMessage
	if err := json.Unmarshal(raw, &ans); err != nil || resp.StatusCode != http.StatusOK || string(ans["run"]) != "null" {
		t.Fatalf("accept: %d %s, want 200 with run null", resp.StatusCode, raw)
	}
	d := srv.show(t, "acme/swift-h3")
	if len(d.Offers) != 1 || d.Offers[0].Price.Input != 10 {
		t.Fatalf("acme/swift-h3 offers %+v, want demo-a at input 10", d.Offers)
	}
	srv.clock.Add(time.Minute)
	if runs := srv.syncCLI(t, "demo").Runs; len(runs) != 1 || runs[0].ID != res.Runs[0].ID+1 {
		t.Errorf("the next run %+v, want the one after the held run: the accept ran nothing", runs)
	}
}
