// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestCachePredictCommand(t *testing.T) {
	c := mustFind(t, "cache", "predict")
	if c.Write || c.Print == nil {
		t.Fatalf("cache predict: write %v, print %v", c.Write, c.Print != nil)
	}
	for _, name := range []string{"op", "requests"} {
		i := slices.IndexFunc(c.Args, func(a Arg) bool { return a.Name == name })
		if i < 0 || !c.Args[i].Required || (name == "requests") != c.Args[i].File {
			t.Errorf("--%s: %+v, want required (and a File argument for requests)", name, c.Args)
		}
	}
	body := func(v Values) string {
		t.Helper()
		req, err := c.Prepare(v)
		if err != nil {
			t.Fatal(err)
		}
		if req.Method != "POST" || req.Path != "/admin/v1/cache/predict" {
			t.Fatalf("request %s %s, want POST /admin/v1/cache/predict", req.Method, req.Path)
		}
		b, err := json.Marshal(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	line1 := `{"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}`
	line2 := `{"system":[{"type":"text","text":"be short"}],"messages":[]}`
	got := body(Values{"op": "support.reply", "requests": line1 + "\n\n" + line2 + "\n", "lanes": "sync, batch"})
	want := `{"operation":"support.reply","requests":[` + line1 + `,` + line2 + `],"lanes":["sync","batch"]}`
	if got != want {
		t.Errorf("body\n%s\nwant\n%s", got, want)
	}
	got = body(Values{"op": "support.reply", "variant": "concise", "requests": line1 + "\r\n"})
	want = `{"operation":"support.reply","variant":"concise","requests":[` + line1 + `],"lanes":["sync","flex","batch"]}`
	if got != want {
		t.Errorf("with a variant and no lanes: body\n%s\nwant\n%s", got, want)
	}
	for _, c2 := range []struct{ content, want string }{
		{line1 + "\nnot json\n", "--requests line 2 is not a JSON object"},
		{line1 + "\n[1, 2]\n", "--requests line 2 is not a JSON object"},
		{"null\n", "--requests line 1 is not a JSON object"},
		{"", "--requests holds no request"},
		{"\n  \n", "--requests holds no request"},
	} {
		if _, err := c.Prepare(Values{"op": "support.reply", "requests": c2.content}); err == nil || err.Error() != c2.want {
			t.Errorf("requests %q: %v, want %q", c2.content, err, c2.want)
		}
	}
}

func TestPrintCachePredict(t *testing.T) {
	c := mustFind(t, "cache", "predict")
	body := `{"lanes":[
		{"lane":"sync","calls":20,"read_share":0.625,"write_share":0.25,"prompt_tokens":20480,"read_tokens":12800,"write_tokens":5120,"input_cost_usd":0.0123,"estimate":false},
		{"lane":"batch","calls":20,"read_share":0.3125,"write_share":0.25,"prompt_tokens":20480,"read_tokens":6400,"write_tokens":5120,"input_cost_usd":null,"estimate":true}]}`
	var out bytes.Buffer
	if err := c.Print(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("printed %d lines, want 4:\n%s", len(lines), out.String())
	}
	cells := func(line string) []string { return regexp.MustCompile(`\s{2,}`).Split(strings.TrimSpace(line), -1) }
	for i, want := range [][]string{
		{"LANE", "CALLS", "READ", "WRITE", "PROMPT TOKENS", "READ TOKENS", "WRITE TOKENS", "INPUT USD"},
		{"sync", "20", "62.5%", "25.0%", "20480", "12800", "5120", "0.0123"},
		{"batch", "20", "31.2%", "25.0%", "20480", "6400", "5120", "-"},
	} {
		if got := cells(lines[i]); !slices.Equal(got, want) {
			t.Errorf("line %d: %q, want %q", i+1, got, want)
		}
	}
	if want := "batch: the batch factor is the 0.5 default until 200 batch calls are recorded"; lines[3] != want {
		t.Errorf("last line %q, want %q", lines[3], want)
	}

	out.Reset()
	if err := c.Print(&out, []byte(`{"lanes":[{"lane":"sync","calls":1,"read_share":0,"write_share":1,"prompt_tokens":10,"read_tokens":0,"write_tokens":10,"input_cost_usd":0.00001,"estimate":false}]}`)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "batch factor") || len(strings.Split(strings.TrimSpace(out.String()), "\n")) != 2 {
		t.Errorf("no estimate: printed\n%s\nwant the header and one row", out.String())
	}
}
