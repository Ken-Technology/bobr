// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"math"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// write is Write into a string; it fails the test on an error.
func write(t *testing.T, ms []core.Metric) string {
	t.Helper()
	var b strings.Builder
	if err := Write(&b, ms); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// TestWriteText: names sorted, one HELP and TYPE each from the first sample, samples sorted by their label
// text, project first then the other labels by name, escapes in help and label values, no braces without
// labels, and a histogram's running bucket totals, +Inf, _sum and _count.
func TestWriteText(t *testing.T) {
	got := write(t, []core.Metric{
		{Name: "b_requests_total", Help: "Requests, with a \\ and a\nbreak", Type: "counter",
			Labels: map[string]string{"status": "ok", "project": "demo", "operation": "say \"hi\"\\\nnow"}, Value: 3},
		{Name: "a_up", Help: "Up", Type: "gauge", Value: 1},
		{Name: "c_seconds", Help: "Seconds", Type: "histogram", Labels: map[string]string{"project": "demo"},
			Buckets: []float64{0.1, 1}, Counts: []uint64{2, 3}, Count: 6, Sum: 4.5},
		{Name: "b_requests_total", Help: "a later help is not written", Type: "counter",
			Labels: map[string]string{"status": "error", "project": "alpha", "operation": "x"}, Value: 0.25},
	})
	want := `# HELP a_up Up
# TYPE a_up gauge
a_up 1
# HELP b_requests_total Requests, with a \\ and a\nbreak
# TYPE b_requests_total counter
b_requests_total{project="alpha",operation="x",status="error"} 0.25
b_requests_total{project="demo",operation="say \"hi\"\\\nnow",status="ok"} 3
# HELP c_seconds Seconds
# TYPE c_seconds histogram
c_seconds_bucket{project="demo",le="0.1"} 2
c_seconds_bucket{project="demo",le="1"} 5
c_seconds_bucket{project="demo",le="+Inf"} 6
c_seconds_sum{project="demo"} 4.5
c_seconds_count{project="demo"} 6
`
	if got != want {
		t.Fatalf("Write:\n%s\nwant:\n%s", got, want)
	}

	// A histogram with no labels has only le in its buckets and no braces on _sum and _count.
	got = write(t, []core.Metric{{Name: "d_seconds", Help: "D", Type: "histogram", Buckets: []float64{0.0005}, Counts: []uint64{1}, Count: 1, Sum: 0.0001}})
	want = `# HELP d_seconds D
# TYPE d_seconds histogram
d_seconds_bucket{le="0.0005"} 1
d_seconds_bucket{le="+Inf"} 1
d_seconds_sum 0.0001
d_seconds_count 1
`
	if got != want {
		t.Fatalf("Write, histogram with no labels:\n%s\nwant:\n%s", got, want)
	}
}

// TestWriteDropsDuplicates: a second sample with the same name and labels is dropped and the first wins.
func TestWriteDropsDuplicates(t *testing.T) {
	got := write(t, []core.Metric{
		{Name: "x_total", Help: "X", Type: "counter", Labels: map[string]string{"project": "demo", "a": "1"}, Value: 1},
		{Name: "x_total", Help: "X", Type: "counter", Labels: map[string]string{"a": "1", "project": "demo"}, Value: 2},
		{Name: "y", Help: "Y", Type: "gauge", Value: 5},
		{Name: "y", Help: "Y", Type: "gauge", Value: 6},
	})
	want := `# HELP x_total X
# TYPE x_total counter
x_total{project="demo",a="1"} 1
# HELP y Y
# TYPE y gauge
y 5
`
	if got != want {
		t.Fatalf("Write:\n%s\nwant:\n%s", got, want)
	}
}

// TestWriteDropsTypeMismatch: a sample whose type differs from the first sample of its name is dropped, so a
// histogram's lines never land under a counter's TYPE line.
func TestWriteDropsTypeMismatch(t *testing.T) {
	got := write(t, []core.Metric{
		{Name: "x", Help: "X", Type: "counter", Labels: map[string]string{"k": "a"}, Value: 1},
		{Name: "x", Help: "X", Type: "histogram", Labels: map[string]string{"k": "b"}, Buckets: []float64{1}, Counts: []uint64{1}, Count: 1, Sum: 1},
		{Name: "x", Help: "X", Type: "counter", Labels: map[string]string{"k": "c"}, Value: 3},
	})
	want := `# HELP x X
# TYPE x counter
x{k="a"} 1
x{k="c"} 3
`
	if got != want {
		t.Fatalf("Write:\n%s\nwant:\n%s", got, want)
	}
}

// TestWriteInvalidUTF8: invalid UTF-8 in help text and label values comes out as U+FFFD, so the scrape parses.
func TestWriteInvalidUTF8(t *testing.T) {
	got := write(t, []core.Metric{
		{Name: "x", Help: "bad \xff help", Type: "gauge", Labels: map[string]string{"k": "a\xffb"}, Value: 1},
	})
	want := "# HELP x bad \uFFFD help\n# TYPE x gauge\nx{k=\"a\uFFFDb\"} 1\n"
	if got != want {
		t.Fatalf("Write = %q, want %q", got, want)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("Write = %q, not valid UTF-8", got)
	}
}

// TestWriteSpecialValues: infinities and NaN are written as +Inf, -Inf and NaN, other values in Go's shortest form.
func TestWriteSpecialValues(t *testing.T) {
	got := write(t, []core.Metric{
		{Name: "v", Help: "V", Type: "gauge", Labels: map[string]string{"k": "a"}, Value: math.Inf(1)},
		{Name: "v", Help: "V", Type: "gauge", Labels: map[string]string{"k": "b"}, Value: math.Inf(-1)},
		{Name: "v", Help: "V", Type: "gauge", Labels: map[string]string{"k": "c"}, Value: math.NaN()},
		{Name: "v", Help: "V", Type: "gauge", Labels: map[string]string{"k": "d"}, Value: 1e21},
	})
	want := `# HELP v V
# TYPE v gauge
v{k="a"} +Inf
v{k="b"} -Inf
v{k="c"} NaN
v{k="d"} 1e+21
`
	if got != want {
		t.Fatalf("Write:\n%s\nwant:\n%s", got, want)
	}
}

// TestRuntime: the four runtime gauges, with no labels and plausible values.
func TestRuntime(t *testing.T) {
	got := map[string]core.Metric{}
	for _, m := range Runtime() {
		if m.Type != "gauge" || len(m.Labels) != 0 || m.Help == "" {
			t.Errorf("%s: type %q, labels %v, help %q", m.Name, m.Type, m.Labels, m.Help)
		}
		got[m.Name] = m
	}
	for _, name := range []string{"go_goroutines", "go_memstats_alloc_bytes", "go_memstats_sys_bytes", "process_start_time_seconds"} {
		if m, ok := got[name]; !ok || m.Value <= 0 {
			t.Errorf("%s = %+v, want a gauge above 0", name, m)
		}
	}
	if len(got) != 4 {
		t.Errorf("Runtime gave %d metrics, want 4", len(got))
	}
}
