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

// The thinking_level kind: a stored setting that asks for a thinking level its model does not take. The list is
// thinking.Mismatches, the read behind GET /admin/v1/thinking/mismatches; this file only turns its rows into items.

func init() {
	addCollector(core.InboxThinkingLevel, thinkingLevelCollector)
}

// tlKinds are the objects thinking.FromObjects reads.
var tlKinds = []core.Kind{core.KindSettings, core.KindGroup, core.KindOperation, core.KindOverride, core.KindModel, core.KindFamily}

// thinkingLevelCollector answers one item per setting, model and level; an operation's variants that ask for the
// same level of the same model fold into one item. Key thinking_level:<operation>:<model>:<level>, or
// thinking_level:override/<override>:<model>:<level> (no name holds a /, so the two never collide).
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
		seen := map[string]bool{}
		for _, m := range thinking.Mismatches(thinking.FromObjects(objs)) {
			holder, title := m.Name, m.Name
			if m.Kind == core.KindOverride {
				holder, title = "override/"+m.Name, "The override "+m.Name
			}
			id := fmt.Sprintf("%s:%s:%s:%s", core.InboxThinkingLevel, holder, m.Resolved, m.Level)
			if seen[id] {
				continue // another variant of the same operation, model and level
			}
			seen[id] = true
			subject := core.InboxRef{Kind: string(m.Kind), Name: m.Name}
			touches := []core.InboxRef{subject, {Kind: string(core.KindModel), Name: m.Resolved}}
			if m.Family != "" {
				touches = append(touches, core.InboxRef{Kind: string(core.KindFamily), Name: m.Family})
			}
			// The change that made it mismatched: the setting's, the model's, or the family's move to that model.
			created := updated[string(m.Kind)+"/"+m.Name]
			for _, key := range []string{string(core.KindModel) + "/" + m.Resolved, string(core.KindFamily) + "/" + m.Family} {
				if t := updated[key]; t.After(created) {
					created = t
				}
			}
			out = append(out, core.InboxItem{ID: id, Kind: core.InboxThinkingLevel,
				Title:   fmt.Sprintf("%s asks for thinking level %s, which %s does not take.%s", title, m.Level, m.Resolved, tlSentText(m.Sent)),
				Subject: subject, Touches: touches, Actions: []string{core.InboxActFixLevels, core.InboxActDismiss}, Model: m.Resolved,
				CreatedAt: created})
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
