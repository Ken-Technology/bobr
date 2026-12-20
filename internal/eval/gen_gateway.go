// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync"
	"time"
	"weak"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/prompts"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// The gateway generator: candidates variant, stable and settings call the suite's operation through
// the gateway in process, with the run's tag, source eval and the response cache off. A candidate whose
// settings bind a prompt brings that prompt itself, as the playground does: the snapshot holds only
// labelled, newest and pinned versions, so the run reads the version from the store (prompts.Load) and
// puts it on its generation calls (prompts.WithDraft).

func init() {
	for _, kind := range []string{core.CandidateVariant, core.CandidateStable, core.CandidateSettings} {
		RegisterGenerator(kind, gatewayGenerator{})
	}
	RegisterStartCheck(settingsFiles)
}

type gatewayGenerator struct{}

// resolve resolves the suite's operation for an item as the gateway would, through every resolver
// wrapper, registering nothing.
func resolve(ctx context.Context, x *Exec, it *Item, variant string, override *core.Settings) (*core.Resolved, error) {
	a := x.Svc.API()
	if a == nil {
		return nil, errNotBound
	}
	suite := x.Run.Specs.Suite
	if suite == nil {
		return nil, fmt.Errorf("run %s has no suite", x.Run.ID)
	}
	parts := a.Parts()
	snap, err := parts.Registry.Snapshot(x.Run.Project)
	if err != nil {
		return nil, err
	}
	meta := it.Case.Meta
	return parts.Resolver.Resolve(registry.WithoutRegistering(ctx), snap, core.ResolveInput{
		Project: x.Run.Project, Operation: suite.Operation, Type: core.TypeChat,
		Tenant: meta.Tenant, Caller: RunPrincipal(x.Run).Name, Entity: meta.Entity, UnitKey: meta.Unit,
		Variant: variant, Fallback: variant == "", Override: override,
	})
}

// variant answers the variant an item's candidate calls: a variant candidate's own, else the stable one.
func (gatewayGenerator) variant(ctx context.Context, x *Exec, it *Item) (string, error) {
	if it.Candidate.Kind == core.CandidateVariant {
		return it.Candidate.Variant, nil
	}
	rs, err := resolve(ctx, x, it, "", nil)
	if err != nil {
		return "", err
	}
	return rs.Variant, nil
}

// resolved answers the config the item's call would run with: the variant it calls, the candidate's override,
// and the prompt its own settings bind, with the config hash over that prompt. Errors come as the resolver or the
// prompt read answered them. ConfigHash and describe both read it, so what a run keeps of a side is what its
// results' config hash covers.
func (g gatewayGenerator) resolved(ctx context.Context, x *Exec, it *Item) (*core.Resolved, error) {
	variant, err := g.variant(ctx, x, it)
	if err != nil {
		return nil, err
	}
	rs, err := resolve(ctx, x, it, variant, it.Candidate.Override)
	if err != nil {
		return nil, err
	}
	p, err := candidatePrompt(ctx, x, it)
	if err != nil {
		return nil, err
	}
	if p != nil && rs.Type == core.TypeChat {
		// The prompt the call fills, which the snapshot may not hold: the hash covers its expanded text.
		rs.Prompt = p
		rs.ConfigHash = registry.ConfigHash(rs)
	}
	return rs, nil
}

// ConfigHash is the config hash of the call the item would make. A candidate that does not resolve,
// such as an unknown variant, answers "": its output is never reused, and Generate reports the error.
func (g gatewayGenerator) ConfigHash(ctx context.Context, x *Exec, it *Item) (string, error) {
	rs, err := g.resolved(ctx, x, it)
	if errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrInvalid) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return rs.ConfigHash, nil
}

// candidatePrompt answers the prompt an item's candidate binds in its own settings, read from the store and
// expanded once per execution of the run (a failed read is tried again by the next item); nil when the candidate
// binds none. A prompt, label or version that does not exist is an error wrapping core.ErrNotFound.
func candidatePrompt(ctx context.Context, x *Exec, it *Item) (*core.ResolvedPrompt, error) {
	o := it.Candidate.Override
	if o == nil || o.Prompt == nil {
		return nil, nil
	}
	ref := *o.Prompt
	return execOnce(x, "prompt:"+core.PromptKey(ref), func() (*core.ResolvedPrompt, error) {
		return prompts.Load(ctx, x.Svc.store, x.Run.Project, ref)
	})
}

// Generate makes the item's call through the gateway as the run's creator with role change.
func (g gatewayGenerator) Generate(ctx context.Context, x *Exec, it *Item) (Generation, error) {
	if x.Caller == nil {
		return Generation{}, errNotBound
	}
	if x.Run.Specs.Suite == nil {
		return Generation{}, fmt.Errorf("run %s has no suite", x.Run.ID)
	}
	variant, err := g.variant(ctx, x, it)
	if err != nil {
		if kind := errorKind(err); kind != "error" {
			return Generation{ErrorKind: kind}, nil
		}
		return Generation{}, err
	}
	p, err := candidatePrompt(ctx, x, it)
	if err != nil {
		if kind := errorKind(err); kind != "error" {
			return Generation{ErrorKind: kind}, nil
		}
		return Generation{}, err
	}
	callCtx := ctx
	if p != nil {
		// On the generation call only: WithDraft reaches every chat call made on the context, and a judge
		// must keep its own prompt.
		callCtx = prompts.WithDraft(ctx, p)
	}
	run := x.Run
	req := it.Case.Input
	meta := it.Case.Meta
	start := time.Now()
	res := x.Caller.Call(callCtx, api.CallInput{
		Principal: RunPrincipal(run), Operation: run.Specs.Suite.Operation,
		Tenant: meta.Tenant, Entity: meta.Entity, Unit: meta.Unit, Request: &req,
		Run: run.ID, Source: core.SourceEval, CacheControl: core.CacheControl{NoCache: true, NoStore: true},
		Variant: variant, Override: callOverride(it),
	})
	return Generation{
		Output: res.Response, GenCallID: res.CallID, CostUSD: res.CostUSD, LatencyMS: time.Since(start).Milliseconds(),
		ErrorKind: errorKind(res.Err), Budget: res.Budget, NoStore: res.Resolved != nil && res.Resolved.Sensitive,
	}, nil
}

// execValues holds what an execution of a run builds, such as a file: candidate's snapshot or a candidate's
// prompt. The key holds the Exec weakly, and the entry goes once the Exec is collected, so a resumed run builds
// it again.
var execValues sync.Map // execKey -> *execValue

type execKey struct {
	x   weak.Pointer[Exec]
	key string
}

type execValue struct {
	mu sync.Mutex
	v  any  // what the first build that succeeded answered
	ok bool // whether one has
}

// execOnce answers what build answers for key, and keeps the first value it builds for the rest of the run's
// execution. A failed build is not kept: the next caller builds again.
func execOnce[T any](x *Exec, key string, build func() (T, error)) (T, error) {
	k := execKey{weak.Make(x), key}
	v, loaded := execValues.LoadOrStore(k, &execValue{})
	if !loaded {
		runtime.AddCleanup(x, func(k execKey) { execValues.Delete(k) }, k)
	}
	e := v.(*execValue)
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.ok {
		t, err := build()
		if err != nil {
			return t, err
		}
		e.v, e.ok = t, true
	}
	return e.v.(T), nil
}

// callOverride is the override of the item's call: the candidate's own, and for a held-out item a copy with
// capture off, so no capture of the call holds held-out case text for a key that may read captures but not
// held-out detail. Capture does not change the answer, so ConfigHash leaves it out and reuse is unchanged.
func callOverride(it *Item) *core.Settings {
	if it.Split != core.SplitHoldout {
		return it.Candidate.Override
	}
	var set core.Settings
	if it.Candidate.Override != nil {
		set = *it.Candidate.Override
	}
	off := false
	set.Capture = &off
	return &set
}

// errorKind is a call error's kind: "" for none, a vendor error's own kind, not_found and invalid for
// errors wrapping those, else error.
func errorKind(err error) string {
	var ve *core.VendorError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &ve):
		return string(ve.Kind)
	case errors.Is(err, core.ErrNotFound):
		return "not_found"
	case errors.Is(err, core.ErrInvalid):
		return "invalid"
	}
	return "error"
}

// settingsFiles makes the text of a settings:<file> candidate's file, which the request sent, its Override.
func settingsFiles(_ context.Context, x *Exec, _ core.Principal) error {
	for i := range x.Run.Candidates {
		c := &x.Run.Candidates[i]
		if c.Kind != core.CandidateSettings || c.File == "" {
			continue
		}
		text, ok := x.Files[c.File]
		if !ok {
			return core.Errorf(core.ErrInvalid, "candidate %s names file %s, which the request did not send", c.Raw, c.File)
		}
		var set core.Settings
		dec := json.NewDecoder(bytes.NewReader([]byte(text)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&set); err != nil {
			return core.Errorf(core.ErrInvalid, "candidate %s: file %s is not settings JSON: %v", c.Raw, c.File, err)
		}
		if _, err := dec.Token(); err != io.EOF {
			return core.Errorf(core.ErrInvalid, "candidate %s: file %s holds more than one JSON value", c.Raw, c.File)
		}
		if err := core.ValidateSettings(set); err != nil {
			return core.Errorf(core.ErrInvalid, "candidate %s: file %s: %v", c.Raw, c.File, err)
		}
		c.Override = &set
	}
	return nil
}
