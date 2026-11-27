// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"encoding/json"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/pricing"
	"github.com/Ken-Technology/bobr/internal/prompts"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/thinking"
)

// prepNow is the time of the package's own scheduler tests.
var prepNow = time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)

type prepClock struct{}

func (prepClock) Now() time.Time { return prepNow }

// prepResolved is operation support.reply on small-1: max tokens 256, temperature 0.2, thinking low; the model
// accepts low, medium and high at 1 and 2 USD per million input and output tokens.
func prepResolved() *core.Resolved {
	temp := 0.2
	model := core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Family: "small", Catalog: "acme/small-1",
		Capabilities: core.Capabilities{ThinkingLevels: []core.ThinkingLevel{core.ThinkingLow, core.ThinkingMedium, core.ThinkingHigh}},
		Price:        core.Price{Input: 1, Output: 2},
		Route:        []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1"}}}}}
	return &core.Resolved{Operation: "support.reply", Group: "support", Variant: "default", Type: core.TypeChat,
		Settings:  core.Settings{MaxTokens: 256, Temperature: &temp, Thinking: core.ThinkingLow},
		ModelName: "small-1", ModelVersion: 7, Model: model, ConfigHash: "hash-1", Experiment: "exp-1"}
}

// prepTarget is fake-a's batch entry on small-1, at half the price, whose own capabilities accept only medium and
// high: the thinking level is mapped with them, not the model's.
func prepTarget() core.Target {
	rv := core.RouteVendor{Vendor: "fake-a", VendorModel: "small-1", Lane: core.LaneBatch, Price: &core.Price{Input: 0.5, Output: 1},
		Capabilities: &core.Capabilities{ThinkingLevels: []core.ThinkingLevel{core.ThinkingMedium, core.ThinkingHigh}}}
	return core.Target{Project: "p1", Model: "small-1", Vendor: "fake-a", Adapter: "openai", VendorModel: "small-1", Route: rv,
		APIKey: "sk-fake-a"}
}

// prepEnv is an Env with a box from a fixed master key and the default steps.
func prepEnv(t *testing.T) *Env {
	t.Helper()
	return &Env{Box: testJobs(t).e.Box, Steps: defaultSteps(), Deps: Deps{Log: slog.New(slog.DiscardHandler), Clock: prepClock{}}}
}

// prepTick is a round with the call path's own prompt filler and thinking ladder.
func prepTick(t *testing.T, tweak ...func(*api.Parts)) *Tick {
	t.Helper()
	p := api.Parts{Prompts: prompts.Filler{}, Thinking: thinking.Ladder{}, Pricer: pricing.Pricer{}, Log: slog.New(slog.DiscardHandler)}
	for _, f := range tweak {
		f(&p)
	}
	return &Tick{Parts: p, Env: prepEnv(t), Now: prepNow, Node: "test-node"}
}

// sealedRow is a running row of job holding req, sealed with the tick's box.
func sealedRow(t *testing.T, tk *Tick, jobID string, seq int64, attempts int, req *core.Request) core.BatchRow {
	t.Helper()
	r := core.BatchRow{JobID: jobID, Seq: seq, ID: core.NewID(), CustomID: "caller-row", State: core.RowRunning, Attempts: attempts,
		Tenant: "t1", Entity: "e1", Unit: "u1", EstInputTokens: 12}
	sealed, err := tk.Env.SealText(jobID, r.ID, RowText{Request: req})
	if err != nil {
		t.Fatal(err)
	}
	r.Request = sealed
	return r
}

// callerRequest asks max tokens 9,999, temperature 0.9 and thinking high.
func callerRequest(text string) *core.Request {
	temp := 0.9
	return &core.Request{MaxTokens: 9999, Temperature: &temp, Thinking: core.ThinkingHigh,
		Messages: []core.Message{{Role: "user", Content: []core.ContentPart{{Type: core.PartText, Text: text}}}}}
}

// A row is prepared as Call prepares the same request for the same operation and target: the registry's max
// tokens, temperature and thinking win over the row's, and the thinking level is mapped with the route entry's
// capabilities. The test sends the same request through (*api.API).Call to a recording adapter and compares.
func TestPrepareRowLikeCall(t *testing.T) {
	tk := prepTick(t)
	job := &core.BatchJob{ID: core.NewID(), Project: "p1", Operation: "support.reply"}
	res, tg := prepResolved(), prepTarget()
	row := sealedRow(t, tk, job.ID, 3, 0, callerRequest("text of row 3"))

	p, fail, refused := prepareRow(context.Background(), tk, job, res, tg, row)
	if fail != nil || refused {
		t.Fatalf("prepare failed: %+v %v", fail, refused)
	}
	req := p.Item.Request
	if p.Item.Type != core.TypeChat || p.Item.Embed != nil || req == nil || p.Item.CustomID != "r3-1" || p.Attempt != 1 {
		t.Fatalf("item %+v", p.Item)
	}
	if req.MaxTokens != 256 || req.Temperature == nil || *req.Temperature != 0.2 || req.Thinking != core.ThinkingMedium {
		t.Fatalf("request max tokens %d, temperature %v, thinking %q", req.MaxTokens, req.Temperature, req.Thinking)
	}
	if want := (thinking.Ladder{}).Map(*tg.Route.Capabilities, core.ThinkingLow); req.Thinking != want {
		t.Fatalf("thinking %q, the map answers %q", req.Thinking, want)
	}
	if p.ThinkingAsked != core.ThinkingLow || p.ThinkingSent != core.ThinkingMedium {
		t.Fatalf("thinking asked %q, sent %q", p.ThinkingAsked, p.ThinkingSent)
	}

	sent := callSends(t, res, tg, callerRequest("text of row 3"))
	if !reflect.DeepEqual(sent, req) {
		t.Fatalf("the vendor batch item differs from what Call sends:\n item %+v\n call %+v", req, sent)
	}
}

// callSends runs req through (*api.API).Call for res's operation, routed to tg alone, and answers the request
// the adapter got.
func callSends(t *testing.T, res *core.Resolved, tg core.Target, req *core.Request) *core.Request {
	t.Helper()
	snap := &core.Snapshot{Project: "p1", Vendors: map[string]core.VendorSpec{"fake-a": {Adapter: "openai"}},
		Models: map[string]core.ModelSpec{"small-1": res.Model}}
	ad := &recAdapter{}
	a := api.New(api.Parts{Clock: prepClock{}, Log: slog.New(slog.DiscardHandler),
		Registry: registry.New(snapStore{snap: snap}, time.Hour, slog.New(slog.DiscardHandler)),
		Resolver: fixedResolver{res}, Router: oneTarget{tg}, Thinking: thinking.Ladder{}, Pricer: pricing.Pricer{},
		Ledger: nopLedger{}, Capturer: nopCapturer{}, Prompts: prompts.Filler{}, Adapters: map[string]core.Adapter{"openai": ad}})
	out := a.Call(context.Background(), api.CallInput{Principal: core.Principal{Project: "p1", Name: "k", Kind: "key"},
		Operation: res.Operation, Request: req})
	if out.Err != nil {
		t.Fatalf("Call: %v", out.Err)
	}
	ad.mu.Lock()
	defer ad.mu.Unlock()
	if ad.got == nil {
		t.Fatal("the adapter got no request")
	}
	return ad.got
}

// snapStore answers one snapshot, all a registry.Memory reads.
type snapStore struct {
	core.Store
	snap *core.Snapshot
}

func (s snapStore) LoadSnapshot(context.Context, string) (*core.Snapshot, error) { return s.snap, nil }

type fixedResolver struct{ res *core.Resolved }

func (f fixedResolver) Resolve(context.Context, *core.Snapshot, core.ResolveInput) (*core.Resolved, error) {
	r := *f.res
	return &r, nil
}

// oneTarget routes every call to one target.
type oneTarget struct{ t core.Target }

func (o oneTarget) Do(ctx context.Context, _ *core.Snapshot, _ *core.Resolved, _ core.RouteHints, send core.Send, onAttempt func(core.Attempt)) error {
	att := send(ctx, o.t)
	onAttempt(att)
	if att.Err != nil {
		return att.Err
	}
	return nil
}

// recAdapter keeps the last chat request it got and answers it.
type recAdapter struct {
	mu  sync.Mutex
	got *core.Request
}

func (a *recAdapter) Name() string { return "openai" }

func (a *recAdapter) Chat(_ context.Context, _ core.Target, req *core.Request) (*core.Response, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	cp := *req
	a.got = &cp
	return &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: "ok"}}, FinishReason: "stop"}, nil
}

func (a *recAdapter) ChatStream(context.Context, core.Target, *core.Request) (core.Stream, error) {
	return nil, core.ErrUnsupported
}

func (a *recAdapter) Embed(context.Context, core.Target, *core.EmbedRequest) (*core.EmbedResponse, error) {
	return nil, core.ErrUnsupported
}

func (a *recAdapter) Rerank(context.Context, core.Target, *core.RerankRequest) (*core.RerankResponse, error) {
	return nil, core.ErrUnsupported
}

type nopLedger struct{}

func (nopLedger) Record(core.CallRow)         {}
func (nopLedger) Close(context.Context) error { return nil }

type nopCapturer struct{}

func (nopCapturer) Capture(context.Context, core.CallRow, []byte, []byte) bool { return false }

// failFiller answers an error that quotes the request's text, as a filler's error may quote a row's variables.
type failFiller struct{}

func (failFiller) Fill(_ context.Context, _ *core.Resolved, req *core.Request, _ string) (core.PromptUse, error) {
	return core.PromptUse{}, core.Errorf(core.ErrInvalid, "variable x does not fit: %s", req.Messages[0].Content[0].Text)
}

// A prompt fill error fails the row with kind bad_request and refused true, and the failure's message holds none
// of the row's text. A security rule.
func TestPrepareRowFillError(t *testing.T) {
	tk := prepTick(t, func(p *api.Parts) { p.Prompts = failFiller{} })
	job := &core.BatchJob{ID: core.NewID(), Project: "p1", Operation: "support.reply"}
	row := sealedRow(t, tk, job.ID, 0, 0, callerRequest("MARKER-ROW-TEXT secret words"))
	_, fail, refused := prepareRow(context.Background(), tk, job, prepResolved(), prepTarget(), row)
	if fail == nil || !refused || fail.Kind != core.ErrBadRequest || fail.Message == "" {
		t.Fatalf("failure %+v, refused %v", fail, refused)
	}
	if strings.Contains(fail.Message, "MARKER") || fail.Row.Request != nil || fail.Row.ID != row.ID {
		t.Fatalf("the failure holds the row's text: %+v", fail)
	}

	// A row whose text does not open fails too, not refused.
	row.Request = []byte("not sealed")
	_, fail, refused = prepareRow(context.Background(), prepTick(t), job, prepResolved(), prepTarget(), row)
	if fail == nil || refused || fail.Kind != core.ErrBadRequest || fail.Message != msgRowNotOpened {
		t.Fatalf("failure %+v, refused %v", fail, refused)
	}
}

// A row's custom id is bobr's own: "r", its seq in base 36, "-", its attempt (attempts so far + 1).
func TestPrepareRowCustomID(t *testing.T) {
	tk := prepTick(t)
	job := &core.BatchJob{ID: core.NewID(), Project: "p1", Operation: "support.reply"}
	for _, c := range []struct {
		attempts int
		want     string
	}{{0, "r2r-1"}, {1, "r2r-2"}} {
		p, fail, _ := prepareRow(context.Background(), tk, job, prepResolved(), prepTarget(), sealedRow(t, tk, job.ID, 99, c.attempts, callerRequest("x")))
		if fail != nil || p.Item.CustomID != c.want || p.Attempt != c.attempts+1 {
			t.Errorf("attempts %d: custom id %q, attempt %d (%+v), want %q", c.attempts, p.Item.CustomID, p.Attempt, fail, c.want)
		}
	}

	// An embedding row is taken as it is.
	emb := &core.EmbedRequest{Input: []string{"a", "b"}, Dimensions: 64}
	r := core.BatchRow{JobID: job.ID, Seq: 36, ID: core.NewID(), State: core.RowRunning}
	sealed, err := tk.Env.SealText(job.ID, r.ID, RowText{Embed: emb})
	if err != nil {
		t.Fatal(err)
	}
	r.Request = sealed
	p, fail, _ := prepareRow(context.Background(), tk, job, prepResolved(), prepTarget(), r)
	if fail != nil || p.Item.CustomID != "r10-1" || p.Item.Type != core.TypeEmbedding || p.Item.Request != nil || !reflect.DeepEqual(p.Item.Embed, emb) {
		t.Fatalf("embedding item %+v %+v", p.Item, fail)
	}
}

// The caller's identity fields in a row's request (user, metadata, safety_identifier) never reach the vendor's
// batch file, which the vendor keeps for its batch window; the other fields a codec passes through still do. A
// security rule.
func TestPrepareRowDropsIdentityFields(t *testing.T) {
	tk := prepTick(t)
	job := &core.BatchJob{ID: core.NewID(), Project: "p1", Operation: "support.reply"}
	encoders := map[string]func(*core.Request, core.Target) ([]byte, error){
		"openai": openai.EncodeRequest, "anthropic": anthropic.EncodeRequest,
	}
	for format, encode := range encoders {
		req := callerRequest("text of row 4")
		req.Format = format
		req.Extra = map[string]json.RawMessage{"user": json.RawMessage(`"user-0@example.com"`),
			"metadata": json.RawMessage(`{"customer":"acme-0","user_id":"u-0"}`), "safety_identifier": json.RawMessage(`"sid-0"`),
			"top_k": json.RawMessage(`7`), "seed": json.RawMessage(`7`)}
		p, fail, _ := prepareRow(context.Background(), tk, job, prepResolved(), prepTarget(), sealedRow(t, tk, job.ID, 4, 0, req))
		if fail != nil {
			t.Fatalf("%s: prepare failed: %+v", format, fail)
		}
		line, err := encode(p.Item.Request, prepTarget())
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		var body map[string]json.RawMessage
		if err := json.Unmarshal(line, &body); err != nil {
			t.Fatalf("%s: %v: %s", format, err, line)
		}
		for _, k := range []string{"user", "metadata", "safety_identifier"} {
			if _, ok := body[k]; ok {
				t.Errorf("%s: the vendor line holds %q: %s", format, k, line)
			}
		}
		for _, id := range []string{"user-0@example.com", "acme-0", "u-0", "sid-0"} {
			if strings.Contains(string(line), id) {
				t.Errorf("%s: the vendor line holds the caller's %q: %s", format, id, line)
			}
		}
		if _, ok := body[map[string]string{"openai": "seed", "anthropic": "top_k"}[format]]; !ok {
			t.Errorf("%s: a field the codec passes through was dropped: %s", format, line)
		}
	}
}
