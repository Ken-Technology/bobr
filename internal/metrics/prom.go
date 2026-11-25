// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package metrics counts calls for GET /metrics and writes metrics in the Prometheus text format, version
// 0.0.4. It is written by hand: the format is small, and the Prometheus client library would bring a
// dependency tree for it.
package metrics

import (
	"bufio"
	"io"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// started is when the process started, as near as the package can tell: when it loaded.
var started = time.Now()

// Runtime answers the Go runtime basics, gauges with no labels.
func Runtime() []core.Metric {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	gauge := func(name, help string, v float64) core.Metric {
		return core.Metric{Name: name, Help: help, Type: "gauge", Value: v}
	}
	return []core.Metric{
		gauge("go_goroutines", "Goroutines that exist now", float64(runtime.NumGoroutine())),
		gauge("go_memstats_alloc_bytes", "Bytes of allocated heap objects", float64(ms.HeapAlloc)),
		gauge("go_memstats_sys_bytes", "Bytes of memory obtained from the system", float64(ms.Sys)),
		gauge("process_start_time_seconds", "When the process started, in Unix seconds", float64(started.UnixNano())/1e9),
	}
}

// sample is one metric with its label text, the labels as written between the braces.
type sample struct {
	labels string
	m      core.Metric
}

// Write writes ms in the Prometheus text format, version 0.0.4: names sorted, one HELP and one TYPE line per
// name from its first sample, then that name's samples sorted by their label text. A sample with the same
// name and labels as an earlier one is dropped, and so is one whose type differs from the first sample of its
// name. A histogram's Counts are per bucket (not cumulative): Write adds them up into each bucket's running
// total. Invalid UTF-8 in help text and label values is written as U+FFFD, since Prometheus rejects a scrape
// that holds any.
func Write(w io.Writer, ms []core.Metric) error {
	byName := map[string][]sample{}
	seen := map[string]bool{}
	for _, m := range ms {
		if ss := byName[m.Name]; len(ss) > 0 && ss[0].m.Type != m.Type {
			continue
		}
		s := sample{labels: labelText(m.Labels), m: m}
		key := m.Name + "\x00" + s.labels
		if seen[key] {
			continue
		}
		seen[key] = true
		byName[m.Name] = append(byName[m.Name], s)
	}
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	slices.Sort(names)

	bw := bufio.NewWriter(w)
	for _, name := range names {
		ss := byName[name]
		first := ss[0].m
		typ := first.Type
		if typ == "" {
			typ = "untyped"
		}
		bw.WriteString("# HELP " + name + " " + escapeHelp(first.Help) + "\n")
		bw.WriteString("# TYPE " + name + " " + typ + "\n")
		slices.SortStableFunc(ss, func(a, b sample) int { return strings.Compare(a.labels, b.labels) })
		for _, s := range ss {
			if s.m.Type == "histogram" {
				writeHistogram(bw, name, s)
				continue
			}
			bw.WriteString(name + braces(s.labels) + " " + formatValue(s.m.Value) + "\n")
		}
	}
	return bw.Flush()
}

// writeHistogram writes one histogram sample: a bucket line per bound with its running total, +Inf with
// Count, then _sum and _count.
func writeHistogram(bw *bufio.Writer, name string, s sample) {
	prefix := s.labels
	if prefix != "" {
		prefix += ","
	}
	var total uint64
	for i, bound := range s.m.Buckets {
		if i < len(s.m.Counts) {
			total += s.m.Counts[i]
		}
		bw.WriteString(name + "_bucket{" + prefix + `le="` + formatValue(bound) + `"} ` + strconv.FormatUint(total, 10) + "\n")
	}
	count := strconv.FormatUint(s.m.Count, 10)
	bw.WriteString(name + "_bucket{" + prefix + `le="+Inf"} ` + count + "\n")
	bw.WriteString(name + "_sum" + braces(s.labels) + " " + formatValue(s.m.Sum) + "\n")
	bw.WriteString(name + "_count" + braces(s.labels) + " " + count + "\n")
}

// labelText is labels as written between the braces: project first when present, then the rest by name,
// each value quoted and escaped. No labels give "".
func labelText(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		if k != "project" {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	if _, ok := labels["project"]; ok {
		keys = slices.Insert(keys, 0, "project")
	}
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(k + `="` + escapeLabel(labels[k]) + `"`)
	}
	return b.String()
}

// braces is the label text in braces, or "" when there are no labels.
func braces(labels string) string {
	if labels == "" {
		return ""
	}
	return "{" + labels + "}"
}

var (
	helpEscaper  = strings.NewReplacer(`\`, `\\`, "\n", `\n`)
	labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
)

func escapeHelp(s string) string  { return helpEscaper.Replace(strings.ToValidUTF8(s, "\uFFFD")) }
func escapeLabel(s string) string { return labelEscaper.Replace(strings.ToValidUTF8(s, "\uFFFD")) }

// formatValue is v in Go's shortest form; infinities and NaN come out as +Inf, -Inf and NaN.
func formatValue(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
