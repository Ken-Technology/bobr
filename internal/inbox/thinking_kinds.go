// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/thinking"
)

// The thinking_level kind: a stored setting that asks for, or takes from above, a thinking level its model does not
// take. The list is thinking.Mismatches, the read behind GET /admin/v1/thinking/mismatches; this file only turns its
// rows into items.

func init() {
	addCollector(core.InboxThinkingLevel, thinkingLevelCollector)
}

// tlKinds are the objects thinking.FromObjects reads.
var tlKinds = []core.Kind{core.KindSettings, core.KindGroup, core.KindOperation, core.KindOverride, core.KindModel, core.KindFamily}

// thinkingLevelCollector answers one item per setting, model and level; an operation's variants that ask for the
// same level of the same model fold into one item. Key thinking_level:<operation>:<model>:<level>, or
// thinking_level:override/<override>:<model>:<level> (no name holds a /, so the two never collide). A level a setting
// only inherits raises no item on a model with no thinking control.
func thinkingLevelCollector(d Deps) Collector {
	return func(ctx context.Context, project string, now time.Time) ([]core.InboxItem, error) {
		var objs []core.Object
		updated := map[string]time.Time{} // "<kind>/<name>" -> updated_at
		for _, kind := range tlKinds {
			got, err := d.Store.ListObjects(ctx, project, kind)
			if err != nil {
				return nil, err
			}
			for _, o := range got {
				updated[string(o.Kind)+"/"+o.Name] = o.UpdatedAt
			}
			objs = append(objs, got...)
		}
		var out []core.InboxItem
		at := map[string]int{}               // id -> index in out
		asks := map[string]string{}          // id -> the title's first sentence
		sent := map[string][]thinking.Sent{} // id -> what every folded run's entries are sent, in run and route order
		for _, m := range thinking.Mismatches(thinking.FromObjects(objs)) {
			// A level the setting takes from above it says where it comes from, as thinking.Mismatch words it. A
			// variant taking its operation's level is the operation asking: that level is the operation's own. An item
			// says so only while every run it folds takes the level from above: one variant that sets it is the
			// operation asking.
			inherited := !m.OwnLevel && m.LevelFrom != ""
			// A level the setting only takes from above never reaches a model with no thinking control, and the setting
			// asks for nothing itself: no item (an embedding operation under project defaults that set a level). A model
			// whose only level is none still raises one: none is a level it takes.
			if inherited && len(m.Levels) == 0 {
				continue
			}
			holder, who := m.Name, m.Name
			if m.Kind == core.KindOverride {
				holder, who = "override/"+m.Name, "The override "+m.Name
			}
			id := fmt.Sprintf("%s:%s:%s:%s", core.InboxThinkingLevel, holder, m.Resolved, m.Level)
			i, ok := at[id]
			if ok && !inherited {
				asks[id] = fmt.Sprintf("%s asks for thinking level %s, which %s does not take.", who, m.Level, m.Resolved)
			}
			if !ok {
				i, at[id] = len(out), len(out)
				if inherited {
					asks[id] = fmt.Sprintf("%s takes thinking level %s from %s, which %s does not take.", who, m.Level, m.LevelFrom, m.Resolved)
				} else {
					asks[id] = fmt.Sprintf("%s asks for thinking level %s, which %s does not take.", who, m.Level, m.Resolved)
				}
				subject := core.InboxRef{Kind: string(m.Kind), Name: m.Name}
				out = append(out, core.InboxItem{ID: id, Kind: core.InboxThinkingLevel, Subject: subject,
					Touches: []core.InboxRef{subject, {Kind: string(core.KindModel), Name: m.Resolved}},
					Actions: []string{core.InboxActFixLevels, core.InboxActDismiss}, Model: m.Resolved,
					CreatedAt: updated[string(m.Kind)+"/"+m.Name]})
			}
			// Another variant of the same operation, model and level folds in: its family and what its calls are sent.
			it := &out[i]
			if fam := (core.InboxRef{Kind: string(core.KindFamily), Name: m.Family}); m.Family != "" && !slices.Contains(it.Touches, fam) {
				it.Touches = append(it.Touches, fam)
			}
			// The change that made it mismatched: the setting's, the model's, or the family's move to that model.
			for _, key := range []string{string(core.KindModel) + "/" + m.Resolved, string(core.KindFamily) + "/" + m.Family} {
				if t := updated[key]; t.After(it.CreatedAt) {
					it.CreatedAt = t
				}
			}
			sent[id] = append(sent[id], m.Sent...)
		}
		for i := range out {
			out[i].Title = asks[out[i].ID] + tlSentText(sent[out[i].ID])
		}
		return out, nil
	}
}

// tlSentText is what the vendors are sent instead, each level once in route order: " Calls are sent medium
// instead.", " Calls are sent medium or low instead."; "" when no route entry is sent anything.
func tlSentText(sent []thinking.Sent) string {
	var levels []string
	for _, s := range sent {
		level := string(s.Level)
		if level == "" {
			level = "no thinking level"
		}
		if !slices.Contains(levels, level) {
			levels = append(levels, level)
		}
	}
	if len(levels) == 0 {
		return ""
	}
	return " Calls are sent " + strings.Join(levels, " or ") + " instead."
}
