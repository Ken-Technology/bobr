// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// The Warmer step. A vendor's prompt cache discounts input it has seen recently, and a batch API honours it on a
// best-effort basis. Just before a vendor batch is submitted, one normal call per prompt prefix that many of its
// rows share goes to the chunk's vendor with max_tokens 1, so the vendor writes its cache before the batch reads
// it. Only the cache hints the rows carry mark a prefix: bobr adds none. A warm call is a ledger row of the job on
// lane sync that belongs to no row, plus a warmed event; it is not in the job's totals, which count the rows'
// attempts. A failed warm changes nothing: the submit goes on.

// Package-level so tests can shorten them.
var (
	warmWait     = 15 * time.Second // the most a chunk's warms hold up its submit
	warmParallel = 4                // warm calls at once per chunk
)

const (
	warmMinRows     = 50 // a prefix shared by at least 50 rows of the chunk
	warmEventWait   = 5 * time.Second
	eventWarmed     = "warmed"
	warmStatusOK    = "ok"
	warmStatusError = "error"
)

// prefixWarm sends one max_tokens 1 call per hinted prefix that 50 or more rows of a vendor batch share, to the
// chunk's vendor, just before the submit.
type prefixWarm struct{}

func init() { registerStep(func(s *Steps, _ Deps) { s.Warmer = prefixWarm{} }) }

// warmGroup is the rows of a chunk that share one hinted prefix.
type warmGroup struct {
	first int // the index of its first item, in the order given
	rows  int
}

// warmDetail is a warmed event's detail. It never holds request text.
type warmDetail struct {
	CallID    string `json:"call_id"` // "" when no call was made
	Vendor    string `json:"vendor"`
	Status    string `json:"status"`     // ok or error
	ErrorKind string `json:"error_kind"` // the vendor error's kind; "" when the call succeeded or failed before a vendor
}

func (prefixWarm) Warm(ctx context.Context, t *Tick, job *core.BatchJob, ch *core.BatchChunk, rows []core.BatchRow, items []core.BatchItem) {
	groups := warmGroups(items)
	if len(groups) == 0 {
		return
	}
	// Without the chunk's model no other vendor can be excluded, and a warm must never reach one: none is sent.
	snap, err := t.registry().Snapshot(job.Project)
	if err != nil {
		t.log().Warn("batch: no warm call, the registry was not read", "job", job.ID, "chunk", ch.ID, "err", err)
		return
	}
	model, ok := snap.Models[ch.Model]
	if !ok {
		return
	}
	excluded := otherSyncVendors(model.Route, ch.Vendor)
	bySeq := rowsBySeq(rows, len(items))

	wctx, cancel := context.WithTimeout(ctx, warmWait)
	defer cancel()
	slots := make(chan struct{}, warmParallel)
	var wg sync.WaitGroup
	for _, g := range groups {
		select {
		case slots <- struct{}{}:
		case <-wctx.Done(): // the time is up: the warms not started are not sent
		}
		if wctx.Err() != nil {
			break
		}
		row, ok := rowOf(rows, bySeq, items, g.first)
		if !ok {
			<-slots
			continue
		}
		wg.Go(func() {
			defer func() {
				// A panic in a warm (an adapter tripping on a vendor's answer) ends that warm only, never the
				// process: the submit goes on, as after any failed warm.
				if recover() != nil { // the stack only: the value might hold row text
					t.log().Warn("batch: a warm call panicked", "job", job.ID, "chunk", ch.ID, "stack", string(debug.Stack()))
				}
				<-slots
			}()
			warmOne(ctx, wctx, t, job, ch, snap, excluded, g, items[g.first], row)
		})
	}
	wg.Wait()
}

// warmGroups groups the chat items by hinted prefix and keeps the groups of warmMinRows rows or more, largest
// first, ties by their first item's index.
func warmGroups(items []core.BatchItem) []warmGroup {
	at := map[string]int{} // a prefix's index in groups
	var groups []warmGroup
	for i, it := range items {
		if it.Request == nil || it.Type != core.TypeChat {
			continue
		}
		k := hintedPrefix(it.Request)
		if k == "" {
			continue
		}
		j, ok := at[k]
		if !ok {
			j = len(groups)
			at[k] = j
			groups = append(groups, warmGroup{first: i})
		}
		groups[j].rows++
	}
	groups = slices.DeleteFunc(groups, func(g warmGroup) bool { return g.rows < warmMinRows })
	slices.SortFunc(groups, func(a, b warmGroup) int { return cmp.Or(cmp.Compare(b.rows, a.rows), cmp.Compare(a.first, b.first)) })
	return groups
}

// otherSyncVendors are the targets (vendor@sync) of every sync entry in route of a vendor other than vendor, each
// once: a warm's route hint drops them, so a warm never falls back to a vendor whose cache the batch will not read.
func otherSyncVendors(route []core.Tier, vendor string) []string {
	var out []string
	for _, tier := range route {
		for _, rv := range tier.Vendors {
			k := core.TargetKey{Vendor: rv.Vendor, Lane: core.LaneSync}.String()
			if rv.LaneOf() == core.LaneSync && rv.Vendor != vendor && !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	return out
}

// rowsBySeq indexes rows by sequence number when they are not one per item; nil when they are.
func rowsBySeq(rows []core.BatchRow, items int) map[int64]core.BatchRow {
	if len(rows) == items {
		return nil
	}
	out := make(map[int64]core.BatchRow, len(rows))
	for _, r := range rows {
		out[r.Seq] = r
	}
	return out
}

// rowOf is the row of items[i]: rows[i] when rows are one per item, else the row whose sequence number its custom
// id holds.
func rowOf(rows []core.BatchRow, bySeq map[int64]core.BatchRow, items []core.BatchItem, i int) (core.BatchRow, bool) {
	if bySeq == nil {
		return rows[i], true
	}
	seq, _, ok := parseCustomID(items[i].CustomID)
	if !ok {
		return core.BatchRow{}, false
	}
	r, ok := bySeq[seq]
	return r, ok
}

// warmOne sends one warm call for group g, whose first item is it and whose row is row, under wctx, then appends
// its warmed event under a context of its own, so the event is written even when wctx ended or the call panicked.
func warmOne(ctx, wctx context.Context, t *Tick, job *core.BatchJob, ch *core.BatchChunk, snap *core.Snapshot,
	excluded []string, g warmGroup, it core.BatchItem, row core.BatchRow) {
	d := warmDetail{Status: warmStatusError} // what the event says unless the call returns
	defer func() {
		ectx, cancel := context.WithTimeout(context.WithoutCancel(ctx), warmEventWait)
		defer cancel()
		t.event(ectx, job.ID, eventWarmed, g.rows, d, ch.ID)
	}()
	variant, err := warmVariant(wctx, t, job, snap, ch, row)
	if err != nil {
		d.ErrorKind = vendorErrorKind(err)
		return
	}
	// The prepared request whole, as the batch line sends it, so the prefix bytes are the same. Thinking goes off:
	// Anthropic refuses a thinking budget at or above max_tokens. A request that asks for none keeps asking for
	// none, as a model with no thinking control may refuse an explicit "off".
	req := *it.Request
	req.MaxTokens = 1
	if req.Thinking != core.ThinkingUnset {
		req.Thinking = core.ThinkingNone
	}
	in := api.CallInput{
		Principal: core.Principal{Project: job.Project, Name: job.CreatedBy, Kind: job.CreatedByKind, Role: core.RoleCall},
		Operation: job.Operation,
		// The entity, unit and privacy requirement go with the tenant so the call resolves as the row's group does;
		// Variant pins the variant its batch line runs.
		Tenant: row.Tenant, Entity: row.Entity, Unit: row.Unit, Privacy: row.Privacy,
		Type: core.TypeChat,
		// Through Do, not Request: Call applies the registry's max_tokens to a request it is given, which would
		// replace the 1, and the response cache never answers or stores a call with no request.
		Do: func(ctx context.Context, ad core.Adapter, tg core.Target) (core.Usage, error) {
			r := req // a copy per attempt
			resp, err := ad.Chat(ctx, tg, &r)
			if resp != nil {
				return resp.Usage, err
			}
			if err == nil {
				err = errors.New("the adapter returned no answer")
			}
			return core.Usage{}, err
		},
		// The prepared request's input, for each sync entry's max_input_tokens: a chunk vendor's entry the prompt is
		// over is left out, so with the other vendors excluded the warm sends nothing and fails context_length.
		InputSize: api.ChatInputSize(&req),
		Lane:      core.LaneSync,
		JobID:     job.ID,
		CallID:    core.NewID(),
		Variant:   variant,
	}
	d.CallID = in.CallID
	res := t.API.Call(WithRouteHint(registry.WithoutRegistering(wctx), ch.Vendor, excluded), in)

	d = warmDetail{CallID: res.CallID, Vendor: res.Vendor, Status: warmStatusOK}
	if res.Err != nil {
		d.Status, d.ErrorKind = warmStatusError, vendorErrorKind(res.Err)
		// The vendor answered, billed the call and wrote its cache; the one token only cut its answer short
		// (reasoning took it, or a response format had no room). The warm did its work: the kind says the rest.
		if d.ErrorKind == string(core.ErrEmptyOutput) || d.ErrorKind == string(core.ErrBadOutput) {
			d.Status = warmStatusOK
		}
	}
}

// warmVariant is the variant the warm runs: the one the row's group runs on the chunk's model, as its batch line
// was prepared (groups.of in prepare.go), so a row with no unit, whose call would draw its variant anew, never
// warms another model, whose vendors the route hint does not exclude. "" when the operation has no variants:
// nothing is drawn.
func warmVariant(ctx context.Context, t *Tick, job *core.BatchJob, snap *core.Snapshot, ch *core.BatchChunk,
	row core.BatchRow) (string, error) {
	if len(snap.Operations[job.Operation].Variants) == 0 {
		return "", nil
	}
	res, err := newGroups(t, job, snap, ch.Model).of(ctx, row)
	if err != nil {
		return "", err
	}
	return res.Variant, nil
}

// vendorErrorKind is the kind of err when it is a *core.VendorError or a *core.Refusal, else "".
func vendorErrorKind(err error) string {
	var ve *core.VendorError
	var rf *core.Refusal
	switch {
	case errors.As(err, &ve):
		return string(ve.Kind)
	case errors.As(err, &rf): // a refusal before any vendor: the rate limit at entry of every entry left is full
		return string(rf.Kind)
	}
	return ""
}

// hintedPrefix is the key of the prompt prefix a request's cache hints mark: sha256 hex of the JSON of the tools,
// the system parts and the messages up to and including the last part that carries a cache hint. "" when no part
// carries one. It walks the request as cacheKey in internal/api/call.go does, without the PromptCacheKey branch: a
// copy, since call.go is a foundation file and the function is not exported.
func hintedPrefix(r *core.Request) string {
	var prefix struct {
		Tools    []core.Tool        `json:"tools,omitempty"`
		System   []core.ContentPart `json:"system,omitempty"`
		Messages []core.Message     `json:"messages,omitempty"`
	}
	marked := false
	// Walk backwards: the first hint found is the last one of the request, and everything before it is the prefix.
	for i := len(r.Messages) - 1; i >= 0 && !marked; i-- {
		for j := len(r.Messages[i].Content) - 1; j >= 0; j-- {
			if r.Messages[i].Content[j].Cache != nil {
				last := r.Messages[i]
				last.Content = last.Content[:j+1]
				prefix.Tools, prefix.System = r.Tools, r.System
				prefix.Messages = append(append([]core.Message{}, r.Messages[:i]...), last)
				marked = true
				break
			}
		}
	}
	for j := len(r.System) - 1; j >= 0 && !marked; j-- {
		if r.System[j].Cache != nil {
			prefix.Tools, prefix.System, marked = r.Tools, r.System[:j+1], true
		}
	}
	for j := len(r.Tools) - 1; j >= 0 && !marked; j-- {
		if r.Tools[j].Cache != nil {
			prefix.Tools, marked = r.Tools[:j+1], true
		}
	}
	if !marked {
		return ""
	}
	b, _ := json.Marshal(prefix)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
