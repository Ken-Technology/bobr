// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestCatalogReviewCommands(t *testing.T) {
	prepare := func(args ...string) Request {
		t.Helper()
		c, rest, ok := Find(args)
		if !ok {
			t.Fatalf("no command for %q", args)
		}
		v := Values{}
		for i := 0; i < len(rest); i++ {
			switch rest[i] {
			case "--status", "--kind", "--identity", "--reason":
				v[strings.TrimPrefix(rest[i], "--")] = rest[i+1]
				i++
			case "--undo":
				v["undo"] = true
			default:
				v["id"] = rest[i]
			}
		}
		req, err := c.Prepare(v)
		if err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		return req
	}
	body := func(req Request) string {
		if req.Body == nil {
			return ""
		}
		b, _ := json.Marshal(req.Body)
		return string(b)
	}

	req := prepare("catalog", "review", "list")
	if req.Method != "GET" || req.Path != "/admin/v1/catalog/review" || req.Query.Encode() != "status=open" || req.Body != nil {
		t.Errorf("list: %+v", req)
	}
	req = prepare("catalog", "review", "list", "--status", "all", "--kind", "guard")
	if req.Query.Encode() != "kind=guard&status=all" {
		t.Errorf("list --status all --kind guard: %s", req.Query.Encode())
	}

	req = prepare("catalog", "review", "accept", "12")
	if req.Method != "POST" || req.Path != "/admin/v1/catalog/review/12/accept" || req.Body != nil || len(req.Query) != 0 ||
		req.Header[core.HeaderReason] != "" {
		t.Errorf("accept with no identity: %+v", req)
	}
	req = prepare("catalog", "review", "accept", "12", "--identity", "acme/swift-2", "--reason", "Swift-2 is swift-2")
	if body(req) != `{"identity":"acme/swift-2"}` || req.Header[core.HeaderReason] != "Swift-2 is swift-2" {
		t.Errorf("accept --identity: %+v body %s", req, body(req))
	}

	req = prepare("catalog", "review", "reject", "12")
	if req.Method != "POST" || req.Path != "/admin/v1/catalog/review/12/reject" || req.Body != nil || len(req.Query) != 0 ||
		req.Header[core.HeaderReason] != "" {
		t.Errorf("reject: %+v", req)
	}
	req = prepare("catalog", "review", "reject", "12", "--undo", "--reason", "t")
	if req.Query.Encode() != "undo=true" || req.Body != nil || req.Header[core.HeaderReason] != "t" {
		t.Errorf("reject --undo: %+v", req)
	}
}

func TestCatalogReviewPrint(t *testing.T) {
	render := func(f func(w *bytes.Buffer) error) string {
		t.Helper()
		var b bytes.Buffer
		if err := f(&b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	list := `{"items": [
		{"id": 12, "project": "demo", "kind": "unmatched", "subject": "fake-a/Swift-2", "status": "open",
		 "details": {"vendor": "fake-a", "id": "Swift-2", "reason": "no rule matched", "suggestions": ["acme/swift-2"]}},
		{"id": 11, "project": "demo", "kind": "unmatched", "subject": "fake-a/swift-latest", "status": "open",
		 "details": {"vendor": "fake-a", "id": "swift-latest", "reason": "moving alias"}},
		{"id": 10, "project": "", "kind": "guard", "subject": "demo:source:demo", "status": "open",
		 "details": {"run_id": 7, "source": "demo", "guard": "price", "text": "a price fell by 90%"}}]}`
	got := render(func(w *bytes.Buffer) error { return printReviewList(w, []byte(list)) })
	for _, want := range []string{
		"12  unmatched  fake-a/Swift-2       open    suggest: acme/swift-2",
		"11  unmatched  fake-a/swift-latest  open    moving alias",
		"10  guard      demo:source:demo     open    a price fell by 90%",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("list printed:\n%s\nwant a line %q", got, want)
		}
	}
	if got := render(func(w *bytes.Buffer) error { return printReviewList(w, []byte(`{"items": []}`)) }); got != "no review items\n" {
		t.Errorf("an empty list printed %q", got)
	}

	accept := `{"item": {"id": 12, "status": "accepted"}, "run": null, "change": {"id": 30, "kind": "vendor", "name": "fake-a",
		"before": {"adapter": "openai", "catalog": {"provider": "demo-a"}},
		"after": {"adapter": "openai", "catalog": {"provider": "demo-a", "map": {"Swift-2": "acme/swift-2"}}}}}`
	if got := render(func(w *bytes.Buffer) error { return printReviewAccept(w, Values{}, []byte(accept)) }); got != "accepted review item 12\nvendor fake-a now maps Swift-2 to acme/swift-2\n" {
		t.Errorf("accept of an unmatched id printed %q", got)
	}
	guard := `{"item": {"id": 10, "status": "accepted"}, "change": null, "run": {"id": 9, "source": "demo", "status": "ok"}}`
	if got := render(func(w *bytes.Buffer) error { return printReviewAccept(w, Values{}, []byte(guard)) }); got != "accepted review item 10\nran demo again: run 9 ok\n" {
		t.Errorf("accept of a guard printed %q", got)
	}
	held := `{"item": {"id": 11, "kind": "guard", "status": "accepted", "details": {"scope": "price", "offer": "demo-a/swift-3"}}, "change": null, "run": null}`
	if got := render(func(w *bytes.Buffer) error { return printReviewAccept(w, Values{}, []byte(held)) }); got != "accepted review item 11\nwrote the held price of offer demo-a/swift-3\n" {
		t.Errorf("held price accept printed %q", got)
	}
	if got := render(func(w *bytes.Buffer) error { return printReviewAccept(w, Values{"dry-run": true}, []byte(held)) }); got !=
		"dry run: review item 11 would be accepted; nothing was written\nwould write the held price of offer demo-a/swift-3\n" {
		t.Errorf("held price dry run printed %q", got)
	}
	for status, want := range map[string]string{"rejected": "rejected review item 12\n", "open": "reopened review item 12\n"} {
		body := `{"item": {"id": 12, "status": "` + status + `"}, "change": null, "run": null}`
		if got := render(func(w *bytes.Buffer) error { return printReviewReject(w, Values{}, []byte(body)) }); got != want {
			t.Errorf("reject answering %s printed %q, want %q", status, got, want)
		}
	}

	// A dry run says what would happen and that nothing was written.
	dry := Values{"dry-run": true}
	dryAccept := strings.Replace(accept, `"id": 30`, `"id": 0`, 1)
	if got := render(func(w *bytes.Buffer) error { return printReviewAccept(w, dry, []byte(dryAccept)) }); got !=
		"dry run: review item 12 would be accepted; nothing was written\nvendor fake-a would map Swift-2 to acme/swift-2\n" {
		t.Errorf("dry-run accept of an unmatched id printed %q", got)
	}
	dryGuard := `{"item": {"id": 10, "status": "accepted"}, "change": null, "run": {"id": 9, "source": "demo", "status": "dry_run"}}`
	if got := render(func(w *bytes.Buffer) error { return printReviewAccept(w, dry, []byte(dryGuard)) }); got !=
		"dry run: review item 10 would be accepted; nothing was written\nran demo again as a dry run: run 9 dry_run\n" {
		t.Errorf("dry-run accept of a guard printed %q", got)
	}
	for status, want := range map[string]string{"rejected": "dry run: review item 12 would be rejected; nothing was written\n",
		"open": "dry run: review item 12 would be reopened; nothing was written\n"} {
		body := `{"item": {"id": 12, "status": "` + status + `"}, "change": null, "run": null}`
		if got := render(func(w *bytes.Buffer) error { return printReviewReject(w, dry, []byte(body)) }); got != want {
			t.Errorf("dry-run reject answering %s printed %q, want %q", status, got, want)
		}
	}
}

// The accept command's summary, which the CLI help, the MCP tool and the CLI reference show, names each thing an
// accept does, a held price's write too.
func TestCatalogReviewAcceptSummary(t *testing.T) {
	found := false
	for _, c := range All() {
		if strings.Join(c.Path, " ") != "catalog review accept" {
			continue
		}
		found = true
		if want := "map an unmatched id to an identity, write a held price, or run a guarded source again"; !strings.Contains(c.Summary, want) {
			t.Errorf("summary %q, want it to say %q", c.Summary, want)
		}
	}
	if !found {
		t.Fatal("no command catalog review accept")
	}
}
