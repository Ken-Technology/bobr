// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"

	"github.com/Ken-Technology/bobr/internal/core"
)

// canonicalNames turns the call's model and pick into model names: an alias becomes its model, and an "@<level>"
// suffix sets the request's thinking level when the request names none (the model's suffix first, then the
// pick's). in.Request is copied, never changed. A name nothing holds stays as it is. The model is rewritten before
// the pick is read, so a refused row still records the model when only the pick is bad.
func canonicalNames(snap *core.Snapshot, in *CallInput) error {
	var levels [2]core.ThinkingLevel
	for i, name := range []*string{&in.Model, &in.Pick} {
		if *name == "" {
			continue
		}
		model, level, err := snap.CanonicalModel(*name)
		if err != nil {
			return err
		}
		*name, levels[i] = model, level
	}
	if level := cmp.Or(levels[0], levels[1]); level != core.ThinkingUnset && in.Request != nil && in.Request.Thinking == core.ThinkingUnset {
		r := *in.Request
		r.Thinking = level
		in.Request = &r
	}
	return nil
}
