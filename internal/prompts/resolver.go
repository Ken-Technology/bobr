// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// Resolver puts the bound prompt of a chat call into its resolved config.
type Resolver struct{ inner core.Resolver }

// NewResolver wraps inner. The registry argument is the one the wire line passes; the snapshot comes with each
// Resolve call, so it is not kept.
func NewResolver(inner core.Resolver, _ *registry.Memory) *Resolver {
	return &Resolver{inner: inner}
}

// Resolve calls the resolver it wraps. For a chat call it sets PromptLatest from the snapshot and, when the merged
// settings bind a prompt the snapshot holds, puts that prompt into Prompt and hashes the config again, so a label
// move changes the hash. A call of another type, or an error, comes back as the inner resolver gave it. A bound
// prompt the snapshot lacks leaves Prompt nil: the fill step refuses the call. PromptFromOverride says whether the
// binding is the call's own (in.Override).
func (r *Resolver) Resolve(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	res, err := r.inner.Resolve(ctx, snap, in)
	if err != nil || res == nil || res.Type != core.TypeChat {
		return res, err
	}
	res.PromptLatest = snap.PromptLatest
	res.PromptFromOverride = in.Override != nil && in.Override.Prompt != nil // merged last, so it is the binding
	if res.Settings.Prompt != nil {
		if p := snap.Prompt(*res.Settings.Prompt); p != nil {
			res.Prompt = p
			res.ConfigHash = registry.ConfigHash(res)
		}
	}
	return res, nil
}
