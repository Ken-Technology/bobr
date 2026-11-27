// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The calls grain: one row per call id, its dimensions and status from its last attempt, its cost summed over
// every attempt, its latency from the first start to the last end, and failed_attempts, the attempts of the call
// that are not ok.

// ledgerColumns are the columns of the calls table a query reads: every column the catalog's dimensions, its
// filter keys and its measures read. A row source selects these, at both grains.
var ledgerColumns = []string{
	"call_id", "attempt", "started_at", "operation", "grp", "variant", "model", "model_version", "vendor", "vendor_model",
	"status", "error_kind", "finish_reason", "tier", "stream",
	"input_tokens", "cache_read_tokens", "cache_write_tokens", "cache_write_long_tokens", "reasoning_tokens", "output_tokens",
	"units", "vendor_cost_usd", "cost_usd", "cost_source", "latency_ms", "ttft_ms", "cache_status", "thinking_sent",
	"prompt_name", "prompt_version", "tenant", "entity", "caller", "source", "trusted", "session_id", "run", "experiment",
	"lane", "payer", "family", "trace_id",
}

// callsColumns are the columns the calls grain computes over every attempt of a call rather than taking from its
// last attempt.
var callsColumns = map[string]bool{"cost_usd": true, "started_at": true, "latency_ms": true}

// callsCTE is the WITH list of the calls grain over the attempts of project in [since, until), the three given
// as placeholders: w, the window's attempts; last, each call's last attempt; agg, the sums over each call's
// attempts; c, one row per call with the columns of ledgerColumns and failed_attempts.
func callsCTE(project, since, until string) string {
	last := make([]string, 0, len(ledgerColumns))
	for _, c := range ledgerColumns {
		if !callsColumns[c] {
			last = append(last, "last."+c)
		}
	}
	return "WITH w AS (SELECT " + strings.Join(ledgerColumns, ", ") + " FROM calls\n" +
		"  WHERE project = " + project + " AND started_at >= " + since + " AND started_at < " + until + "),\n" +
		"last AS (SELECT DISTINCT ON (call_id) * FROM w ORDER BY call_id, attempt DESC, started_at DESC),\n" +
		"agg AS (SELECT call_id, sum(cost_usd) AS cost_usd, min(started_at) AS first_start,\n" +
		"               max(started_at + latency_ms * interval '1 millisecond') AS last_end,\n" +
		"               count(*) FILTER (WHERE status <> 'ok') AS failed_attempts\n" +
		"        FROM w GROUP BY call_id),\n" +
		"c AS (SELECT " + strings.Join(last, ", ") + ",\n" +
		"             agg.cost_usd, agg.first_start AS started_at,\n" +
		"             (extract(epoch FROM agg.last_end - agg.first_start) * 1000)::bigint AS latency_ms,\n" +
		"             agg.failed_attempts\n" +
		"      FROM last JOIN agg USING (call_id))\n"
}

// grainOf is the grain q reads: q.Grain when set; else calls when a requested measure reads only calls, else
// attempts. A measure that cannot be read at that grain is an error naming it and the grain it needs, and so
// is a request that mixes a calls-only and an attempts-only measure. Every error wraps core.ErrInvalid.
func grainOf(q core.QuerySpec) (string, error) {
	var callsOnly, attemptsOnly string
	for _, m := range q.Measures {
		def, ok := core.MeasureByName(m)
		if !ok {
			return "", core.Errorf(core.ErrInvalid, "unknown measure %q", m)
		}
		switch {
		case def.Grain == core.GrainCalls && callsOnly == "":
			callsOnly = m
		case def.Grain == core.GrainAttempts && attemptsOnly == "":
			attemptsOnly = m
		}
	}
	grain := q.Grain
	switch grain {
	case core.GrainAttempts, core.GrainCalls:
	case "":
		if callsOnly != "" && attemptsOnly != "" {
			return "", core.Errorf(core.ErrInvalid, "%s reads calls and %s reads attempts: ask for them in two queries", callsOnly, attemptsOnly)
		}
		grain = core.GrainAttempts
		if callsOnly != "" {
			grain = core.GrainCalls
		}
	default:
		return "", core.Errorf(core.ErrInvalid, "grain must be attempts, calls, traces or spans, got %q", q.Grain)
	}
	switch {
	case grain == core.GrainAttempts && callsOnly != "":
		return "", core.Errorf(core.ErrInvalid, "%s reads calls: use grain calls (bobr query --calls)", callsOnly)
	case grain == core.GrainCalls && attemptsOnly != "":
		return "", core.Errorf(core.ErrInvalid, "%s reads attempts: use grain attempts (bobr query without --calls)", attemptsOnly)
	}
	return grain, nil
}
