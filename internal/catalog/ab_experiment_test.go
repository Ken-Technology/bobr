// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestParseWeights(t *testing.T) {
	got, err := parseWeights("default=90,concise=10")
	if err != nil || !reflect.DeepEqual(got, map[string]int{"default": 90, "concise": 10}) {
		t.Fatalf("parseWeights(default=90,concise=10) = %v, %v", got, err)
	}
	for in, bad := range map[string]string{
		"a=-1":       `"a=-1"`,
		"a=x":        `"a=x"`,
		"a":          `"a"`,
		"Bad Name=1": `"Bad Name"`,
		"a=1,a=2":    "a is named twice",
		"b=1,c=1.5":  `"c=1.5"`,
	} {
		if _, err := parseWeights(in); err == nil || !strings.Contains(err.Error(), bad) {
			t.Errorf("parseWeights(%q) = %v, want an error naming %s", in, err, bad)
		}
	}
}

func TestABExperimentCommands(t *testing.T) {
	for _, tc := range []struct {
		words  []string
		values Values
		method string
		path   string
		body   string // the JSON body; "" for none
	}{
		{[]string{"ab", "start"}, Values{"name": "draft-concise", "weights": "default=90,concise=10"}, "POST",
			"/admin/v1/experiments/draft-concise/start", `{"weights":{"concise":10,"default":90}}`},
		{[]string{"ab", "start"}, Values{"name": "draft-concise"}, "POST", "/admin/v1/experiments/draft-concise/start", ""},
		{[]string{"ab", "ramp"}, Values{"name": "draft-concise", "weights": "default=50,concise=50"}, "POST",
			"/admin/v1/experiments/draft-concise/ramp", `{"weights":{"concise":50,"default":50}}`},
		{[]string{"ab", "show"}, Values{"name": "a/b"}, "GET", "/admin/v1/experiments/a%2Fb", ""},
	} {
		c, rest, ok := Find(tc.words)
		if !ok || len(rest) != 0 {
			t.Fatalf("%v: not found", tc.words)
		}
		req, err := c.Prepare(tc.values)
		if err != nil {
			t.Fatalf("%v: %v", tc.words, err)
		}
		body := ""
		if req.Body != nil {
			b, _ := json.Marshal(req.Body)
			body = string(b)
		}
		if req.Method != tc.method || req.Path != tc.path || body != tc.body {
			t.Errorf("%v: %s %s %s, want %s %s %s", tc.words, req.Method, req.Path, body, tc.method, tc.path, tc.body)
		}
		if write := tc.method == "POST"; c.Write != write || (write && req.Header["X-Bobr-Reason"] == "") {
			t.Errorf("%v: write %v, headers %v", tc.words, c.Write, req.Header)
		}
	}
	ramp, _, _ := Find([]string{"ab", "ramp"})
	if _, err := ramp.Prepare(Values{"name": "draft-concise"}); err == nil || !strings.Contains(err.Error(), "--weights") {
		t.Errorf("ab ramp without --weights: %v", err)
	}
	if _, err := ramp.Prepare(Values{"name": "draft-concise", "weights": "a=x"}); err == nil || !strings.Contains(err.Error(), `"a=x"`) {
		t.Errorf("ab ramp --weights a=x: %v", err)
	}
}

func TestPrintABWrite(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"objects":[{"kind":"operation","name":"support.draft","version":3},{"kind":"experiment","name":"draft-concise","version":2}],` +
			`"changes":[{"id":41,"kind":"operation","name":"support.draft","version":3},{"id":42,"kind":"experiment","name":"draft-concise","version":2}]}`,
			"operation support.draft is now version 3 (change 41)\nexperiment draft-concise is now version 2 (change 42)\n"},
		{`{"objects":[{"kind":"experiment","name":"draft-concise","version":2}],"changes":[{"id":0,"kind":"experiment","name":"draft-concise","version":2}]}`,
			"dry run: experiment draft-concise would be version 2; nothing was written\n"},
		{`{"objects":[],"changes":[]}`, "nothing changed\n"},
	} {
		var out bytes.Buffer
		if err := printABWrite(&out, []byte(tc.body)); err != nil || out.String() != tc.want {
			t.Errorf("printABWrite(%s) = %q, %v; want %q", tc.body, out.String(), err, tc.want)
		}
	}
}

// The failed checks of an advisory eval gate print after the write's usual lines, one warn: line each.
func TestPrintWarnings(t *testing.T) {
	const msg = "variant concise of support.draft: suite draft-quality has no finished server run of variant:concise since its settings changed"
	warnings := `,"warnings":[{"name":"eval_gate","ok":false,"message":"` + msg + `","advisory":true}]`
	write := `{"object":{"kind":"operation","name":"support.draft","version":4},"change":{"id":51,"kind":"operation","name":"support.draft","version":4}`
	abWrite := `{"objects":[{"kind":"operation","name":"support.draft","version":4}],` +
		`"changes":[{"id":51,"kind":"operation","name":"support.draft","version":4}]`
	line := "operation support.draft is now version 4 (change 51)\n"
	for _, tc := range []struct {
		name  string
		print func(*bytes.Buffer, []byte) error
		body  string
		want  string
	}{
		{"printWrite", func(b *bytes.Buffer, body []byte) error { return printWrite(b, body) }, write + warnings + "}", line + "warn: eval_gate: " + msg + "\n"},
		{"printWrite", func(b *bytes.Buffer, body []byte) error { return printWrite(b, body) }, write + "}", line},
		{"printABWrite", func(b *bytes.Buffer, body []byte) error { return printABWrite(b, body) }, abWrite + warnings + "}", line + "warn: eval_gate: " + msg + "\n"},
		{"printABWrite", func(b *bytes.Buffer, body []byte) error { return printABWrite(b, body) }, abWrite + "}", line},
	} {
		var out bytes.Buffer
		if err := tc.print(&out, []byte(tc.body)); err != nil || out.String() != tc.want {
			t.Errorf("%s(%s) = %q, %v; want %q", tc.name, tc.body, out.String(), err, tc.want)
		}
	}
}

func TestPrintExperiment(t *testing.T) {
	body := `{"name":"draft-concise","version":3,"spec":{"operation":"support.draft","primary":{"metric":"cost_per_call"},"state":"running",` +
		`"started_at":"2026-11-24T10:00:00Z"},"phases":[{"number":1,"start":"2026-11-24T10:00:00.123456Z","end":"2026-11-24T10:20:00Z",` +
		`"change_id":7,"weights":{"default":90,"concise":10},"arms":["concise","default"],"variants":[]},{"number":2,"start":"2026-11-24T10:20:00Z",` +
		`"change_id":9,"weights":{"default":50,"concise":50},"arms":["concise","default"],"variants":[]}],` +
		`"events":[{"at":"2026-11-24T10:30:00Z","type":"model","phase":2,"kind":"operation","name":"support.draft","detail":"concise small-2"}]}`
	var out bytes.Buffer
	if err := printExperiment(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	want := "experiment draft-concise is running: operation support.draft, control default, unit unit\n" +
		"phase 1 since 2026-11-24T10:00:00Z: concise 10, default 90\n" +
		"phase 2 since 2026-11-24T10:20:00Z: concise 50, default 50\n" +
		"2026-11-24T10:30:00Z model in phase 2: operation support.draft, concise small-2\n"
	if out.String() != want {
		t.Fatalf("printExperiment:\n%s\nwant:\n%s", out.String(), want)
	}
}
