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
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// The gateway generator: candidates variant, stable and settings call the suite's operation through
// the gateway in process, with the run's tag, source eval and the response cache off.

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
		Tenant: meta.Tenant, Entity: meta.Entity, UnitKey: meta.Unit,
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

// ConfigHash is the config hash of the call the item would make. A candidate that does not resolve,
// such as an unknown variant, answers "": its output is never reused, and Generate reports the error.
func (g gatewayGenerator) ConfigHash(ctx context.Context, x *Exec, it *Item) (string, error) {
	variant, err := g.variant(ctx, x, it)
	if errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrInvalid) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	rs, err := resolve(ctx, x, it, variant, it.Candidate.Override)
	if errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrInvalid) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return rs.ConfigHash, nil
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
	run := x.Run
	req := it.Case.Input
	meta := it.Case.Meta
	start := time.Now()
	res := x.Caller.Call(ctx, api.CallInput{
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
