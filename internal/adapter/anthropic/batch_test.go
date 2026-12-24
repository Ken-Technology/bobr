// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// batchVendor is a fake vendor that wants anthTarget's key.
func batchVendor(t *testing.T) *fakevendor.Vendor {
	t.Helper()
	fv := fakevendor.Start(t)
	fv.Key = "sk-fake-b"
	return fv
}

// chatItems is one chat item per custom id, each saying "row <id>".
func chatItems(ids ...string) []core.BatchItem {
	items := make([]core.BatchItem, len(ids))
	for i, id := range ids {
		req := anthHello()
		req.Messages[0].Content[0].Text = "row " + id
		items[i] = core.BatchItem{CustomID: id, Type: core.TypeChat, Request: req}
	}
	return items
}

// submit submits chatItems(ids...) to fv, which must succeed.
func submit(t *testing.T, fv *fakevendor.Vendor, ids ...string) core.VendorBatchRef {
	t.Helper()
	ref, err := anthropic.NewBatch(http.DefaultClient).Submit(context.Background(), anthTarget(fv), core.VendorBatch{}, "chunk-1", chatItems(ids...))
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	return ref
}

// requestsTo is the requests fv received with method and path.
func requestsTo(fv *fakevendor.Vendor, method, path string) []fakevendor.Request {
	var out []fakevendor.Request
	for _, r := range fv.Requests() {
		if r.Method == method && r.Path == path {
			out = append(out, r)
		}
	}
	return out
}

// kindOf is err's kind; it fails the test unless err is a *core.VendorError.
func kindOf(t *testing.T, err error) core.ErrorKind {
	t.Helper()
	var ve *core.VendorError
	if !errors.As(err, &ve) {
		t.Fatalf("error %v (%T) is not a *core.VendorError", err, err)
	}
	return ve.Kind
}

// jsonEqual reports whether a and b are the same JSON value.
func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatalf("%v: %s", err, a)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return reflect.DeepEqual(x, y)
}

// Submit posts one create to /v1/messages/batches with the live call's headers, each row's params built by
// EncodeRequest, bobr's custom ids and nothing of the chunk's id, and answers the batch id with no files.
func TestBatchSubmitUsesTheCodec(t *testing.T) {
	fv := batchVendor(t)
	tg := anthTarget(fv)
	items := chatItems("r0-1", "r1-1", "r2-1")
	temp := 0.2
	items[0].Request.System = []core.ContentPart{{Type: core.PartText, Text: "Be brief."}}
	items[0].Request.Temperature = &temp
	ref, err := anthropic.NewBatch(http.DefaultClient).Submit(context.Background(), tg, core.VendorBatch{}, "chunk-x9q", items)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ref.ID, "msgbatch_") || len(ref.Files) != 0 {
		t.Fatalf("ref %+v", ref)
	}
	if n := len(fv.Requests()); n != 1 {
		t.Fatalf("%d requests, want the one create", n)
	}
	creates := requestsTo(fv, "POST", "/v1/messages/batches")
	if len(creates) != 1 {
		t.Fatalf("%d creates", len(creates))
	}
	h := creates[0].Header
	if h.Get("anthropic-version") != "2023-06-01" || h.Get("x-api-key") != "sk-fake-b" || h.Get("Content-Type") != "application/json" ||
		h.Get("Accept") != "application/json" {
		t.Fatalf("headers %v", h)
	}
	if strings.Contains(string(creates[0].Body), "chunk-x9q") {
		t.Fatalf("the create holds the chunk id: %s", creates[0].Body)
	}
	var body struct {
		Requests []struct {
			CustomID string          `json:"custom_id"`
			Params   json.RawMessage `json:"params"`
		} `json:"requests"`
	}
	if err := json.Unmarshal(creates[0].Body, &body); err != nil || len(body.Requests) != 3 {
		t.Fatalf("create body %s: %v", creates[0].Body, err)
	}
	for i, r := range body.Requests {
		want, err := anthropic.EncodeRequest(items[i].Request, tg)
		if err != nil {
			t.Fatal(err)
		}
		if r.CustomID != items[i].CustomID || !jsonEqual(t, r.Params, want) {
			t.Errorf("request %d: %s %s, want %s %s", i, r.CustomID, r.Params, items[i].CustomID, want)
		}
	}
	if !strings.Contains(string(body.Requests[0].Params), `"temperature":0.2`) || !strings.Contains(string(body.Requests[0].Params), "Be brief.") {
		t.Fatalf("the first row's params lost its system prompt or temperature: %s", body.Requests[0].Params)
	}
	recs := fv.Batches()
	if len(recs) != 1 || !slices.Equal(recs[0].CustomIDs, []string{"r0-1", "r1-1", "r2-1"}) {
		t.Fatalf("the fake received %+v", recs)
	}
}

// Status maps processing_status and cancel_initiated_at onto bobr's states, and request_counts onto the counts:
// Done is the rows that succeeded, as the scheduler reads it, and Failed the rows that errored, were canceled or
// expired.
func TestBatchStatusMap(t *testing.T) {
	fv := batchVendor(t)
	b, tg, ctx := anthropic.NewBatch(http.DefaultClient), anthTarget(fv), context.Background()
	fv.ScriptBatch(fakevendor.BatchScript{Hang: true, CancelDelayS: 1})
	ref := submit(t, fv, "r0-1", "r1-1", "r2-1")
	st, err := b.Status(ctx, tg, ref)
	if err != nil || st != (core.VendorBatchStatus{State: "running", Total: 3}) {
		t.Fatalf("hang: %+v %v", st, err)
	}
	if err := b.Cancel(ctx, tg, ref); err != nil {
		t.Fatal(err)
	}
	if st, err = b.Status(ctx, tg, ref); err != nil || st != (core.VendorBatchStatus{State: "canceling", Total: 3}) {
		t.Fatalf("after the cancel: %+v %v", st, err)
	}
	time.Sleep(1100 * time.Millisecond)
	if st, err = b.Status(ctx, tg, ref); err != nil || st != (core.VendorBatchStatus{State: "canceled", Total: 3, Done: 0, Failed: 3}) {
		t.Fatalf("a second later: %+v %v", st, err)
	}
	ended := submit(t, fv, "r0-1", "r1-1")
	if st, err = b.Status(ctx, tg, ended); err != nil || st != (core.VendorBatchStatus{State: "ended", Total: 2, Done: 2}) {
		t.Fatalf("a batch that ended: %+v %v", st, err)
	}
	if _, err := b.Status(ctx, tg, core.VendorBatchRef{ID: "msgbatch_none"}); kindOf(t, err) != core.ErrUnavailable {
		t.Fatalf("an unknown batch: %v", err)
	}
}

// waitEnded polls Status until the batch has ended, cancelled or not.
func waitEnded(t *testing.T, b *anthropic.Batch, tg core.Target, ref core.VendorBatchRef) {
	t.Helper()
	for range 50 {
		st, err := b.Status(context.Background(), tg, ref)
		if err != nil {
			t.Fatal(err)
		}
		if st.State == "ended" || st.State == "canceled" {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the batch did not end")
}

// A batch round trip: the rows answered decode to the fake's text and usage, the expired row is expired with
// no usage, and every custom id comes back once.
func TestBatchRoundTrip(t *testing.T) {
	fv := batchVendor(t)
	b, tg := anthropic.NewBatch(http.DefaultClient), anthTarget(fv)
	fv.ScriptBatch(fakevendor.BatchScript{Expire: 1})
	ref := submit(t, fv, "r0-1", "r1-1", "r2-1")
	waitEnded(t, b, tg, ref)
	seen := map[string]int{}
	byStatus := map[string]int{}
	err := b.Results(context.Background(), tg, ref, func(r core.BatchResult) error {
		seen[r.CustomID]++
		byStatus[r.Status]++
		switch r.Status {
		case "succeeded":
			if r.Err != nil || r.Response == nil || len(r.Response.Content) != 1 || r.Response.Content[0].Text != "Hello from the fake vendor." ||
				r.Usage.InputTokens != 12 || r.Usage.OutputTokens != 5 || r.Response.Usage.InputTokens != 12 || r.Response.SchemaMode != "" {
				t.Errorf("succeeded %+v", r)
			}
		case "expired":
			if r.Err == nil || r.Err.Kind != core.ErrExpired || r.Response != nil || !reflect.DeepEqual(r.Usage, core.Usage{}) {
				t.Errorf("expired %+v", r)
			}
		default:
			t.Errorf("result %+v", r)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(seen, map[string]int{"r0-1": 1, "r1-1": 1, "r2-1": 1}) || byStatus["succeeded"] != 2 || byStatus["expired"] != 1 {
		t.Fatalf("custom ids %v, statuses %v", seen, byStatus)
	}
	// The results are JSONL, not JSON: the request accepts what Anthropic's own SDKs accept there.
	reads := requestsTo(fv, "GET", "/v1/messages/batches/"+ref.ID+"/results")
	if len(reads) != 1 || reads[0].Header.Get("Accept") != "application/binary" || reads[0].Header.Get("x-api-key") != "sk-fake-b" {
		t.Fatalf("results requests %d, headers %v", len(reads), reads)
	}
}

// Cancel posts to .../cancel; Delete deletes the batch once it ended, and a batch the vendor does not know is
// already deleted.
func TestBatchCancelAndDelete(t *testing.T) {
	fv := batchVendor(t)
	b, tg, ctx := anthropic.NewBatch(http.DefaultClient), anthTarget(fv), context.Background()
	fv.ScriptBatch(fakevendor.BatchScript{Hang: true})
	ref := submit(t, fv, "r0-1", "r1-1")
	if err := b.Cancel(ctx, tg, ref); err != nil {
		t.Fatal(err)
	}
	if n := len(requestsTo(fv, "POST", "/v1/messages/batches/"+ref.ID+"/cancel")); n != 1 {
		t.Fatalf("%d cancels sent", n)
	}
	waitEnded(t, b, tg, ref)
	if err := b.Delete(ctx, tg, ref); err != nil {
		t.Fatal(err)
	}
	if n := len(requestsTo(fv, "DELETE", "/v1/messages/batches/"+ref.ID)); n != 1 {
		t.Fatalf("%d deletes sent", n)
	}
	if recs := fv.Batches(); len(recs) != 1 || recs[0].Cancels != 1 || !slices.Equal(recs[0].DeletedFiles, []string{ref.ID}) {
		t.Fatalf("the fake's record %+v", recs)
	}
	if err := b.Delete(ctx, tg, ref); err != nil {
		t.Fatalf("a second delete: %v", err)
	}
	if err := b.Delete(ctx, tg, core.VendorBatchRef{ID: "msgbatch_none"}); err != nil {
		t.Fatalf("delete of an unknown batch: %v", err)
	}
}

// Find answers the one batch created since `since` with the asked request count, and nil when there is none or
// more than one.
func TestBatchFind(t *testing.T) {
	fv := batchVendor(t)
	b, tg, ctx := anthropic.NewBatch(http.DefaultClient), anthTarget(fv), context.Background()
	submit(t, fv, "r0-1", "r1-1", "r2-1")
	time.Sleep(1100 * time.Millisecond)
	since := time.Now()
	submit(t, fv, "r0-1", "r1-1")
	want := submit(t, fv, "r0-1", "r1-1", "r2-1")
	got, err := b.Find(ctx, tg, "chunk-1", since, 3)
	if err != nil || got == nil || got.ID != want.ID || len(got.Files) != 0 {
		t.Fatalf("Find(3) = %+v, %v; want %s", got, err, want.ID)
	}
	if got, err := b.Find(ctx, tg, "chunk-1", since, 4); got != nil || err != nil {
		t.Fatalf("Find(4) = %+v, %v", got, err)
	}
	submit(t, fv, "r0-1", "r1-1", "r2-1")
	if got, err := b.Find(ctx, tg, "chunk-1", since, 3); got != nil || err != nil {
		t.Fatalf("Find(3) with two matches = %+v, %v", got, err)
	}
}

// Submit refuses before anything is sent a chunk over its row or byte limit, a type the table does not hold
// and a row that does not encode; the vendor's refusals are classified, and no message names its address.
func TestBatchSubmitRefusals(t *testing.T) {
	fv := batchVendor(t)
	b, tg, ctx := anthropic.NewBatch(http.DefaultClient), anthTarget(fv), context.Background()
	embed := core.BatchItem{CustomID: "r0-1", Type: core.TypeEmbedding, Embed: &core.EmbedRequest{Input: []string{"x"}}}
	empty := core.BatchItem{CustomID: "r0-1", Type: core.TypeChat, Request: &core.Request{}}
	for name, c := range map[string]struct {
		vb    core.VendorBatch
		items []core.BatchItem
	}{
		"over max_rows":  {core.VendorBatch{MaxRows: 2}, chatItems("r0-1", "r1-1", "r2-1")},
		"over max_bytes": {core.VendorBatch{MaxBytes: 200}, chatItems("r0-1", "r1-1", "r2-1")},
		"embedding":      {core.VendorBatch{}, []core.BatchItem{embed}},
		"no messages":    {core.VendorBatch{}, []core.BatchItem{empty}},
		"no rows":        {core.VendorBatch{}, nil},
	} {
		_, err := b.Submit(ctx, tg, c.vb, "chunk-1", c.items)
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest || !strings.HasPrefix(ve.Message, "bobr: ") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := len(fv.Requests()); n != 0 {
		t.Fatalf("the refusals sent %d requests", n)
	}

	fv.ScriptBatch(fakevendor.BatchScript{Fail: "create_500"})
	_, err := b.Submit(ctx, tg, core.VendorBatch{}, "chunk-1", chatItems("r0-1"))
	if kindOf(t, err) != core.ErrServer {
		t.Errorf("create_500: %v", err)
	}
	wrong := tg
	wrong.APIKey = "sk-wrong-1"
	_, err2 := b.Submit(ctx, wrong, core.VendorBatch{}, "chunk-1", chatItems("r0-1"))
	if kindOf(t, err2) != core.ErrAuth {
		t.Errorf("wrong key: %v", err2)
	}
	for _, e := range []error{err, err2} {
		addr := strings.TrimPrefix(fv.URL, "http://")
		if msg := e.Error(); strings.Contains(msg, addr) || strings.Contains(msg, "127.0.0.1") || strings.Contains(msg, "sk-") {
			t.Errorf("error %q names the address or a key", msg)
		}
	}
	if len(fv.Batches()) != 0 {
		t.Fatal("a refused create made a batch")
	}
}

// Every call is refused before anything is sent for a vendor with a platform (the Message Batches API is
// Anthropic's own), and each call on a batch for an empty batch id, whose path would be the list.
func TestBatchRefusesPlatformAndEmptyID(t *testing.T) {
	fv := batchVendor(t)
	b, ctx := anthropic.NewBatch(http.DefaultClient), context.Background()
	calls := map[string]func(core.Target, core.VendorBatchRef) error{
		"Submit": func(tg core.Target, _ core.VendorBatchRef) error {
			_, err := b.Submit(ctx, tg, core.VendorBatch{}, "chunk-1", chatItems("r0-1"))
			return err
		},
		"Status": func(tg core.Target, ref core.VendorBatchRef) error { _, err := b.Status(ctx, tg, ref); return err },
		"Results": func(tg core.Target, ref core.VendorBatchRef) error {
			return b.Results(ctx, tg, ref, func(core.BatchResult) error { return nil })
		},
		"Cancel": func(tg core.Target, ref core.VendorBatchRef) error { return b.Cancel(ctx, tg, ref) },
		"Find": func(tg core.Target, _ core.VendorBatchRef) error {
			_, err := b.Find(ctx, tg, "chunk-1", time.Time{}, 1)
			return err
		},
		"Delete": func(tg core.Target, ref core.VendorBatchRef) error { return b.Delete(ctx, tg, ref) },
	}
	refused := func(what string, err error, msg string) {
		t.Helper()
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest || ve.Message != msg {
			t.Errorf("%s: %v, want bad_request %q", what, err, msg)
		}
	}
	vertex := anthTarget(fv)
	vertex.VendorSpec.Platform = "vertex"
	for name, call := range calls {
		refused(name+" on a platform", call(vertex, core.VendorBatchRef{ID: "msgbatch_1"}), "bobr: the anthropic batch API is not served on platform vertex")
	}
	for _, name := range []string{"Status", "Results", "Cancel", "Delete"} {
		refused(name+" of an empty id", calls[name](anthTarget(fv), core.VendorBatchRef{}), "bobr: the vendor batch has no id")
	}
	if n := len(fv.Requests()); n != 0 {
		t.Fatalf("the refusals sent %d requests", n)
	}
}

// Name, Types and Defaults are Anthropic's.
func TestBatchDefaultsAndTypes(t *testing.T) {
	b := anthropic.NewBatch(nil)
	if b.Name() != "anthropic" || !slices.Equal(b.Types(), []core.OperationType{core.TypeChat}) ||
		b.Defaults() != (core.VendorBatch{API: "anthropic", MaxRows: 100000, MaxBytes: 256000000, WindowHours: 24}) {
		t.Fatalf("Name %s, Types %v, Defaults %+v", b.Name(), b.Types(), b.Defaults())
	}
}

// resultsServer serves body as the results of batch b1 and counts the reads; any other path answers 404.
func resultsServer(t *testing.T, body string) (*httptest.Server, *int) {
	t.Helper()
	var mu sync.Mutex
	reads := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/messages/batches/b1/results" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		reads++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/x-jsonl")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &reads
}

// serverTarget is a target on srv.
func serverTarget(srv *httptest.Server) core.Target {
	return core.Target{Vendor: "fake-b", Adapter: "anthropic", BaseURL: srv.URL, APIKey: "sk-test", VendorModel: "small-1-vendor"}
}

// resultsOf reads every result of b1 from srv, by custom id.
func resultsOf(t *testing.T, srv *httptest.Server) map[string]core.BatchResult {
	t.Helper()
	out := map[string]core.BatchResult{}
	err := anthropic.NewBatch(srv.Client()).Results(context.Background(), serverTarget(srv), core.VendorBatchRef{ID: "b1"}, func(r core.BatchResult) error {
		out[r.CustomID] = r
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// message is a Message with content and stop_reason, and usage of 10 input and 3 output tokens.
func message(content, stop string) string {
	return `{"id":"msg_1","type":"message","role":"assistant","model":"small-1-vendor","content":` + content +
		`,"stop_reason":"` + stop + `","usage":{"input_tokens":10,"output_tokens":3}}`
}

// erroredLine is an errored row whose inner error has errType and msg.
func erroredLine(id, errType, msg string) string {
	return fmt.Sprintf(`{"custom_id":%q,"result":{"type":"errored","error":{"type":"error","error":{"type":%q,"message":%q}}}}`, id, errType, msg)
}

// Each result type maps as the adapter's result map says.
func TestBatchResultMap(t *testing.T) {
	lines := []string{
		`{"custom_id":"ok","result":{"type":"succeeded","message":` + message(`[{"type":"text","text":"Fine."}]`, "end_turn") + `}}`,
		`{"custom_id":"empty","result":{"type":"succeeded","message":` + message(`[]`, "end_turn") + `}}`,
		`{"custom_id":"refusal","result":{"type":"succeeded","message":` + message(`[]`, "refusal") + `}}`,
		`{"custom_id":"schema","result":{"type":"succeeded","message":` + message(`[{"type":"text","text":"{"}]`, "schema_enforcement_failed") + `}}`,
		`{"custom_id":"nomessage","result":{"type":"succeeded"}}`,
		erroredLine("invalid", "invalid_request_error", "max_tokens: too large"),
		erroredLine("billing", "billing_error", "out of credit"),
		erroredLine("rate", "rate_limit_error", "slow down"),
		erroredLine("overloaded", "overloaded_error", "Overloaded"),
		erroredLine("toolong", "invalid_request_error", "prompt is too long: 300000 tokens > 200000 maximum"),
		erroredLine("other", "brand_new_error", "something"),
		`{"custom_id":"flat","result":{"type":"errored","error":{"type":"rate_limit_error","message":"flat shape"}}}`,
		`{"custom_id":"canceled","result":{"type":"canceled"}}`,
		`{"custom_id":"expired","result":{"type":"expired"}}`,
		`{"custom_id":"paused","result":{"type":"paused"}}`,
	}
	srv, _ := resultsServer(t, strings.Join(lines, "\n")+"\n")
	got := resultsOf(t, srv)
	if len(got) != len(lines) {
		t.Fatalf("%d results, want %d", len(got), len(lines))
	}
	billed := core.Usage{InputTokens: 10, OutputTokens: 3}
	usageIs := func(u core.Usage, want core.Usage) bool {
		return u.InputTokens == want.InputTokens && u.OutputTokens == want.OutputTokens
	}

	if r := got["ok"]; r.Status != "succeeded" || r.Err != nil || r.Response == nil || r.Response.Content[0].Text != "Fine." || !usageIs(r.Usage, billed) {
		t.Errorf("ok: %+v", r)
	}
	for id, kind := range map[string]core.ErrorKind{"empty": core.ErrEmptyOutput, "refusal": core.ErrRefused, "schema": core.ErrBadOutput} {
		if r := got[id]; r.Status != "errored" || r.Err == nil || r.Err.Kind != kind || r.Response == nil || !usageIs(r.Usage, billed) {
			t.Errorf("%s: %+v", id, r)
		}
	}
	if r := got["nomessage"]; r.Status != "errored" || r.Err == nil || r.Err.Kind != core.ErrBadOutput || r.Response != nil || !reflect.DeepEqual(r.Usage, core.Usage{}) {
		t.Errorf("nomessage: %+v", r)
	}
	for id, kind := range map[string]core.ErrorKind{
		"invalid": core.ErrBadRequest, "billing": core.ErrBilling, "rate": core.ErrRateLimit, "overloaded": core.ErrServer,
		"toolong": core.ErrContextLength, "other": core.ErrServer, "flat": core.ErrRateLimit,
	} {
		r := got[id]
		if r.Status != "errored" || r.Err == nil || r.Err.Kind != kind || r.Err.HTTPStatus != 0 || r.Response != nil || !reflect.DeepEqual(r.Usage, core.Usage{}) {
			t.Errorf("%s: %+v (err %+v), want kind %s", id, r, r.Err, kind)
		}
	}
	if r := got["invalid"]; r.Err.Message != "max_tokens: too large" {
		t.Errorf("invalid: message %q", r.Err.Message)
	}
	if r := got["canceled"]; r.Status != "canceled" || r.Err == nil || *r.Err != (core.VendorError{Kind: core.ErrCanceled, Message: "the vendor batch was cancelled before this row ran"}) {
		t.Errorf("canceled: %+v", r)
	}
	if r := got["expired"]; r.Status != "expired" || r.Err == nil || *r.Err != (core.VendorError{Kind: core.ErrExpired, Message: "the vendor batch ended before this row ran"}) {
		t.Errorf("expired: %+v", r)
	}
	if r := got["paused"]; r.Status != "errored" || r.Err == nil || *r.Err != (core.VendorError{Kind: core.ErrBadOutput, Message: "bobr: unknown batch result type paused"}) {
		t.Errorf("paused: %+v", r)
	}
}

// okLine is a succeeded row.
func okLine(id string) string {
	return `{"custom_id":"` + id + `","result":{"type":"succeeded","message":` + message(`[{"type":"text","text":"Fine."}]`, "end_turn") + `}}`
}

// A line that cannot be read stops the read with bad_output naming its line; a blank line is skipped.
func TestBatchResultsUnreadable(t *testing.T) {
	for name, c := range map[string]struct {
		body  string
		calls int
		line  string
	}{
		"not json":       {okLine("a") + "\n" + okLine("b") + "\nnot json\n" + okLine("c") + "\n", 2, "line 3 "},
		"no custom_id":   {okLine("a") + "\n" + `{"result":{"type":"expired"}}` + "\n", 1, "line 2 "},
		"no result":      {`{"custom_id":"a"}` + "\n", 0, "line 1 "},
		"not an object":  {`["a"]` + "\n", 0, "line 1 "},
		"blank skipped":  {okLine("a") + "\n\n  \n" + okLine("b"), 2, ""},
		"over 32 MiB":    {okLine("a") + "\n" + `{"custom_id":"b","pad":"` + strings.Repeat("x", 32<<20) + `"}` + "\n", 1, "line 2 "},
		"no final break": {okLine("a") + "\n" + okLine("b"), 2, ""},
	} {
		srv, _ := resultsServer(t, c.body)
		calls := 0
		err := anthropic.NewBatch(srv.Client()).Results(context.Background(), serverTarget(srv), core.VendorBatchRef{ID: "b1"}, func(core.BatchResult) error {
			calls++
			return nil
		})
		if calls != c.calls {
			t.Errorf("%s: each ran %d times, want %d", name, calls, c.calls)
		}
		if c.line == "" {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != core.ErrBadOutput || !strings.Contains(ve.Message+" ", c.line) {
			t.Errorf("%s: %v, want bad_output naming %q", name, err, c.line)
		}
	}
}

// An error from each stops the read and is answered as it is.
func TestBatchResultsStopsOnCallbackError(t *testing.T) {
	srv, _ := resultsServer(t, okLine("a")+"\n"+okLine("b")+"\n")
	stop := errors.New("stop here")
	calls := 0
	err := anthropic.NewBatch(srv.Client()).Results(context.Background(), serverTarget(srv), core.VendorBatchRef{ID: "b1"}, func(core.BatchResult) error {
		calls++
		return stop
	})
	if err != stop || calls != 1 {
		t.Fatalf("Results = %v after %d calls, want the callback's error after 1", err, calls)
	}
}

// onlyHost is a transport that sends only to host and records every other address it is asked for.
type onlyHost struct {
	host  string
	mu    sync.Mutex
	other []string
}

func (o *onlyHost) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != o.host {
		o.mu.Lock()
		o.other = append(o.other, r.URL.String())
		o.mu.Unlock()
		return nil, errors.New("refused")
	}
	return http.DefaultTransport.RoundTrip(r)
}

// Results reads the path bobr builds under base_url, never the results_url the vendor names.
func TestBatchResultsIgnoreResultsURL(t *testing.T) {
	var mu sync.Mutex
	paths := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/v1/messages/batches/b1":
			_, _ = w.Write([]byte(`{"id":"b1","type":"message_batch","processing_status":"ended","request_counts":{"processing":0,"succeeded":1,` +
				`"errored":0,"canceled":0,"expired":0},"created_at":"2026-11-24T12:00:00Z","ended_at":"2026-11-24T12:01:00Z",` +
				`"cancel_initiated_at":null,"results_url":"http://169.254.169.254/x"}`))
		case "/v1/messages/batches/b1/results":
			_, _ = w.Write([]byte(okLine("a") + "\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	tr := &onlyHost{host: strings.TrimPrefix(srv.URL, "http://")}
	b, tg, ref := anthropic.NewBatch(&http.Client{Transport: tr}), serverTarget(srv), core.VendorBatchRef{ID: "b1"}
	if st, err := b.Status(context.Background(), tg, ref); err != nil || st.State != "ended" {
		t.Fatalf("status %+v %v", st, err)
	}
	calls := 0
	if err := b.Results(context.Background(), tg, ref, func(core.BatchResult) error { calls++; return nil }); err != nil || calls != 1 {
		t.Fatalf("Results = %v after %d calls", err, calls)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(paths, "GET /v1/messages/batches/b1/results") || len(tr.other) != 0 {
		t.Fatalf("paths %v, other addresses %v", paths, tr.other)
	}
}

// Find pages with after_id and reads no page after the one that reaches a batch older than since.
func TestBatchFindPages(t *testing.T) {
	since := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	obj := func(id string, at time.Time, rows int) map[string]any {
		return map[string]any{"id": id, "type": "message_batch", "processing_status": "in_progress", "created_at": at.Format(time.RFC3339),
			"request_counts": map[string]int{"processing": rows}}
	}
	var mu sync.Mutex
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages/batches" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		queries = append(queries, r.URL.RawQuery)
		mu.Unlock()
		var data []any
		switch r.URL.Query().Get("after_id") {
		case "":
			for i := range 100 {
				data = append(data, obj(fmt.Sprintf("p1-%d", i), since.Add(time.Hour), 1))
			}
		case "p1-99":
			data = []any{obj("match", since.Add(time.Minute), 3), obj("old", since.Add(-time.Minute), 3)}
		default:
			data = []any{obj("later", since.Add(time.Second), 3)}
		}
		last := data[len(data)-1].(map[string]any)["id"]
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data, "has_more": true, "first_id": data[0].(map[string]any)["id"], "last_id": last})
	}))
	t.Cleanup(srv.Close)
	got, err := anthropic.NewBatch(srv.Client()).Find(context.Background(), serverTarget(srv), "chunk-1", since, 3)
	if err != nil || got == nil || got.ID != "match" {
		t.Fatalf("Find = %+v, %v", got, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(queries, []string{"limit=100", "limit=100&after_id=p1-99"}) {
		t.Fatalf("pages read: %v", queries)
	}
}

// An answer bobr cannot read (to a status or a cancel), or a create that names no batch, is bad_output; a vendor down is a transport error
// with no address in it.
func TestBatchAnswerUnreadable(t *testing.T) {
	var answer atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(answer.Load().(string))) }))
	t.Cleanup(srv.Close)
	b, tg, ctx := anthropic.NewBatch(srv.Client()), serverTarget(srv), context.Background()
	for name, a := range map[string]string{
		"not json":   `{"id":`,
		"over 4 MiB": `{"id":"b1","pad":"` + strings.Repeat("x", 4<<20) + `"}`,
	} {
		answer.Store(a)
		if _, err := b.Status(ctx, tg, core.VendorBatchRef{ID: "b1"}); kindOf(t, err) != core.ErrBadOutput {
			t.Errorf("%s: %v", name, err)
		}
		// Something other than the vendor's API may have answered the cancel: it is not taken.
		if err := b.Cancel(ctx, tg, core.VendorBatchRef{ID: "b1"}); kindOf(t, err) != core.ErrBadOutput {
			t.Errorf("cancel, %s: %v", name, err)
		}
	}
	answer.Store(`{"type":"message_batch"}`)
	if _, err := b.Submit(ctx, tg, core.VendorBatch{}, "chunk-1", chatItems("r0-1")); kindOf(t, err) != core.ErrBadOutput {
		t.Errorf("a create with no id: %v", err)
	}
	srv.Close()
	_, err := b.Status(ctx, tg, core.VendorBatchRef{ID: "b1"})
	if kindOf(t, err) != core.ErrServer || strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("vendor down: %v", err)
	}
}
