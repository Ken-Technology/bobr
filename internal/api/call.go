// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/ledger"
	"github.com/Ken-Technology/bobr/internal/redact"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// The call pipeline: one fixed chain over the core interfaces, for every call
// type. A workstream replaces a part or a hook behind its interface in wire.go
// and never edits this chain. Call's doc comment gives the order.

// CallInput is one call after its inbound format is decoded.
type CallInput struct {
	Principal core.Principal
	Operation string             // X-Bobr-Operation; "" when the caller named none
	Model     string             // the model in the request body
	Tenant    string             // X-Bobr-Tenant
	Entity    string             // X-Bobr-Entity
	Unit      string             // X-Bobr-Unit
	Session   string             // X-Bobr-Session; "" when absent
	Hop       int                // X-Bobr-Hop: the bobr gateways the call has already passed through
	Type      core.OperationType // the route's operation type; "" means chat
	Request   *core.Request      // the chat request; nil for a call that Do makes
	// Do makes one attempt of a call that is not a chat, with the adapter and
	// the target (key and hop header set), and returns what the vendor billed.
	// It keeps the answer itself. nil means chat: the pipeline calls ad.Chat.
	// A usage returned with an error is recorded and priced, like a chat's.
	Do   func(ctx context.Context, ad core.Adapter, t core.Target) (core.Usage, error)
	Sink StreamSink // the chat answer is streamed to it; nil means it is not streamed
	// ChatInput is the chat request a call Do makes sends, for step 3a's input estimate (max_input_tokens): a batch
	// warm's, or the one the chat bridge builds for an evaluation through via chat. For a call of another type than
	// chat, only the entries that serve it through chat (via chat) are checked. Call calls it once, and only when
	// such an entry sets max_input_tokens. nil, or a nil answer, leaves out no entry. Unused when Request is set.
	ChatInput func() *core.Request

	Run          string            // X-Bobr-Run: the eval run or climb the call belongs to; "" for none
	Prompt       string            // X-Bobr-Prompt: the prompt version the app rendered, passed to Parts.Prompts
	CacheControl core.CacheControl // X-Bobr-Cache-Control, parsed; zero when absent
	Trace        core.TraceContext // traceparent and tracestate; TraceID "" when absent (Call fills it)
	Dimensions   int               // embeddings: the dimensions the caller asked for; 0 for none
	DeadlineMS   int64             // X-Bobr-Deadline-Ms, or the native body's deadline_ms: the whole call; 0 for none, -1 for a bad value
	FirstTokenMS int64             // X-Bobr-First-Token-Deadline-Ms: streams, per attempt; 0 for none, -1 for a bad value
	IdleMS       int64             // X-Bobr-Idle-Deadline-Ms: streams, per attempt; 0 for none, -1 for a bad value
	ReserveMS    *int64            // X-Bobr-Reserve-Ms: the part of DeadlineMS kept for the route's last tier, over the model's reserve_ms; nil for none, -1 for a bad value
	Attempts     int               // X-Bobr-Attempts: 1 lists every attempt on the answer; 0 when absent, -1 for a bad value
	// Set only by in-process callers; no header sets them.
	Source      string // a core.Source*; "" means core.SourceGateway
	Lane        string // "" or core.LaneSync for a live call
	JobID       string // the batch job the call belongs to; "" for none
	CallID      string // a UUID to use as the call id; "" makes a new one
	AttemptBase int    // attempts already recorded under CallID; this call's rows number from AttemptBase+1
	// Committed, when set, reports whether a Do attempt has started answering the caller (a realtime socket's
	// 101): the router then tries no other vendor after that attempt, whatever its error. nil means never.
	Committed func() bool
	// uncounted keeps the call out of the rate limits: bobr's own catalog probe, and the sync run of a flex-first
	// call whose flex run they already counted. Unexported, so only this package sets it; never by operation name,
	// which any caller may send.
	uncounted bool
	// batchDeadline marks DeadlineMS as batch execution's own bound on a row (SetBatchDeadline), not a deadline the
	// caller set: the route keeps no reserve for its last tier from it. Unexported, so no header or body sets it.
	batchDeadline bool
	// rated, when set, gets the rate limits' wait and mark once they let the call go ahead, before its first
	// attempt: the realtime relay puts them on its 101, which goes out inside an attempt, before Call returns.
	rated func(wait time.Duration, mark *core.RateLimitMark)
	// resolved, when set, gets the call's resolved config once the call resolved, before its first attempt: the
	// realtime relay reads the call's privacy requirement from it.
	resolved func(*core.Resolved)
	// HoldFor is how long the budgets hold each attempt's money in flight while its row is not written
	// (core.AdmitInput.HoldFor); 0 means 10 minutes. A realtime socket sets its life and the close wait.
	HoldFor time.Duration

	Variant string // X-Bobr-Variant, or the native body's variant: the variant to run; "" draws one
	// Override is the native body's settings, merged last; nil for none. Needs Run and a change key. Its
	// max_tokens and thinking win over a route entry's own (core.RouteVendor.Overridden).
	Override *core.Settings

	// adapters:
	// Capture returns the request and the answer of a call Do makes, as JSON, for the capture: their text and
	// parameters, with a core.CapturedMedia in place of each piece of media. Call calls it once, after the
	// attempt that answered, and only when Resolved.CaptureOn(). nil captures nothing.
	Capture func() (request, response []byte)

	// tenancy: the call's own privacy requirement in header form: X-Bobr-Privacy, or the native body's privacy.
	Privacy string
	Pick    string // tenancy: X-Bobr-Pick, or the native body's pick; "" for none
}

// SetBatchDeadline sets the call's deadline to ms as batch execution's own bound on a row, such as a flex row's.
// No caller set it, so the route keeps no reserve_ms for its last tier from it.
func (in *CallInput) SetBatchDeadline(ms int64) { in.DeadlineMS, in.batchDeadline = ms, true }

// CallResult is what the inbound encoder answers with.
type CallResult struct {
	CallID   string
	Resolved *core.Resolved // nil when resolution failed
	Vendor   string         // the vendor of the last attempt; "" when none was tried
	Response *core.Response // the chat answer; nil unless a chat attempt succeeded or the cache answered
	CostUSD  float64        // the cost of every attempt of the call, summed, rounded to 9 decimal places
	FellBack bool           // an attempt before the last one failed
	Err      error          // nil on success; else a *core.VendorError, or an error wrapping core.ErrNotFound or core.ErrInvalid

	Prompt   core.PromptUse    // the prompt version the call ran with; zero for none
	Cache    core.CacheLookup  // the response cache's answer; Status off when no lookup ran
	PlanID   int64             // the cache plan in force; 0 for none
	Budget   *core.BudgetMark  // the last attempt's budget mark; nil for none
	Trace    core.TraceContext // the call's trace context; TraceID always set
	Overhead time.Duration     // bobr's own time: before the first vendor attempt and after the last, less RateWait
	Rows     []core.CallRow    // every row the call recorded, in order
	Attempts bool              // the call sent X-Bobr-Attempts: 1, so setCallHeaders lists Rows in the answer's header

	// accountRefused: the last attempt was refused by its vendor's account circuit (core.VendorError.Account),
	// which an auth or billing answer opened, not by a route circuit that server errors or timeouts opened.
	accountRefused bool

	// The thinking levels behind X-Bobr-Thinking-Override; both "" until the call is resolved.
	ThinkingCaller   core.ThinkingLevel // the level the request asked, after the prompt fill; "" for none
	ThinkingRegistry core.ThinkingLevel // the level the registry set, which wins over the request's; "" for none

	// rate limits:
	RateWait  time.Duration       // how long the call waited for room; 0 for none
	RateLimit *core.RateLimitMark // the limit that waited, refused or would have acted; nil for none
	counted   bool                // the rate limits counted the call and let it go ahead

	maxTokens map[string]int // core.CallEnd.MaxTokens: the max tokens each attempt sent, by row id
	lastSent  *core.Request  // the chat request the last attempt sent, as its route entry shaped it; nil for none

	// LeftOut is each route entry the call left out before routing because its input estimate was over the entry's
	// max_input_tokens (leaveOut); nil for none. leftOut is the rows' note on them (core.CallRow.LeftOut), and
	// overInput is set when they were the whole route: the call was refused and sent nothing.
	LeftOut   []core.RouteVendor
	leftOut   string
	overInput bool

	// lane is the lane whose answer this is when it is not the lane of the last row: callFlexFirst sets it to flex
	// when the flex run's error stands over a sync run that left out every entry. "" for the last row's (servedLane).
	lane string
}

// maxHops is the most bobr gateways a call may have passed through before this one.
const maxHops = 2

// maxAttemptBase is the most attempts an in-process caller may say are already recorded under its call id.
const maxAttemptBase = 100

// Call runs one call through the chain, in one fixed order: check the input, (1) resolve and apply the
// registry's settings, (2) fill the prompt, (3) look up the response cache, (3b) take from the rate limits,
// (4) plan the vendor prompt cache, (6) route, which (5) admits each attempt before it is sent; then record
// each attempt, settle it, end the plan, fill the cache after a miss or a refresh, and (7) tell the observer.
// A cache hit skips 3b to 6. A call refused before resolution reaches only 7. Authentication ran before it, in
// the route's key check. With in.Sink set, the chat answer is streamed to the sink, a cache hit included, and
// Call returns when the stream has ended. in.DeadlineMS bounds the whole call, every attempt included.
//
//	#  step                     part       who acts there later
//	1  resolve                  Resolver   tenancy (a resolver wrapper), A/B tests, batch
//	2  prompt fill              Prompts    prompts, evals (playground and eval runs)
//	3  response cache lookup    Cache      response cache; it keys on the filled request
//	3b rate limits              RateLimiter rate limits (gateway calls only: no batch row, playground, eval or probe)
//	4  cache plan               Planner    prompt-cache planner, which may set hints and the session
//	5  admit, once per attempt  Admitter   budgets (hard holds), evals (run spend cap)
//	6  route                    Router     budgets, pools, session pinning (router wrappers)
//	7  observe, once per call   Observer   observability (spans, metrics, alerts)
func (a *API) Call(ctx context.Context, in CallInput) *CallResult {
	t0, startedAt := time.Now(), a.p.Clock.Now()
	// The input is checked before the call id is taken: it keeps the caller's call id only when the rows can
	// be numbered under it.
	inputErr := checkCallInput(&in)
	res := &CallResult{CallID: in.CallID, Attempts: in.Attempts == 1}
	if res.CallID == "" {
		res.CallID = core.NewID()
	}
	if in.Type == "" {
		in.Type = core.TypeChat
	}
	if in.Source == "" {
		in.Source = core.SourceGateway
	}
	in.Trace = callTrace(in.Trace, res.CallID)
	res.Trace = in.Trace
	if in.DeadlineMS > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(in.DeadlineMS)*time.Millisecond)
		defer cancel()
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
	}
	project := in.Principal.Project

	// 7. Observe: once per call, on every path, after its last row.
	var firstSend, lastEnd time.Time // around the vendor attempts, for the overhead
	var firstChunkAt time.Time       // when a stream's first content went to the sink; zero for none
	defer func() {
		end := time.Now()
		res.Overhead = end.Sub(t0)
		if !firstSend.IsZero() {
			res.Overhead = firstSend.Sub(t0) + end.Sub(lastEnd)
		}
		res.Overhead = max(0, res.Overhead-res.RateWait) // rate limits: waiting for room is not bobr's own time
		a.p.Observer.CallEnded(core.CallEnd{CallID: res.CallID, Project: project, Trace: res.Trace,
			Resolved: res.Resolved, StartedAt: startedAt, EndedAt: a.p.Clock.Now(), FirstChunkAt: firstChunkAt, Rows: res.Rows,
			MaxTokens: res.maxTokens, LeftOut: res.LeftOut})
	}()
	record := func(row core.CallRow) {
		a.p.Ledger.Record(row)
		res.Rows = append(res.Rows, row)
	}
	// The project's registry; nil until it is read. A refused row takes its group from it.
	var snap *core.Snapshot
	refused := func(err error) *CallResult { // before resolution, or resolution failed
		res.Resolved = nil
		row := a.refusedRow(ctx, res, in, "", err)
		row.Group = refusedGroup(snap, in.Operation)
		record(row)
		res.Err = err
		return res
	}
	if inputErr != nil {
		snap, _ = a.p.Registry.Snapshot(project) // only for the row's group
		return refused(inputErr)
	}
	if in.Session == "" && in.Request != nil && plainText(in.Request.SessionID, maxCallField) {
		in.Session = in.Request.SessionID // recorded on the rows
	}

	// 1. Resolve, which also picks the variant and builds the effective route.
	snap, err := a.p.Registry.Snapshot(project)
	if err == nil {
		err = canonicalNames(snap, &in) // an alias becomes its model, and an @level suffix the caller's level
	}
	if err == nil {
		rctx := ctx
		if in.Run != "" {
			rctx = registry.WithoutRegistering(ctx) // a tagged call is an experiment: it registers nothing
		}
		privacy, _ := core.ParsePrivacy(in.Privacy) // tenancy: checkCallInput refused a bad one
		// tenancy: resolveLive checks the tenant keys the call runs on against the database; snap becomes the
		// snapshot it resolved on, without a key it found revoked.
		snap, res.Resolved, err = a.resolveLive(rctx, snap, core.ResolveInput{
			Project: project, Operation: in.Operation, RequestedModel: in.Model, Type: in.Type,
			Tenant: in.Tenant, Entity: in.Entity, UnitKey: in.Unit, Lane: in.Lane,
			Variant: in.Variant, Override: in.Override,
			Privacy: privacy, Pick: in.Pick,
		})
	}
	if err != nil {
		return refused(err)
	}
	rs := res.Resolved
	if in.resolved != nil {
		in.resolved(rs)
	}

	// The registry wins over the request.
	var base core.Request
	var req *core.Request // the request as it will be sent, before the per-target thinking map; nil for a call Do makes
	var asked core.ThinkingLevel
	h := core.RouteHints{SessionID: in.Session, CallID: res.CallID, Tenant: in.Tenant, Entity: in.Entity, UnitKey: in.Unit}
	if in.DeadlineMS > 0 && !in.batchDeadline { // a reserve for the route's last tier is kept only from a deadline the call set
		reserve := int64(rs.Model.ReserveMS)
		if in.ReserveMS != nil {
			reserve = *in.ReserveMS
		}
		h.Reserve = ms(reserve)
	}
	if in.Request != nil {
		base = *in.Request
		if rs.Settings.MaxTokens > 0 {
			base.MaxTokens = rs.Settings.MaxTokens
		}
		if rs.Settings.Temperature != nil {
			temp := *rs.Settings.Temperature
			base.Temperature = &temp
		}
		res.ThinkingCaller, res.ThinkingRegistry = in.Request.Thinking, rs.Settings.Thinking
		if asked = rs.Settings.Thinking; asked == core.ThinkingUnset {
			asked = in.Request.Thinking
		}
		if h.SessionID == "" {
			h.SessionID = in.Request.SessionID
		}
		req = &base
	}
	stopped := func(err error) *CallResult { // refused after resolution, before any attempt
		record(a.refusedRow(ctx, res, in, asked, err))
		res.Err = err
		return res
	}

	// 2. Prompt fill.
	if res.Prompt, err = a.p.Prompts.Fill(ctx, rs, req, in.Prompt); err != nil {
		return stopped(err)
	}
	if req != nil {
		res.ThinkingCaller = req.Thinking // the filler may set it; the registry still wins
		if rs.Settings.Thinking == core.ThinkingUnset {
			asked = req.Thinking
		}
		h.InputTokens, h.MaxTokens = inputTokens(req), req.MaxTokens
	}

	// 3. Response cache lookup. A stored answer is replayed to a stream as a stream.
	q := core.CacheQuery{CallID: res.CallID, Project: project, Tenant: in.Tenant, Resolved: rs, Request: req, Control: in.CacheControl}
	res.Cache = a.p.Cache.Lookup(ctx, q)
	switch {
	case res.Cache.Status == "":
		res.Cache.Status = core.CacheOff
	case res.Cache.Status == core.CacheHit && (req == nil || res.Cache.Response == nil):
		res.Cache.Status, res.Cache.Reason = core.CacheBypass, "not_servable"
	}
	if res.Cache.Status == core.CacheHit {
		hit := *res.Cache.Response
		hit.ID = "chatcmpl-" + res.CallID
		row := a.baseRow(res, in)
		row.Status, row.FinishReason, row.ThinkingAsked = "ok", hit.FinishReason, asked
		row.CacheHitOf, row.SavedUSD = res.Cache.SourceCallID, round9(res.Cache.SavedUSD)
		if in.Sink != nil {
			var err error
			firstChunkAt, err = replayStream(in.Sink, StreamStart{CallID: res.CallID, Resolved: rs, ResponseID: hit.ID,
				Trace: res.Trace, Cache: res.Cache, ThinkingCaller: res.ThinkingCaller, ThinkingRegistry: res.ThinkingRegistry},
				&hit, a.p.Clock.Now)
			if err != nil {
				row.Status, row.ErrorKind = "error", core.ErrCanceled
				res.Err = &core.VendorError{Kind: core.ErrCanceled, Message: "bobr: the caller went away"}
			}
		}
		row.LatencyMS = time.Since(t0).Milliseconds()
		record(row)
		res.Response = &hit
		return res
	}

	// 3a. max_input_tokens: a chat call leaves out of its route each entry whose limit its input estimate is over,
	// before the rate limits, the cache plan and the routers see the route, as a resolver leaves out an entry for a
	// static reason: the engine, a pool, a budget and the session pin see a shorter route. With no entry left, the
	// call is refused 400 context_length and nothing is sent. A call Do makes is checked by the chat request it
	// sends (ChatInput); for another type than chat, only at the entries that serve it through chat.
	sized, viaChat := req, false
	if sized == nil && in.ChatInput != nil {
		if viaChat = in.Type != core.TypeChat; inputLimited(rs.Model.Route, viaChat) {
			sized = in.ChatInput()
		}
	}
	if sized != nil {
		if route, out, n := leaveOut(rs.Model.Route, sized, viaChat); out != nil {
			cp := *rs
			cp.Model.Route = route
			rs, res.Resolved = &cp, &cp
			res.LeftOut, res.leftOut = out, leftOutNote(out, n)
			if !slices.ContainsFunc(route, func(t core.Tier) bool { return len(t.Vendors) > 0 }) {
				res.overInput = true
				return stopped(&core.VendorError{Kind: core.ErrContextLength,
					Message: fmt.Sprintf("bobr: the input is about %d tokens, over every route entry's max_input_tokens", n)})
			}
		}
	}

	// 3b. Rate limits: a gateway call the cache did not answer takes one request from each rate limit that counts
	// it, waiting its turn when one is full. Batch rows, the playground, evals and bobr's own catalog probe are not
	// counted. A live call is, on either lane: a flex-first call once, by whichever run reaches here first.
	if in.Source == core.SourceGateway && in.JobID == "" && !in.uncounted {
		take := a.p.RateLimiter.Take(ctx, core.RateLimitInput{Project: project, Snap: snap,
			Call: core.RateLimitCall{Group: rs.Group, Operation: rs.Operation, Model: rs.ModelName, Tenant: in.Tenant}})
		res.RateWait, res.RateLimit = take.Waited, take.Mark
		if take.Err != nil {
			return stopped(take.Err)
		}
		res.counted = true
		if in.rated != nil {
			in.rated(res.RateWait, res.RateLimit)
		}
	}

	// 4. Cache plan. The cache key is read after it: the plan may mark the prefix.
	var planDone func(core.Attempt)
	res.PlanID, planDone = a.p.Planner.Plan(ctx, core.PlanInput{CallID: res.CallID, Project: project,
		Tenant: in.Tenant, Entity: in.Entity, UnitKey: in.Unit, Resolved: rs}, req, &h)
	if req != nil {
		h.CacheKey = cacheKey(req)
	}

	// 5 and 6. Route and send through the adapter, admitting each attempt before it spends money. sent and resp
	// are the request and the answer of the attempt that just ran. callCtx is the call's own context: its
	// deadline and the caller's cancel, which a stream keeps after the router's deadline on the attempt is dropped.
	var sent *core.Request
	var resp, kept *core.Response
	var settle func(costUSD float64) // the admitted attempt's, until onAttempt reports it
	callCtx := ctx
	attempts, succeeded := 0, false
	send := func(ctx context.Context, t core.Target) core.Attempt {
		sent, resp, settle = nil, nil, nil
		att := core.Attempt{Target: t, StartedAt: a.p.Clock.Now()}
		do, maxTokens := in.Do, h.MaxTokens
		if do == nil {
			// The route entry shapes the request once per target: its max_tokens caps the call's, its reasoning
			// replaces the call's level, which its capabilities map (a vendor may accept other levels than the model
			// declares) and which steps down until its thinking budget fits under the max tokens. An explicit
			// setting of an eval candidate, a playground column or a climb wins over the entry's own.
			tr := base
			t.Route.Overridden(in.Override).Shape(&tr, asked, rs.Model.Capabilities, a.p.Thinking)
			sent, att.ThinkingSent, att.MaxTokens, maxTokens = &tr, tr.Thinking, tr.MaxTokens, tr.MaxTokens
			do = func(ctx context.Context, ad core.Adapter, t core.Target) (core.Usage, error) {
				out, err := ad.Chat(ctx, t, &tr)
				if out == nil {
					if err == nil {
						err = errors.New("the adapter returned no answer")
					}
					return core.Usage{}, err
				}
				if out.ID == "" {
					out.ID = "chatcmpl-" + res.CallID
				}
				resp = out
				return out.Usage, err
			}
			if in.Sink != nil {
				do = func(ctx context.Context, ad core.Adapter, t core.Target) (core.Usage, error) {
					out := a.sendStream(ctx, callCtx, ad, t, &tr, in.Sink, StreamStart{
						CallID: res.CallID, Resolved: rs, Vendor: t.Vendor, FellBack: attempts > 0,
						Trace: res.Trace, Cache: res.Cache, Budget: att.Budget,
						ThinkingCaller: res.ThinkingCaller, ThinkingRegistry: res.ThinkingRegistry,
						RateWait: res.RateWait, RateLimit: res.RateLimit,
					}, streamLimits{FirstToken: ms(in.FirstTokenMS), Idle: ms(in.IdleMS)})
					att.Committed, att.TTFT, resp = out.Committed, out.TTFT, out.Response
					if out.Committed {
						firstChunkAt = out.FirstChunkAt
					}
					if out.Err != nil {
						return out.Usage, out.Err
					}
					return out.Usage, nil // never a nil *core.VendorError inside an error
				}
			}
		}
		adm := a.p.Admitter.Admit(ctx, core.AdmitInput{CallID: res.CallID, Project: project, Tenant: in.Tenant,
			Entity: in.Entity, UnitKey: in.Unit, Run: in.Run, Resolved: rs, Target: t, Request: sent,
			InputTokens: h.InputTokens, MaxTokens: maxTokens, HoldFor: in.HoldFor})
		att.Budget = adm.Budget
		if adm.Refused != nil {
			if adm.Settle != nil { // a refused attempt spent nothing
				adm.Settle(0)
			}
			att.Err = adm.Refused // nothing was sent: no usage, no HTTP status
			return att
		}
		settle = adm.Settle
		start := time.Now()
		if firstSend.IsZero() {
			firstSend = start
		}
		// Also when the attempt panics: the router reports it as failed, and the call's overhead ends here.
		defer func() { lastEnd = time.Now() }()
		att.Usage, att.Err = a.attempt(ctx, snap, t, in.Hop, do)
		att.Usage, att.Err = a.boundUsage(rs.Model, t.Route, att.Usage, att.Err)
		att.Latency = time.Since(start)
		if in.Committed != nil && in.Committed() {
			att.Committed = true // the caller already has this attempt's answer
		}
		// A cut by the route's reserve says so here, not only in the router: a pool reads the attempt before it.
		att.Err = core.ReserveCut(ctx, att.Err, att.Committed)
		if att.Err != nil {
			att.HTTPStatus = att.Err.HTTPStatus
		} else {
			att.HTTPStatus = http.StatusOK
		}
		return att
	}

	// Price, settle, capture, then record one row per attempt.
	var last core.Attempt
	var answered core.CallRow // the row of the attempt that answered
	onAttempt := func(att core.Attempt) {
		attempts++
		ranWith := asked // the level the attempt ran with: its route entry's reasoning when set and not overridden
		if req != nil {
			ranWith = att.Target.Route.Overridden(in.Override).ThinkingFor(asked)
			res.lastSent = sent
		}
		row := a.attemptRow(res, in, attempts, att, ranWith)
		if att.MaxTokens > 0 { // for the attempt's span: the row does not store it
			if res.maxTokens == nil {
				res.maxTokens = map[string]int{}
			}
			res.maxTokens[row.ID] = att.MaxTokens
		}
		// Every attempt says how its JSON output request was sent, a failed or streamed one too.
		if sm, ok := core.AdapterAs[core.SchemaModer](a.p.Adapters[att.Target.Adapter]); ok && sent != nil {
			row.SchemaMode = sm.SchemaMode(sent, att.Target)
		}
		// A fast entry bills its own price only for an answer that says it ran fast, else the model's
		// (RouteVendor.BilledAs); its row then says why, with the fact speed standard.
		billed := att.Target.Route.BilledAs(att.Usage)
		if billed.Speed != att.Target.Route.Speed && hasUsage(att.Usage) {
			facts := maps.Clone(row.Usage.Facts)
			if facts == nil {
				facts = map[string]string{}
			}
			facts[core.FactSpeed] = core.SpeedStandard
			row.Usage.Facts = facts
		}
		// A failed attempt the vendor billed is priced too: the ledger records what was charged. An included price
		// is priced whatever the usage: it costs 0 as subscription, never unpriced.
		if hasUsage(att.Usage) || billed.PriceOf(rs.Model.Price).Included {
			cost, src := a.p.Pricer.Cost(rs.Model, billed, att.Usage)
			row.CostUSD, row.CostSource = round9(cost), src
			res.CostUSD = round9(res.CostUSD + row.CostUSD)
		}
		if settle != nil {
			settle(row.CostUSD)
			settle = nil
		}
		if att.Err == nil {
			succeeded = true
			if resp != nil {
				row.FinishReason, kept = resp.FinishReason, resp
				if resp.SchemaMode != "" {
					row.SchemaMode = resp.SchemaMode
				}
				if rs.CaptureOn() {
					reqJSON, _ := json.Marshal(sent)
					respJSON, _ := json.Marshal(resp)
					row.HasCapture = a.p.Capturer.Capture(ctx, row, reqJSON, respJSON)
				}
			} else if in.Capture != nil && rs.CaptureOn() {
				reqJSON, respJSON := in.Capture()
				row.HasCapture = a.p.Capturer.Capture(ctx, row, reqJSON, respJSON)
			}
			answered = row
		}
		record(row)
		res.Vendor, res.FellBack, res.Budget = att.Target.Vendor, attempts > 1, att.Budget
		res.accountRefused = att.Err != nil && att.Err.Account
		last = att
	}

	err = a.p.Router.Do(ctx, snap, rs, h, send, onAttempt)
	if settle != nil { // an admitted attempt the router never reported
		settle(0)
	}
	if err == nil && !succeeded {
		err = errors.New("the router reported success without an answer")
	}
	if err != nil && attempts == 0 {
		record(a.refusedRow(ctx, res, in, asked, err))
	}
	res.Err = err
	if err == nil {
		res.Response = kept
	}
	if planDone != nil {
		planDone(last)
	}
	if res.Cache.Status == core.CacheMiss || res.Cache.Status == core.CacheRefresh {
		a.p.Cache.Fill(q, res.Cache, res.Response, answered)
	}
	return res
}

// callTrace is a call's trace context: t when the caller sent a valid traceparent, else the call id
// without dashes as the trace id, sampled, with no parent and no state.
func callTrace(t core.TraceContext, callID string) core.TraceContext {
	if t.TraceID != "" {
		return t
	}
	return core.TraceContext{TraceID: strings.ReplaceAll(callID, "-", ""), Sampled: true}
}

// inputTokens is RouteHints.InputTokens: the bytes of the text parts of the system prompt and the
// messages, divided by 4.
func inputTokens(req *core.Request) int {
	n := 0
	count := func(parts []core.ContentPart) {
		for _, p := range parts {
			if p.Type == core.PartText {
				n += len(p.Text)
			}
		}
	}
	count(req.System)
	for _, m := range req.Messages {
		count(m.Content)
	}
	return n / 4
}

// inputEstimate is the input a route entry's max_input_tokens is checked against: the bytes of the text the vendor
// reads, divided by 4 and rounded up. It counts more than inputTokens, which budgets price with, so that a large
// tool result or tool list is not missed: every part's text, each tool call's name and arguments, each tool's name,
// description and schema, the response format's schema, and each request field bobr passes through (Extra). A part
// bobr carries only as it came (Raw, with no text, image or document URL) counts all its JSON bytes, such as a
// document with a text source, a search result or redacted thinking on /v1/messages, unless it is media sent as
// base64 (rawMedia). Media count nothing, as an image or a document URL does. Thinking text passed back from earlier
// turns counts, though some vendors drop it: an over-count, which only leaves out an entry sooner. It only adds
// lengths, so it costs one pass over the parts, one small decode of a raw document part, and one search of a raw
// part's bytes for a data URL.
func inputEstimate(req *core.Request) int {
	n := 0
	count := func(parts []core.ContentPart) {
		for _, p := range parts {
			n += len(p.Text)
			if p.Text == "" && p.ImageURL == "" && p.DocumentURL == "" && !rawMedia(p) {
				n += len(p.Raw)
			}
		}
	}
	count(req.System)
	for _, m := range req.Messages {
		count(m.Content)
		for _, tc := range m.ToolCalls {
			n += len(tc.Name) + len(tc.Arguments)
		}
	}
	for _, t := range req.Tools {
		n += len(t.Name) + len(t.Description) + len(t.Schema)
	}
	if rf := req.ResponseFormat; rf != nil {
		n += len(rf.Schema)
	}
	for _, v := range req.Extra {
		n += len(v)
	}
	return (n + 3) / 4
}

// rawMedia reports whether inputEstimate leaves out a part's Raw: an image, an input_audio, file, video_url,
// audio_url or input_video part (the last three of OpenAI-compatible vendors that take video and audio), a document
// whose source is base64, or any part that holds a base64 data URL (hasBase64DataURL). A vendor reads such media as
// far fewer tokens than its base64 bytes: 10 s of 16 kHz WAV is about 107,000 tokens by its bytes, against a few
// hundred at a vendor, and a 1 MiB PDF about 350,000, against a few thousand a page. Counting them would leave out
// every entry with a limit for an ordinary file.
func rawMedia(p core.ContentPart) bool {
	switch p.Type {
	case core.PartImage, "input_audio", "file", "video_url", "audio_url", "input_video":
		return true
	case core.PartDocument:
		var d struct {
			Source struct {
				Type string `json:"type"`
			} `json:"source"`
		}
		if json.Unmarshal(p.Raw, &d) == nil && d.Source.Type == "base64" {
			return true
		}
	}
	return hasBase64DataURL(p.Raw)
}

// hasBase64DataURL reports whether raw, a part's JSON, holds a string that is a base64 data URL: "data:", a media
// type of at most dataURLHead bytes with no quote or backslash, ";base64,", then the data. A data URL written inside
// a string's text has its quote escaped, so it is text and is not one. It searches raw once, with no decode.
func hasBase64DataURL(raw []byte) bool {
	const open = `"data:`
	for i := 0; ; {
		j := bytes.Index(raw[i:], []byte(open))
		if j < 0 {
			return false
		}
		j += i
		head := raw[j+len(open):]
		head = head[:min(len(head), dataURLHead)]
		if k := bytes.IndexByte(head, ','); k >= 0 && (j == 0 || raw[j-1] != '\\') &&
			bytes.HasSuffix(head[:k], []byte(";base64")) && !bytes.ContainsAny(head[:k], "\"\\") {
			return true
		}
		i = j + len(open)
	}
}

// dataURLHead is the longest media type, with its parameters, hasBase64DataURL reads before the comma of a data URL.
const dataURLHead = 256

// leaveOut is route without each entry whose max_input_tokens the input estimate of req is over
// (core.RouteVendor.OverInput), those entries, and the estimate. With viaChat, req is the chat request a call of
// another type sends through chat, and only the entries that serve it so (via chat) are checked. A tier left with no
// entry stays, empty and with no pool, so tier numbers hold; the slices are new, and route's are never written. With
// no entry over the estimate it is route itself and nil; with no checked entry that sets max_input_tokens it costs
// one nil check per entry, and the estimate is not made.
func leaveOut(route []core.Tier, req *core.Request, viaChat bool) (kept []core.Tier, out []core.RouteVendor, n int) {
	if !inputLimited(route, viaChat) {
		return route, nil, 0
	}
	n = inputEstimate(req)
	kept = make([]core.Tier, len(route))
	for i, t := range route {
		var vs []core.RouteVendor
		for _, rv := range t.Vendors {
			if inputChecked(rv, viaChat) && rv.OverInput(n) {
				out = append(out, rv)
			} else {
				vs = append(vs, rv)
			}
		}
		if len(vs) > 0 {
			kept[i] = core.Tier{Vendors: vs, Pool: t.Pool}
		}
	}
	if out == nil {
		return route, nil, n
	}
	return kept, out, n
}

// inputLimited reports whether an entry of route that leaveOut checks (inputChecked) sets max_input_tokens.
func inputLimited(route []core.Tier, viaChat bool) bool {
	for _, t := range route {
		for _, rv := range t.Vendors {
			if rv.MaxInputTokens != nil && inputChecked(rv, viaChat) {
				return true
			}
		}
	}
	return false
}

// inputChecked reports whether leaveOut checks rv: every entry for a chat call, else (viaChat) an entry that serves
// the call through chat.
func inputChecked(rv core.RouteVendor, viaChat bool) bool {
	return !viaChat || rv.Via == core.TypeChat
}

// leftOutNote is the rows' note (core.CallRow.LeftOut) on the entries out a call left out for an input estimate of
// n: each entry's vendor, vendor model, tenant key when it runs on one, and limit, cut to 500 characters.
func leftOutNote(out []core.RouteVendor, n int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "left out for an input of about %d tokens:", n)
	for i, rv := range out {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, " %s %s", rv.Vendor, rv.VendorModel)
		if rv.Credential != "" {
			fmt.Fprintf(&b, " on tenant key %s", rv.Credential)
		}
		fmt.Fprintf(&b, " (max_input_tokens %d)", *rv.MaxInputTokens)
	}
	return cutRunes(b.String(), 500)
}

// attempt makes one attempt at t through do: it finds the adapter, opens the
// key from the snapshot (the tenant key t's route entry names, which must be
// filed under t's vendor, else the vendor's own key), sets X-Bobr-Hop, and
// turns every failure into a *core.VendorError whose message never holds the
// key. The usage comes back with an error too, when the vendor billed an
// answer bobr refused.
func (a *API) attempt(ctx context.Context, snap *core.Snapshot, t core.Target, hop int,
	do func(ctx context.Context, ad core.Adapter, t core.Target) (core.Usage, error)) (core.Usage, *core.VendorError) {
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return core.Usage{}, &core.VendorError{Kind: core.ErrTimeout, Message: "timed out"}
		}
		return core.Usage{}, &core.VendorError{Kind: core.ErrCanceled, Message: "canceled"}
	}
	ad := a.p.Adapters[t.Adapter]
	if ad == nil {
		return core.Usage{}, &core.VendorError{Kind: core.ErrServer, Message: fmt.Sprintf("bobr: no %s adapter is built", t.Adapter)}
	}
	var key string
	if id := t.Route.Credential; id != "" { // tenancy: an entry on a tenant's key opens that key, never the vendor's
		if _, held := snap.TenantKeys[id]; held && !a.p.Registry.HoldsTenantKey(t.Project, id) {
			// Revoked since the call resolved, and this process knows it (a revoke here, a tenant key check, a poll):
			// nothing is sent on the key, and the route moves on as after any failed attempt.
			return core.Usage{}, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the tenant key was revoked"}
		}
		tk, err := a.tenantKey(snap, id)
		if err == nil && snap.TenantKeys[id].Vendor != t.Vendor {
			err = errors.New("the tenant key belongs to another vendor") // a key goes only to its own vendor
		}
		if err != nil {
			// The id is enough: the error is left out, so no byte of the key can reach the log.
			a.p.Log.Warn("tenant key not readable", "project", t.Project, "vendor", t.Vendor, "key_id", id)
			return core.Usage{}, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the tenant key could not be read"}
		}
		key = tk
	} else {
		vk, err := a.vendorKey(snap, t.Vendor)
		if err != nil {
			a.p.Log.Warn("vendor key not readable", "project", t.Project, "vendor", t.Vendor, "err", err)
			return core.Usage{}, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor key could not be read"}
		}
		key = vk
	}
	t.APIKey = key
	headers := maps.Clone(t.Headers)
	if headers == nil {
		headers = map[string]string{}
	}
	headers[core.HeaderHop] = strconv.Itoa(hop + 1)
	if send := t.Route.Send; send != nil { // tenancy: the fields of a "request" privacy claim the call relies on
		for k, v := range send.Headers {
			if !strings.EqualFold(k, core.HeaderHop) && !strings.EqualFold(k, t.KeyHeader) {
				headers[k] = v
			}
		}
		t.ExtraBody = send.Body
	}
	t.Headers = headers

	usage, err := do(ctx, ad, t)
	if err == nil {
		return usage, nil
	}
	var ve *core.VendorError
	if !errors.As(err, &ve) {
		ve = &core.VendorError{Kind: core.ErrServer, Message: "bobr: " + err.Error()}
	}
	scrubbed := *ve
	scrubbed.Message = redact.Text(ve.Message, key)
	// A vendor's 4xx to a fast entry declines its speed: the route moves on to its next tier (core.DeclineSpeed).
	return usage, core.DeclineSpeed(t.Route, &scrubbed)
}

// vendorKey returns the plaintext key of a vendor, opened from the snapshot's sealed secrets:
// "" when the vendor names no key_ref or no secret has that name.
func (a *API) vendorKey(snap *core.Snapshot, vendor string) (string, error) {
	keyRef := snap.Vendors[vendor].KeyRef
	sealed, ok := snap.Secrets[keyRef]
	if keyRef == "" || !ok {
		return "", nil
	}
	plain, err := a.p.Box.Open(sealed, secretbox.SecretAAD(snap.Project, keyRef))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// tenantKey opens the tenant key id from the snapshot. It never logs or returns the key in an error.
// The associated data binds the sealed value to its row: the project, the key's tenant and vendor, and its id.
// It is an error when the snapshot holds no live key with that id, when no tenant key box is set, and when
// the sealed value does not open or opens empty.
func (a *API) tenantKey(snap *core.Snapshot, id string) (string, error) {
	k, ok := snap.TenantKeys[id]
	switch {
	case !ok:
		return "", errors.New("the snapshot holds no live tenant key with that id")
	case a.p.TenantKeyBox == nil:
		return "", errors.New("no tenant key box is set")
	}
	plain, err := a.p.TenantKeyBox.Open(k.Sealed, secretbox.TenantKeyAAD(snap.Project, k.Tenant, k.Vendor, k.ID))
	if err != nil || len(plain) == 0 {
		return "", errors.New("the sealed tenant key did not open")
	}
	return string(plain), nil
}

// cacheKey is RouteHints.CacheKey for a chat request: its prompt_cache_key, else the hex SHA-256 of the
// tools, system and messages up to and including the last part with a cache hint; "" when nothing is marked.
func cacheKey(req *core.Request) string {
	if req.PromptCacheKey != "" {
		return req.PromptCacheKey
	}
	var prefix struct {
		Tools    []core.Tool        `json:"tools,omitempty"`
		System   []core.ContentPart `json:"system,omitempty"`
		Messages []core.Message     `json:"messages,omitempty"`
	}
	marked := false
	// Walk backwards: the first hint found is the last one of the request, and everything before it is the prefix.
	for i := len(req.Messages) - 1; i >= 0 && !marked; i-- {
		for j := len(req.Messages[i].Content) - 1; j >= 0; j-- {
			if req.Messages[i].Content[j].Cache != nil {
				last := req.Messages[i]
				last.Content = last.Content[:j+1]
				prefix.Tools, prefix.System = req.Tools, req.System
				prefix.Messages = append(append([]core.Message{}, req.Messages[:i]...), last)
				marked = true
				break
			}
		}
	}
	for j := len(req.System) - 1; j >= 0 && !marked; j-- {
		if req.System[j].Cache != nil {
			prefix.Tools, prefix.System, marked = req.Tools, req.System[:j+1], true
		}
	}
	for j := len(req.Tools) - 1; j >= 0 && !marked; j-- {
		if req.Tools[j].Cache != nil {
			prefix.Tools, marked = req.Tools[:j+1], true
		}
	}
	if !marked {
		return ""
	}
	b, _ := json.Marshal(prefix)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// hasUsage reports whether the vendor billed anything for an attempt.
func hasUsage(u core.Usage) bool {
	return u.InputTokens != 0 || u.CacheReadTokens != 0 || u.CacheWriteTokens != 0 || u.CacheWriteLongTokens != 0 ||
		u.ReasoningTokens != 0 || u.OutputTokens != 0 || u.Units != 0 || u.VendorCostUSD != nil
}

// boundUsage checks an attempt's usage before the route sees the attempt. A usage that prices to
// ledger.MaxUSD or more (or to NaN) is the vendor's bad output: its row could not be stored and a budget would
// be charged with it. It is dropped, so the attempt costs nothing, and an attempt that answered fails as
// bad_output, so the route moves on to the next vendor. A failed attempt keeps its own error.
func (a *API) boundUsage(model core.ModelSpec, rv core.RouteVendor, u core.Usage, verr *core.VendorError) (core.Usage, *core.VendorError) {
	if !hasUsage(u) {
		return u, verr
	}
	cost, _ := a.p.Pricer.Cost(model, rv, u)
	if round9(cost) < ledger.MaxUSD { // NaN is not
		return u, verr
	}
	if verr == nil {
		verr = &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: http.StatusOK,
			Message: fmt.Sprintf("bobr: the vendor's usage prices to %g USD, more than the ledger stores", cost)}
	}
	return core.Usage{}, verr
}

// maxDeadlineMS is the largest deadline a call takes, in milliseconds, from a header or the native body.
const maxDeadlineMS = 600000

// ms is n milliseconds.
func ms(n int64) time.Duration { return time.Duration(n) * time.Millisecond }

// maxCallField is the most bytes a caller's X-Bobr-* value or model name may have.
const maxCallField = 256

// plainText reports whether v is at most limit bytes of valid UTF-8 with no control characters.
func plainText(v string, limit int) bool {
	return len(v) <= limit && utf8.ValidString(v) && !strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// checkCallInput refuses a call whose X-Bobr-* values, model name or job id are over 256 bytes, are not
// valid UTF-8 or hold control characters; an in-process call whose call id is not a UUID, whose attempt
// base is outside 0 to 100 or whose lane is unknown; dimensions outside 0 to 65536; a deadline that is not a
// whole number from 1 to 600000 (0 is none), or a reserve that is not one from 0 to 600000; a pick that is not
// a model name or alias, with an optional @level; and one that has passed through too many gateways. It empties
// each field it refuses, so the refused row never stores it, and the call id with a refused attempt base, so the
// refused row never takes an id an earlier run holds. The error wraps core.ErrInvalid, or is errHops.
func checkCallInput(in *CallInput) error {
	var err error
	refuse := func(format string, args ...any) {
		if err == nil {
			err = core.Errorf(core.ErrInvalid, format, args...)
		}
	}
	for _, f := range []struct {
		name  string
		value *string
	}{
		{core.HeaderOperation, &in.Operation}, {core.HeaderTenant, &in.Tenant}, {core.HeaderEntity, &in.Entity},
		{core.HeaderUnit, &in.Unit}, {core.HeaderSession, &in.Session}, {"model", &in.Model},
		{core.HeaderRun, &in.Run}, {core.HeaderPrompt, &in.Prompt}, {"job id", &in.JobID},
		{core.HeaderVariant, &in.Variant}, {core.HeaderPick, &in.Pick},
	} {
		if !plainText(*f.value, maxCallField) {
			*f.value = ""
			refuse("%s must be at most %d bytes of valid UTF-8, with no control characters", f.name, maxCallField)
		}
	}
	if in.Pick != "" && !core.ValidModelRef(in.Pick) { // tenancy: a bad pick is refused, never ignored
		in.Pick = ""
		refuse("%s must be a model name or alias", core.HeaderPick)
	}
	if in.CallID != "" && !core.ValidID(in.CallID) {
		in.CallID = ""
		refuse("call id must be a UUID")
	}
	if in.AttemptBase < 0 || in.AttemptBase > maxAttemptBase {
		in.AttemptBase, in.CallID = 0, ""
		refuse("attempt base must be from 0 to %d", maxAttemptBase)
	}
	if in.Dimensions < 0 || in.Dimensions > maxEmbedDimensions {
		in.Dimensions = 0
		refuse("dimensions must be from 0 to %d", maxEmbedDimensions)
	}
	for _, f := range []struct {
		name  string
		value *int64
	}{
		{core.HeaderDeadline, &in.DeadlineMS}, {core.HeaderFirstTokenDeadline, &in.FirstTokenMS}, {core.HeaderIdleDeadline, &in.IdleMS},
	} {
		if *f.value < 0 || *f.value > maxDeadlineMS {
			*f.value = 0
			refuse("%s must be a whole number from 1 to %d", f.name, maxDeadlineMS)
		}
	}
	if r := in.ReserveMS; r != nil && (*r < 0 || *r > core.MaxReserveMS) {
		in.ReserveMS = nil
		refuse("%s must be a whole number from 0 to %d", core.HeaderReserve, core.MaxReserveMS)
	}
	if in.Attempts != 0 && in.Attempts != 1 {
		in.Attempts = 0
		refuse("%s must be 1", core.HeaderAttempts)
	}
	switch in.Lane {
	case "", core.LaneSync, core.LaneFlex, core.LaneBatch:
	default:
		in.Lane = ""
		refuse("lane must be sync, flex or batch")
	}
	if _, perr := core.ParsePrivacy(in.Privacy); perr != nil { // tenancy: a bad requirement is refused, never ignored
		in.Privacy = ""
		if err == nil {
			err = perr
		}
	}
	if tbErr := checkTenantBound(in); err == nil { // tenancy: it always runs, so the row keeps the key's tenant
		err = tbErr
	}
	if err == nil && in.Hop > maxHops {
		err = errHops
	}
	return err
}

// baseRow is what every row of the call shares. It never holds a Target, which holds the key, or any request or response text.
func (a *API) baseRow(res *CallResult, in CallInput) core.CallRow {
	typ := in.Type
	if typ == "" {
		typ = core.TypeChat
	}
	row := core.CallRow{
		ID: res.CallID, CallID: res.CallID, Attempt: in.AttemptBase + 1, Project: in.Principal.Project, StartedAt: a.p.Clock.Now(),
		Operation: in.Operation, Type: typ, Model: in.Model, CostSource: core.CostNone,
		CacheStatus: cmp.Or(res.Cache.Status, core.CacheOff), CacheReason: res.Cache.Reason, CachePlanID: res.PlanID,
		PromptName: res.Prompt.Name, PromptVersion: res.Prompt.Version, ThinkingCaller: res.ThinkingCaller,
		Tenant: in.Tenant, Entity: in.Entity, UnitKey: in.Unit, Trusted: true, Source: cmp.Or(in.Source, core.SourceGateway),
		Run: in.Run, Lane: cmp.Or(in.Lane, core.LaneSync), JobID: in.JobID, Payer: core.PayerOperator,
		TraceID: res.Trace.TraceID, ParentSpanID: res.Trace.ParentID, SessionID: in.Session, Caller: in.Principal.Name,
		Dimensions: in.Dimensions, Variant: in.Variant, VariantForced: in.Variant != "", Stream: in.Sink != nil,
		LeftOut: res.leftOut,
	}
	if in.AttemptBase > 0 {
		row.ID = core.NewID() // an earlier run wrote the row whose id is the call id
	}
	if rs := res.Resolved; rs != nil {
		row.Operation, row.Group, row.Variant, row.Type = rs.Operation, rs.Group, rs.Variant, rs.Type
		row.Model, row.ModelVersion, row.ConfigHash, row.Sensitive = rs.ModelName, rs.ModelVersion, rs.ConfigHash, rs.Sensitive
		row.Experiment, row.Family, row.CatalogModel = rs.Experiment, rs.Model.Family, rs.Model.Catalog
		row.Privacy = rs.Privacy.String() // tenancy
		row.Picked = rs.Picked            // tenancy: the model picked; "" for none
	}
	return row
}

// refusedRow is the one row of a call refused before any vendor attempt. Its error kind is canceled when
// the request was canceled, whatever it was doing; a *core.Refusal's own kind; bad_request when the call itself
// is wrong (an error wrapping core.ErrInvalid or core.ErrNotFound, or too many hops); a vendor error's own kind; and
// server_error for anything else, such as a registry that could not be loaded.
func (a *API) refusedRow(ctx context.Context, res *CallResult, in CallInput, asked core.ThinkingLevel, err error) core.CallRow {
	row := a.baseRow(res, in)
	row.Status, row.ThinkingAsked = "refused", asked
	var ve *core.VendorError
	var rf *core.Refusal
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		row.ErrorKind = core.ErrCanceled
	case errors.As(err, &rf): // tenancy: a refusal names its own kind
		row.ErrorKind = rf.Kind
	case errors.Is(err, core.ErrInvalid), errors.Is(err, core.ErrNotFound), errors.Is(err, errHops):
		row.ErrorKind = core.ErrBadRequest
	case errors.As(err, &ve):
		row.ErrorKind = ve.Kind
	default:
		row.ErrorKind = core.ErrServer
	}
	if !row.Sensitive {
		row.ErrorMessage = cutRunes(err.Error(), 500)
	}
	var pu *core.PrivacyUnmet
	if errors.As(err, &pu) { // tenancy: the refusal carries the requirement, since res.Resolved is nil
		row.Privacy = pu.Need
	}
	return row
}

// refusedGroup is the group on the row of a call refused before it resolved: the group resolution gives,
// which is the operation's own group when the registry holds it, and unsorted for an operation the gateway
// has not seen, a call that names none, or a registry that could not be read.
func refusedGroup(snap *core.Snapshot, operation string) string {
	if snap != nil && operation != "" {
		if op, ok := snap.Operations[operation]; ok {
			return op.Group
		}
	}
	return core.UnsortedGroup
}

// refuse answers a call refused after the key check and before the pipeline: a call id, one refused row,
// the call headers, x-should-retry and the error. Every call route answers such a refusal through it, so
// every answer after the key check carries X-Bobr-Call-Id and leaves a row. The row's error kind is
// limited for code "limited" (answered with Retry-After: 1), canceled for code "canceled", server_error
// for another status of 500 or more, and bad_request for the rest. msg must be bobr's own words, never
// request text. The observer hears about the call, with its one row.
func (a *API) refuse(w http.ResponseWriter, f ErrorFormat, in CallInput, status int, code, msg string) {
	startedAt := a.p.Clock.Now()
	callID := core.NewID()
	res := &CallResult{CallID: callID, Trace: callTrace(in.Trace, callID)}
	_ = checkCallInput(&in) // only to empty a field the row must not store
	res.Attempts = in.Attempts == 1
	row := a.baseRow(res, in)
	row.Status, row.ErrorKind, row.HTTPStatus, row.ErrorMessage = "refused", core.ErrBadRequest, 0, cutRunes(msg, 500)
	retry := "false"
	switch {
	case code == string(core.ErrLimited):
		row.ErrorKind, retry = core.ErrLimited, "true"
		w.Header().Set("Retry-After", "1")
	case code == string(core.ErrCanceled):
		row.ErrorKind = core.ErrCanceled
	case status >= http.StatusInternalServerError:
		row.ErrorKind = core.ErrServer
	}
	a.p.Ledger.Record(row)
	res.Rows = []core.CallRow{row}
	a.p.Observer.CallEnded(core.CallEnd{CallID: callID, Project: in.Principal.Project, Trace: res.Trace,
		StartedAt: startedAt, EndedAt: a.p.Clock.Now(), Rows: res.Rows})
	setCallHeaders(w, res)
	w.Header().Set(core.HeaderShouldRetry, retry)
	writeError(w, f, status, code, msg)
}

// attemptRow is the row of the n-th attempt (1-based). A failed attempt has status error, or refused when its
// adapter refused it before sending anything (core.VendorError.NotSent).
func (a *API) attemptRow(res *CallResult, in CallInput, n int, att core.Attempt, asked core.ThinkingLevel) core.CallRow {
	row := a.baseRow(res, in)
	if n > 1 {
		row.ID = core.NewID()
	}
	if !att.StartedAt.IsZero() {
		row.StartedAt = att.StartedAt
	}
	row.Attempt, row.FellBack, row.Tier = in.AttemptBase+n, n > 1, att.Target.Tier
	row.Vendor, row.VendorModel = att.Target.Vendor, att.Target.VendorModel
	row.Status, row.HTTPStatus, row.Usage = "ok", att.HTTPStatus, att.Usage
	row.LatencyMS, row.ThinkingAsked, row.ThinkingSent = att.Latency.Milliseconds(), asked, att.ThinkingSent
	row.TTFTMS = att.TTFT.Milliseconds()
	row.PrivacyMet = res.Resolved != nil && res.Resolved.Privacy != nil // tenancy: only entries that meet it are left
	row.Payer, row.TenantKeyID = core.PayerOf(att.Target.Route)         // tenancy: whose key the attempt went out with
	if m := att.Budget; m != nil {
		row.BudgetAction, row.BudgetName = m.Action, m.Budget
	}
	if e := att.Err; e != nil {
		row.Status, row.ErrorKind = "error", e.Kind
		if e.NotSent { // the adapter refused the call as asked before sending it: no vendor answered, so nothing failed
			row.Status, row.PrivacyMet = "refused", false
		}
		if e.Declined != "" { // the vendor does not take a field the caller set: the fact keeps it out of a gone streak
			facts := maps.Clone(row.Usage.Facts)
			if facts == nil {
				facts = map[string]string{}
			}
			facts[core.FactDeclined] = e.Declined
			row.Usage.Facts = facts
		}
		if e.HTTPStatus != 0 {
			row.HTTPStatus = e.HTTPStatus
		}
		// A vendor's error text (it answered: an HTTP status) may quote the request, so it is kept only where the
		// call's text may be. bobr's own errors (a gate or budget refusal, a timeout, a network error) have none.
		// A skip or cut by the route's reserve_ms, or a cut by its first_answer_ms, carries bobr's fixed text alone,
		// so even a sensitive row keeps it: it is the only thing that tells the cut from the vendor's own timeout.
		vendorText := e.HTTPStatus != 0
		if e.Reserve || e.FirstAnswer || !row.Sensitive && (!vendorText || res.Resolved == nil || res.Resolved.CaptureOn()) {
			row.ErrorMessage = cutRunes(e.Message, 500)
		}
	}
	return row
}

// callInputFrom reads the principal, the X-Bobr-* request headers and the W3C trace context into a CallInput
// (Request, Model, Type and Do left empty).
func callInputFrom(r *http.Request) CallInput {
	h := func(name string) string { return strings.TrimSpace(r.Header.Get(name)) }
	hop, _ := strconv.Atoi(h(core.HeaderHop)) // not a number counts as 0
	return CallInput{
		Principal: principal(r), Operation: h(core.HeaderOperation), Tenant: h(core.HeaderTenant),
		Entity: h(core.HeaderEntity), Unit: h(core.HeaderUnit), Session: h(core.HeaderSession), Hop: max(0, hop),
		Run: h(core.HeaderRun), Prompt: h(core.HeaderPrompt), Variant: h(core.HeaderVariant),
		CacheControl: core.ParseCacheControl(h(core.HeaderCacheControl)),
		Trace:        core.ParseTraceParent(h(core.HeaderTraceParent), h(core.HeaderTraceState)),
		DeadlineMS:   deadlineHeader(h(core.HeaderDeadline)),
		FirstTokenMS: deadlineHeader(h(core.HeaderFirstTokenDeadline)),
		IdleMS:       deadlineHeader(h(core.HeaderIdleDeadline)),
		ReserveMS:    reserveHeader(h(core.HeaderReserve)),
		Attempts:     attemptsHeader(h(core.HeaderAttempts)),
		Privacy:      h(core.HeaderPrivacy), // tenancy
		Pick:         h(core.HeaderPick),    // tenancy
	}
}

// deadlineHeader is a deadline header's value: 0 when absent, the number when it is a whole number from
// 1 to 600000, else -1.
func deadlineHeader(v string) int64 {
	if v == "" {
		return 0
	}
	if strings.ContainsFunc(v, func(r rune) bool { return r < '0' || r > '9' }) {
		return -1
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 1 || n > maxDeadlineMS {
		return -1
	}
	return n
}

// reserveHeader is X-Bobr-Reserve-Ms's value: nil when absent, the number when it is a whole number from 0 to
// 600000, else -1.
func reserveHeader(v string) *int64 {
	if v == "" {
		return nil
	}
	n := int64(0)
	if strings.Trim(v, "0") != "" {
		n = deadlineHeader(v)
	}
	return &n
}

// attemptsHeader is X-Bobr-Attempts's value: 0 when absent, 1 for "1", else -1.
func attemptsHeader(v string) int {
	switch v {
	case "":
		return 0
	case "1":
		return 1
	}
	return -1
}

// attemptsValue is the X-Bobr-Attempts encoding of rows: the base64url, without padding, of the JSON array
// nativeAttempts makes of them, in attempt order. It holds no text of the call, and no vendor message. "" when the
// rows cannot be written as JSON, so the header is left out and the answer goes on.
func attemptsValue(rows []core.CallRow) string {
	b, err := json.Marshal(nativeAttempts(rows))
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// maxAttemptsHeader is the most bytes the X-Bobr-Attempts answer header's value takes: about four attempts. A
// proxy keeps every answer header in one buffer, 4 KiB by default in nginx, and answers 502 without bobr's call id
// when they pass it; an SDK reads that 502 as the gateway down and calls the vendor itself, so a call that
// succeeded would be billed twice. 2048 bytes leave the rest of that buffer to bobr's other headers.
const maxAttemptsHeader = 2048

// attemptsAnswer is the X-Bobr-Attempts answer header for rows: attemptsValue of the newest rows whose value fits in
// maxAttemptsHeader bytes, so the attempt that answered or failed last stays whenever it fits alone. It lists none
// when even that one does not fit. X-Bobr-Attempts-Total says how many there were, and GET /admin/v1/calls/{id}
// lists them all.
func attemptsAnswer(rows []core.CallRow) string {
	size, kept := len("[]"), 0
	for _, a := range slices.Backward(nativeAttempts(rows)) {
		b, err := json.Marshal(a)
		if err != nil {
			return ""
		}
		next := size + len(b)
		if kept > 0 {
			next++ // the comma before it
		}
		if base64.RawURLEncoding.EncodedLen(next) > maxAttemptsHeader {
			break
		}
		size, kept = next, kept+1
	}
	return attemptsValue(rows[len(rows)-kept:])
}

// setCallHeaders writes the X-Bobr-* response headers for res: the call id, the vendor, the model and
// the variant, the cache status (with its reason, and its age on a hit), the cost, fell-back, the last
// attempt's budget mark, the trace id, bobr's overhead, the rate limit's wait and mark, the thinking override,
// every attempt when the call asked for them (X-Bobr-Attempts) and the last attempt's payer.
// The error answer's own headers (Retry-After, x-should-retry) come from writeCallError and refuse.
func setCallHeaders(w http.ResponseWriter, res *CallResult) {
	h := w.Header()
	h.Set(core.HeaderCallID, res.CallID)
	if res.Vendor != "" {
		h.Set(core.HeaderVendor, res.Vendor)
	}
	if res.Resolved != nil {
		h.Set(core.HeaderModel, res.Resolved.ModelName)
		h.Set(core.HeaderVariant, res.Resolved.Variant)
		if p := res.Resolved.Privacy; !p.Empty() { // tenancy: the requirement the call ran with
			h.Set(core.HeaderPrivacy, p.String())
		}
	}
	h.Set(core.HeaderCache, string(cmp.Or(res.Cache.Status, core.CacheOff)))
	if res.Cache.Reason != "" {
		h.Set(core.HeaderCacheReason, res.Cache.Reason)
	}
	if res.Cache.Status == core.CacheHit && !res.Cache.StoredAt.IsZero() {
		h.Set(core.HeaderCacheAge, strconv.FormatInt(max(0, int64(time.Since(res.Cache.StoredAt)/time.Second)), 10))
	}
	h.Set(core.HeaderCost, strconv.FormatFloat(res.CostUSD, 'f', -1, 64))
	if res.FellBack {
		h.Set(core.HeaderFellBack, "true")
	}
	if res.Budget != nil {
		h.Set(core.HeaderBudget, core.FormatBudgetHeader(res.Budget))
	}
	if res.Trace.TraceID != "" {
		h.Set(core.HeaderTraceID, res.Trace.TraceID)
	}
	h.Set(core.HeaderOverheadMS, strconv.FormatInt(res.Overhead.Milliseconds(), 10))
	setRateHeaders(h, res.RateWait, res.RateLimit)
	if v := thinkingOverride(res.ThinkingCaller, res.ThinkingRegistry); v != "" {
		h.Set(core.HeaderThinkingOverride, v)
	}
	// The attempts, on success and on error alike; a call refused before any vendor has its one refused row. The
	// newest that fit in maxAttemptsHeader, and the count of them all. A streamed answer leaves both out, as it does
	// the payer, below: sseSink.Begin's CallResult never sets Attempts.
	if res.Attempts {
		if v := attemptsAnswer(res.Rows); v != "" {
			h.Set(core.HeaderAttempts, v)
		}
		h.Set(core.HeaderAttemptsTotal, strconv.Itoa(len(res.Rows)))
	}
	// tenancy: who paid for the last attempt. A streamed answer leaves it out: sseSink.Begin in chat_stream.go
	// builds its CallResult from stream state, with no rows, and its headers go out before any attempt ends. A
	// stream that never began answers as a call that is not streamed, after its attempts, and carries it.
	if n := len(res.Rows); n > 0 && res.Rows[n-1].Vendor != "" {
		h.Set(core.HeaderPayer, res.Rows[n-1].Payer)
	}
}

// setRateHeaders sets X-Bobr-Rate-Wait when the call waited for a rate limit and X-Bobr-Rate-Limit when one acted
// on it, on every call answer and on a realtime socket's 101.
func setRateHeaders(h http.Header, wait time.Duration, mark *core.RateLimitMark) {
	if wait > 0 {
		h.Set(core.HeaderRateWait, strconv.FormatInt(wait.Milliseconds(), 10))
	}
	if mark != nil {
		h.Set(core.HeaderRateLimit, core.FormatRateLimitHeader(mark))
	}
}

// thinkingOverride is the X-Bobr-Thinking-Override value, "caller=<level>, registry=<level>", when the
// registry set a level and the request asked a different one; "" otherwise.
func thinkingOverride(caller, registry core.ThinkingLevel) string {
	if caller == core.ThinkingUnset || registry == core.ThinkingUnset || caller == registry {
		return ""
	}
	return "caller=" + string(caller) + ", registry=" + string(registry)
}

func round9(usd float64) float64 { return math.Round(usd*1e9) / 1e9 }

// cutRunes returns s cut to its first n runes.
func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
