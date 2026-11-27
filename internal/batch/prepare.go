// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"encoding/json"
	"errors"
	"maps"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// Preparing a row: its request made ready for a vendor batch by the same rules (*api.API).Call applies to a live
// request, in the same order.

// msgPromptFill is the error of a row whose prompt fill failed. It is fixed text: a filler's error may quote
// the row's variables.
const msgPromptFill = "the operation's prompt could not be filled for the row"

// prepared is one row ready for a vendor batch.
type prepared struct {
	Row           core.BatchRow
	Item          core.BatchItem // CustomID customID(seq, attempts+1)
	Attempt       int
	ThinkingAsked core.ThinkingLevel
	ThinkingSent  core.ThinkingLevel
	Prompt        core.PromptUse
}

// prepareRow opens the row's text and prepares it as Call prepares a request for target t, less the caller's
// identity fields (identityFields), which never go to a vendor batch. A failure answers a RowFailure (kind
// bad_request) and, for a prompt fill error, refused true; its message never holds the row's text.
func prepareRow(ctx context.Context, tk *Tick, job *core.BatchJob, res *core.Resolved, t core.Target, row core.BatchRow) (p prepared, fail *RowFailure, refused bool) {
	key := core.TargetKey{Vendor: t.Vendor, VendorModel: t.VendorModel, Lane: core.LaneBatch}
	failed := func(msg string) *RowFailure {
		r := row
		r.Request = nil // the Outcome step never needs the text
		return &RowFailure{Row: r, Target: key, Kind: core.ErrBadRequest, Message: msg}
	}
	text, err := tk.Env.OpenText(job.ID, row.ID, row.Request)
	if err != nil || text.Request == nil && text.Embed == nil {
		return p, failed(msgRowNotOpened), false
	}
	p = prepared{Row: row, Attempt: row.Attempts + 1}
	id := customID(row.Seq, p.Attempt)
	if text.Request == nil {
		p.Item = core.BatchItem{CustomID: id, Type: core.TypeEmbedding, Embed: text.Embed} // sent as it is
		return p, nil, false
	}

	// The registry wins over the request: Call's rules, in Call's order.
	req := *text.Request
	req.Extra = withoutIdentity(req.Extra)
	if res.Settings.MaxTokens > 0 {
		req.MaxTokens = res.Settings.MaxTokens
	}
	if res.Settings.Temperature != nil {
		temp := *res.Settings.Temperature
		req.Temperature = &temp
	}
	asked := res.Settings.Thinking
	if asked == core.ThinkingUnset {
		asked = req.Thinking
	}
	if p.Prompt, err = tk.Parts.Prompts.Fill(ctx, res, &req, ""); err != nil {
		tk.log().Debug("batch: a row's prompt fill failed", "job", job.ID, "row", row.ID, "class", errClass(err))
		return prepared{}, failed(msgPromptFill), true
	}
	if res.Settings.Thinking == core.ThinkingUnset {
		asked = req.Thinking // the filler may set it; the registry still wins
	}
	caps := res.Model.Capabilities
	if t.Route.Capabilities != nil {
		caps = *t.Route.Capabilities
	}
	req.Thinking = tk.Parts.Thinking.Map(caps, asked)
	p.ThinkingAsked, p.ThinkingSent = asked, req.Thinking
	p.Item = core.BatchItem{CustomID: id, Type: core.TypeChat, Request: &req}
	return p, nil, false
}

// identityFields are the request fields in which a caller names its end user or its own records. The vendor keeps
// a batch's lines for its batch window, so they stay in bobr, as the caller's custom_id, tenant and entity do; a
// live call still sends them.
var identityFields = []string{"user", "metadata", "safety_identifier"}

// withoutIdentity is extra without identityFields. extra itself is not changed.
func withoutIdentity(extra map[string]json.RawMessage) map[string]json.RawMessage {
	var out map[string]json.RawMessage
	for _, k := range identityFields {
		if _, ok := extra[k]; !ok {
			continue
		}
		if out == nil {
			out = maps.Clone(extra)
		}
		delete(out, k)
	}
	if out == nil {
		return extra
	}
	return out
}

// errClass names an error by its class only, for a log line: a prompt filler's text may quote row variables.
func errClass(err error) string {
	switch {
	case errors.Is(err, core.ErrNotFound):
		return "not_found"
	case errors.Is(err, core.ErrInvalid):
		return "invalid"
	}
	return "other"
}

// msgConfigChanged is the error of a row whose group no longer resolves to the model its chunk was planned on.
const msgConfigChanged = "the row's config changed after it was planned"

// groups resolves each (tenant, entity, unit) group of a chunk's rows once, for one round, on the chunk's model.
type groups struct {
	tk    *Tick
	job   *core.BatchJob
	snap  *core.Snapshot
	model string // the chunk's
	res   map[groupKey]*core.Resolved
	errs  map[groupKey]error
}

func newGroups(tk *Tick, job *core.BatchJob, snap *core.Snapshot, model string) *groups {
	return &groups{tk: tk, job: job, snap: snap, model: model, res: map[groupKey]*core.Resolved{}, errs: map[groupKey]error{}}
}

// of is the resolve of the row's group on the chunk's model; its error never holds row text. A resolve draws its
// variant anew for rows with no unit, so a draw may pick a variant on another model than the plan's: the group
// then runs the operation's first live variant on the chunk's model, keeping the draw's experiment, and a group
// with none fails with msgConfigChanged. So a row is prepared, admitted and recorded as the model the vendor runs.
func (g *groups) of(ctx context.Context, r core.BatchRow) (*core.Resolved, error) {
	k := groupKey{r.Tenant, r.Entity, r.Unit}
	if res, ok := g.res[k]; ok {
		return res, nil
	}
	if err, ok := g.errs[k]; ok {
		return nil, err
	}
	res, err := resolveGroup(ctx, g.tk, g.job, g.snap, k)
	if err == nil && res.ModelName != g.model {
		res, err = g.onModel(ctx, k, res)
	}
	if err != nil {
		g.errs[k] = err
		return nil, err
	}
	g.res[k] = res
	return res, nil
}

// onModel is the group's resolve under the operation's first live variant, other than the drawn one, that runs
// the chunk's model, with the draw's experiment.
func (g *groups) onModel(ctx context.Context, k groupKey, drawn *core.Resolved) (*core.Resolved, error) {
	op := g.snap.Operations[g.job.Operation]
	for _, v := range op.Variants {
		if v.Weight <= 0 || v.Name == drawn.Variant {
			continue
		}
		in := core.ResolveInput{Project: g.job.Project, Operation: g.job.Operation, Type: opType(op), Tenant: k.Tenant,
			Entity: k.Entity, UnitKey: k.Unit, Variant: v.Name}
		res, err := g.tk.Parts.Resolver.Resolve(registry.WithoutRegistering(ctx), g.snap, in)
		if err == nil && res.ModelName == g.model {
			res.Experiment = drawn.Experiment // a named variant leaves the experiment's draw: the row is still in it
			return res, nil
		}
	}
	return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: msgConfigChanged}
}
