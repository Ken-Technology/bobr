// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	addText("model.retiring", renderRetiring)
	addText("model.gone", renderGone)
}

// renderRetiring is the text of a model.retiring notice, from its data, a retiringData. The first line stands
// alone as a title. Data that does not decode to a model is "model.retiring: <subject>".
func renderRetiring(n core.Notice) string {
	var d retiringData
	if err := json.Unmarshal(n.Data, &d); err != nil || d.Model == "" {
		return n.Type + ": " + n.Subject
	}
	var when string
	switch days := d.DaysLeft; {
	case days > 0:
		when = "retires in " + retirePlural(int64(days), "day")
	case days == 0:
		when = "retires today"
	default:
		when = "retired " + retirePlural(int64(-days), "day") + " ago"
	}
	where := d.Source
	if d.Catalog != "" && where != "" {
		where = d.Catalog + ", " + where
	} else if d.Catalog != "" {
		where = d.Catalog
	}
	line := fmt.Sprintf("%s %s, on %s", d.Model, when, d.RetiresAt)
	if where != "" {
		line += " (" + where + ")"
	}
	lines := []string{line + "."}

	if len(d.NamedBy) == 0 {
		lines = append(lines, "Named by: nothing in this project's registry.")
	} else {
		refs := make([]string, len(d.NamedBy))
		for i, r := range d.NamedBy {
			refs[i] = r.Kind + " " + r.Name
			if r.Calls != nil {
				spend := 0.0
				if r.SpendUSD != nil {
					spend = *r.SpendUSD
				}
				refs[i] += fmt.Sprintf(" (%s, %s in 30 days)", retirePlural(*r.Calls, "call"), formatUSD(spend))
			}
		}
		lines = append(lines, "Named by: "+strings.Join(refs, ", ")+".")
	}
	lines = append(lines, fmt.Sprintf("Last 30 days on %s: %s, %s.", d.Model, retirePlural(d.Calls, "call"), formatUSD(d.SpendUSD)))

	switch s := d.Successor; {
	case s == nil && d.CatalogFamily != "":
		lines = append(lines, fmt.Sprintf("No newer member of %s that keeps this model's capabilities is served by its vendors yet.", d.CatalogFamily))
	case s == nil:
		lines = append(lines, "No newer member that keeps this model's capabilities is served by its vendors yet.")
	case s.Model == "":
		label := "Newest served member"
		if why := retireRule(d); why != "" {
			label = strings.ToUpper(why[:1]) + why[1:]
		}
		lines = append(lines, fmt.Sprintf("%s: %s; no model of this project is it yet (bobr model import <name> %s --tier <vendor>).",
			label, s.Identity, s.Identity))
	default:
		change := "expected monthly change unknown"
		if s.DeltaMonthlyUSD != nil && s.Unknown == "" {
			change = "expected monthly change " + formatDelta(*s.DeltaMonthlyUSD)
		} else if why := retireUnknownReason(s.Unknown); why != "" {
			change += ": " + why
		}
		line := fmt.Sprintf("Move to: %s (%s), ", s.Model, s.Identity)
		if why := retireRule(d); why != "" {
			line += why + "; "
		}
		lines = append(lines, line+change+".")
	}
	return strings.Join(lines, "\n")
}

// retireRule is the rule that picked the successor, as the text says it; "" for data that does not name one.
func retireRule(d retiringData) string {
	switch d.SuccessorRule {
	case "named":
		return "the successor the catalog names"
	case "newest":
		return "the newest served member that keeps " + d.Model + "'s capabilities"
	}
	return ""
}

// retireUnknownReason is why a change is unknown, without the estimator's own "monthly change unknown" in front.
func retireUnknownReason(unknown string) string {
	why := strings.TrimPrefix(unknown, "monthly change unknown")
	return strings.TrimSpace(strings.TrimPrefix(why, ":"))
}

// renderGone is the text of a model.gone notice, from its data, a goneData. The first line stands alone as a
// title. Data that does not decode to a listing is "model.gone: <subject>".
func renderGone(n core.Notice) string {
	var d goneData
	if err := json.Unmarshal(n.Data, &d); err != nil || d.Vendor == "" || d.VendorModel == "" {
		return n.Type + ": " + n.Subject
	}
	first, last := d.FirstAt.UTC(), d.LastAt.UTC()
	to := last.Format("2006-01-02 15:04")
	if first.Format(time.DateOnly) == last.Format(time.DateOnly) {
		to = last.Format("15:04")
	}
	lines := []string{fmt.Sprintf("%s no longer serves %s: %s in a row answered unavailable, across %s from %s to %s UTC.",
		d.Vendor, d.VendorModel, retirePlural(int64(d.Attempts), "attempt"), retirePlural(int64(d.Calls), "call"),
		first.Format("2006-01-02 15:04"), to)}

	if len(d.Models) == 0 {
		lines = append(lines, "Routed to it: no model of this project.")
	} else {
		models := make([]string, len(d.Models))
		for i, m := range d.Models {
			s := m.Model
			if m.Catalog != "" {
				s += " (" + m.Catalog + ")"
			}
			refs := make([]string, len(m.NamedBy))
			for j, r := range m.NamedBy {
				refs[j] = r.Kind + " " + r.Name
			}
			if len(refs) == 0 {
				s += ", named by nothing"
			} else {
				s += ", named by " + strings.Join(refs, ", ")
			}
			models[i] = s
		}
		lines = append(lines, "Routed to it: "+strings.Join(models, "; ")+".")
	}
	lines = append(lines, "Calls go on to the next vendor of each route; a model with no other vendor fails until its route changes.")
	return strings.Join(lines, "\n")
}

// retirePlural is n and the noun, plural unless n is 1: "1 day", "5 calls".
func retirePlural(n int64, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
