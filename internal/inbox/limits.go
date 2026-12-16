// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Apply limits: a limits_change item's changes, written onto its model's capabilities in one audited write.

func init() {
	addAction(core.InboxActApplyLimits, []string{core.InboxOpen}, core.InboxApplied, applyLimits)
}

// applyLimits writes each of the item's changes (context_window, max_output_tokens, tools, json_schema) onto the
// capabilities of the item's model as it is now, in one audited write (write: pinned to the version read, by the
// caller). With no note it says "apply the new limits of <model> (from the inbox)". A field it cannot write, or a
// value that does not parse, is invalid and writes nothing.
func applyLimits(ctx context.Context, d Deps, it core.InboxItem, in ActInput) (ActDone, error) {
	if it.Model == "" || len(it.Changes) == 0 {
		return ActDone{}, core.Errorf(core.ErrConflict, "inbox item %q names no model or no change", it.ID)
	}
	obj, err := d.Store.GetObject(ctx, in.Project, core.KindModel, it.Model)
	if errors.Is(err, core.ErrNotFound) {
		return ActDone{}, core.Errorf(core.ErrConflict, "model %s no longer exists; dismiss the item instead", it.Model)
	}
	if err != nil {
		return ActDone{}, err
	}
	var m core.ModelSpec
	if err := json.Unmarshal(obj.Spec, &m); err != nil {
		return ActDone{}, core.Errorf(core.ErrUnreadable, "model %s does not decode: %v", it.Model, err)
	}
	for _, c := range it.Changes {
		if err := setLimit(&m.Capabilities, c); err != nil {
			return ActDone{}, err
		}
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return ActDone{}, err
	}
	chs, err := write(ctx, d, in, core.PutObject{Kind: core.KindModel, Name: it.Model, Spec: raw,
		Reason: cmp.Or(in.Reason, "apply the new limits of "+it.Model+" (from the inbox)")}, obj)
	return ActDone{Changes: chs}, err
}

// setLimit sets the field of one change on c to its after value.
func setLimit(c *core.Capabilities, ch core.InboxChange) error {
	switch ch.Field {
	case "context_window", "max_output_tokens":
		n, err := strconv.Atoi(ch.After)
		if err != nil || n <= 0 {
			return core.Errorf(core.ErrInvalid, "apply limits: %s %q is not a token count above 0", ch.Field, ch.After)
		}
		if ch.Field == "context_window" {
			c.ContextWindow = n
		} else {
			c.MaxOutputTokens = n
		}
	case "tools", "json_schema":
		if ch.After != "true" && ch.After != "false" {
			return core.Errorf(core.ErrInvalid, "apply limits: %s %q is not true or false", ch.Field, ch.After)
		}
		b := ch.After == "true"
		if ch.Field == "tools" {
			c.Tools = b
		} else {
			c.JSONSchema = b
		}
	default:
		return core.Errorf(core.ErrInvalid, "apply limits cannot change %s", ch.Field)
	}
	return nil
}
