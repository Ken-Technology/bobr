// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"context"
	"encoding/json"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Trial runs: the playground and the eval runner run a call with a prompt the operation does not bind.

type draftKey struct{}

// WithDraft returns ctx carrying p, a loaded version (Load) or an unsaved draft (LoadDraft). The fill step uses
// it in place of the call's bound prompt, and the call's rows carry its name and version, 0 for a draft.
//
// It reaches every chat call made on the returned context or one derived from it, not only the trial call: a
// judge or any other call made on it would fill p too. Put it on the trial call's context alone.
func WithDraft(ctx context.Context, p *core.ResolvedPrompt) context.Context {
	return context.WithValue(ctx, draftKey{}, p)
}

// draftFrom is the prompt WithDraft put on ctx; nil for none.
func draftFrom(ctx context.Context) *core.ResolvedPrompt {
	p, _ := ctx.Value(draftKey{}).(*core.ResolvedPrompt)
	return p
}

// LoadDraft validates an unsaved spec, expands it against the project's prompts in st as the snapshot does,
// and returns it as prompt name, version 0. An invalid spec is an error wrapping core.ErrInvalid.
func LoadDraft(ctx context.Context, st core.Store, project, name string, spec core.PromptSpec) (*core.ResolvedPrompt, error) {
	if !core.ValidPromptName(name) {
		return nil, core.Errorf(core.ErrInvalid, "%q is not a prompt name: segments of a-z, 0-9, '.', '_' and '-' joined by /", name)
	}
	b, err := json.Marshal(spec)
	if err != nil {
		return nil, core.Errorf(core.ErrInvalid, "the draft does not encode as JSON: %v", err)
	}
	// DecodeSpec validates as a write does, and stores line endings as \n.
	v, err := core.DecodeSpec(core.KindPrompt, b)
	if err != nil {
		return nil, core.Errorf(core.ErrInvalid, "%s", err.Error())
	}
	s, err := loadState(ctx, st, project, nil)
	if err != nil {
		return nil, err
	}
	draft := *v.(*core.PromptSpec)
	// The versions the draft's includes pin, which no held version may name.
	if err := s.read(ctx, s.includeVersions(draft)); err != nil {
		return nil, err
	}
	return s.resolve(name, 0, draft)
}
