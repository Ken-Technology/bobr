// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The health limits: an exporter that sends nothing for 10 minutes is a problem, and each problem is sent at
// most once an hour per process.
const (
	exporterStretch = 10 * time.Minute
	healthRepeat    = time.Hour
)

// The counters the health job watches, by name.
const (
	metricLedgerSpilled = "bobr_ledger_spilled_total"
	metricLedgerLost    = "bobr_ledger_lost_total"
	metricExport        = "bobr_otel_export_spans_total"
	metricIngest        = "bobr_ingest_spans_total"
)

// Health is the health job of one process: each round it compares this process's own counters with the
// round before and tells each project's observability.health_channel what went wrong. Rounds must not
// overlap; the job runs them one after another.
type Health struct {
	log      *slog.Logger
	instance string // hostname:pid
	link     string // the Observability page: under BOBR_PUBLIC_URL when it is set

	mu       sync.Mutex
	last     map[string]float64       // a series' key: its value at the previous round
	stretch  map[exporterKey]*stretch // the exporters failing now
	notified map[problemKey]time.Time // when each problem was last sent
}

type exporterKey struct{ project, exporter string }

// stretch is a run of failing rounds of one exporter.
type stretch struct {
	start  time.Time // the first failing round
	bad    float64   // spans failed or dropped since
	raised bool      // its problem was sent: one per stretch
}

type problemKey struct{ problem, project, name string }

// problem is one thing to tell a project's health channel.
type problem struct {
	problemKey
	title, text, severity string
	stretch               *stretch // an exporter's: raised once the problem goes to the health channel
}

// healthData is the Data of a health notification.
type healthData struct {
	Instance string `json:"instance"`
	Problem  string `json:"problem"`
	Project  string `json:"project"`
	Name     string `json:"name"`
}

// NewHealth returns the health job's state. Each process has its own. publicURL is BOBR_PUBLIC_URL: a
// notification links to the Observability page under it, so a reader in Slack or a webhook receiver can open it,
// and relatively when it is "".
func NewHealth(log *slog.Logger, publicURL string) *Health {
	host, _ := os.Hostname()
	return &Health{log: log, instance: host + ":" + strconv.Itoa(os.Getpid()), link: strings.TrimRight(publicURL, "/") + "/#/observability",
		last: map[string]float64{}, stretch: map[exporterKey]*stretch{}, notified: map[problemKey]time.Time{}}
}

// Round reads every source's counters, finds what rose since the previous round, and sends each problem to
// its project's health channel with n. A project with no health channel is skipped, and a failed send is
// logged at Warn. It returns an error only when it cannot list the projects.
//
// admin answers the catalog admin project, or "" when it is not known; Round asks it only in a round whose
// ledger rows spilled or were lost. Only the admin project hears the ledger counts of the whole process; any
// other project hears only of its own rows, and nothing when none of them spilled or were lost.
func (h *Health) Round(ctx context.Context, st core.Store, n core.Notifier, sources []core.MetricsSource, now time.Time,
	admin func(context.Context) string) error {
	projects, err := st.ListProjects(ctx)
	if err != nil {
		return fmt.Errorf("health: cannot list the projects: %w", err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	var spilled, lost float64                                         // the whole process's ledger rows
	ownSpilled, ownLost := map[string]float64{}, map[string]float64{} // each project's own ledger rows

	sent := map[exporterKey]float64{} // spans an exporter sent this round
	bad := map[exporterKey]float64{}  // spans it failed or dropped
	failed := map[[2]string]float64{} // project, channel: notifications failed
	rejected := map[string]float64{}  // project: spans ingest refused over its limit
	for _, src := range sources {
		for _, m := range src.Metrics() {
			l := m.Labels
			_, perProject := l["project"]
			switch {
			// The ledger's totals, then each project's samples, which count the same rows again.
			case m.Name == metricLedgerSpilled && !perProject:
				spilled += h.rise(m)
			case m.Name == metricLedgerLost && !perProject:
				lost += h.rise(m)
			case m.Name == metricLedgerSpilled:
				ownSpilled[l["project"]] += h.rise(m)
			case m.Name == metricLedgerLost:
				ownLost[l["project"]] += h.rise(m)
			case m.Name == metricExport:
				k := exporterKey{l["project"], l["exporter"]}
				switch l["outcome"] {
				case "sent":
					sent[k] += h.rise(m)
				case "failed", "dropped":
					bad[k] += h.rise(m)
				}
			case m.Name == metricNotify && l["outcome"] == outcomeFailed:
				failed[[2]string{l["project"], l["channel"]}] += h.rise(m)
			case m.Name == metricIngest && l["outcome"] == "rejected_limit":
				rejected[l["project"]] += h.rise(m)
			}
		}
	}

	var problems []problem
	add := func(p problem) {
		if last, ok := h.notified[p.problemKey]; ok && now.Sub(last) < healthRepeat {
			return
		}
		problems = append(problems, p)
	}
	// The totals rise whenever a project's rows do: they come from the same writer.
	if spilled > 0 || lost > 0 {
		adminProject := ""
		if admin != nil {
			adminProject = admin(ctx)
		}
		for _, project := range projects {
			// The admin project hears the whole process's rows, any other project its own.
			nSpilled, nLost, whose := ownSpilled[project], ownLost[project], "of this project's "
			if project == adminProject {
				nSpilled, nLost, whose = spilled, lost, ""
			}
			if nSpilled == 0 && nLost == 0 {
				continue
			}
			title, severity := "ledger rows spilled", "warning"
			if nLost > 0 {
				title, severity = "ledger rows lost", "critical"
			}
			text := fmt.Sprintf("This process spilled %s %sledger rows to its spill file and lost %s since the last check. "+
				"Spilled rows are written later; lost rows are gone.", num(nSpilled), whose, num(nLost))
			add(problem{problemKey{"ledger", project, ""}, title, text, severity, nil})
		}
	}
	for _, k := range slices.SortedFunc(maps.Keys(mergeKeys(sent, bad)), func(a, b exporterKey) int {
		return cmp.Or(cmp.Compare(a.project, b.project), cmp.Compare(a.exporter, b.exporter))
	}) {
		switch {
		case sent[k] > 0: // a round that sent ends the stretch
			delete(h.stretch, k)
			continue
		case bad[k] == 0: // a quiet round neither fails nor ends it
			continue
		}
		s := h.stretch[k]
		if s == nil {
			s = &stretch{start: now}
			h.stretch[k] = s
		}
		s.bad += bad[k]
		if !s.raised && !s.start.Add(exporterStretch).After(now) {
			add(problem{problemKey{"exporter", k.project, k.exporter}, "exporter " + k.exporter + " is failing",
				fmt.Sprintf("Exporter %s has sent nothing for 10 minutes; %s spans failed or were dropped.", k.exporter, num(s.bad)), "warning", s})
		}
	}
	for k, v := range failed {
		if v > 0 {
			add(problem{problemKey{"channel", k[0], k[1]}, "channel " + k[1] + " is failing",
				fmt.Sprintf("Channel %s failed %s times since the last check.", k[1], num(v)), "warning", nil})
		}
	}
	for project, v := range rejected {
		if v > 0 {
			add(problem{problemKey{"ingest", project, ""}, "ingest hit its limit",
				fmt.Sprintf("Ingest refused %s spans over its limit since the last check (observability.ingest.max_spans_per_minute).", num(v)), "warning", nil})
		}
	}
	slices.SortFunc(problems, func(a, b problem) int {
		return cmp.Or(cmp.Compare(a.project, b.project), cmp.Compare(a.problem, b.problem), cmp.Compare(a.name, b.name))
	})

	healthChannels := map[string]string{} // project: its health channel, read once a round
	for _, p := range problems {
		hc, ok := healthChannels[p.project]
		if !ok {
			obs, err := observability(ctx, st, p.project)
			if err != nil {
				h.log.Warn("health: cannot read the health channel", "project", p.project, "err", err)
			} else if obs != nil {
				hc = obs.HealthChannel
			}
			healthChannels[p.project] = hc
		}
		if hc == "" {
			continue
		}
		if p.problem == "channel" && p.name == hc {
			// The health channel cannot report on itself, or a broken one would loop.
			h.log.Warn("health: the health channel is failing", "project", p.project, "channel", hc, "text", p.text)
			continue
		}
		h.notified[p.problemKey] = now
		if p.stretch != nil {
			p.stretch.raised = true // only now: a round that could not reach the health channel raises it again
		}
		data, _ := json.Marshal(healthData{Instance: h.instance, Problem: p.problem, Project: p.project, Name: p.name})
		err := n.Notify(ctx, p.project, hc, core.Notification{Kind: "health", Title: "bobr health: " + p.title, Text: p.text,
			Severity: p.severity, At: now, Link: h.link, Data: data})
		if err != nil {
			h.log.Warn("health: the notification was not sent", "project", p.project, "problem", p.problem, "channel", hc, "err", err)
		}
	}
	return nil
}

// rise is how much the series of m rose since the previous round: its value the first time it is seen. A
// series that went down (its source restarted) is a new baseline, not a rise.
func (h *Health) rise(m core.Metric) float64 {
	k := seriesKey(m)
	prev := h.last[k]
	h.last[k] = m.Value
	if m.Value < prev {
		return 0
	}
	return m.Value - prev
}

// seriesKey is the name of m and its labels, sorted.
func seriesKey(m core.Metric) string {
	var b strings.Builder
	b.WriteString(m.Name)
	for _, k := range slices.Sorted(maps.Keys(m.Labels)) {
		b.WriteString("\x00" + k + "=" + m.Labels[k])
	}
	return b.String()
}

// mergeKeys is the keys of a and b.
func mergeKeys(a, b map[exporterKey]float64) map[exporterKey]bool {
	out := make(map[exporterKey]bool, len(a)+len(b))
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

// num writes a count without a fraction.
func num(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
