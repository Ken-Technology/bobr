// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// messagesText is the text of an Anthropic messages answer.
func messagesText(t *testing.T, b []byte) string {
	t.Helper()
	var out struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(b, &out); err != nil || len(out.Content) != 1 {
		t.Fatalf("not a messages answer: %s", b)
	}
	return out.Content[0].Text
}

// ask sends a chat body and returns the answer's text, failing the test on any status but 200.
func ask(t *testing.T, v *Vendor, body string) string {
	t.Helper()
	status, _, b := fakeCall(t, v, "POST", "/v1/chat/completions", body)
	if status != 200 {
		t.Fatalf("%s: %d %s", body, status, b)
	}
	return chatText(t, b)
}

func TestRulesByModelAndText(t *testing.T) {
	v := Start(t)
	status, _, body := fakeCall(t, v, "PUT", "/_fake/rules",
		`[{"model": "judge-1", "text": "{\"choice\": \"yes\"}"}, {"contains": "BAD", "text": "BAD reply"}, {"text": "good reply"}]`)
	if status != 200 || string(body) != `{"rules":3}` {
		t.Fatalf("rules: %d %s", status, body)
	}
	if got := ask(t, v, chatFor("judge-1", "is this BAD?")); got != `{"choice": "yes"}` {
		t.Fatalf("judge: %q; the first rule that matches answers", got)
	}
	long := `{"model":"small-2","messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hi"},` +
		`{"role":"assistant","content":"hello"},{"role":"user","content":[{"type":"text","text":"this one is BAD"}]}]}`
	if got := ask(t, v, long); got != "BAD reply" {
		t.Fatalf("BAD: %q", got)
	}
	for range 5 {
		if got := ask(t, v, chatFor("small-2", "a fine question")); got != "good reply" {
			t.Fatalf("other: %q", got)
		}
	}
	status, _, body = fakeCall(t, v, "POST", "/v1/messages", `{"model":"small-2","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`)
	if status != 200 || messagesText(t, body) != "good reply" {
		t.Fatalf("messages: %d %s", status, body)
	}
}

func TestRulesContains(t *testing.T) {
	v := Start(t)
	v.SetRules([]Rule{{Contains: "needle", Reply: Reply{Text: "found"}}})
	for body, want := range map[string]string{
		`{"model":"m-1","messages":[{"role":"user","content":[{"type":"text","text":"a needle here"}]}]}`: "found",
		`{"model":"m-1","needle":1}`:   defaultText, // a key is not a string value
		`{"model":"m-1","x":"Needle"}`: defaultText, // case-sensitive
		`not JSON, but a needle`:       "found",
	} {
		if got := ask(t, v, body); got != want {
			t.Fatalf("%s: %q, want %q", body, got, want)
		}
	}
}

func TestRulesAfterTheQueue(t *testing.T) {
	v := Start(t)
	v.SetRules([]Rule{{Model: "m-1", Reply: Reply{Text: "ruled"}}})
	v.Script(Reply{Path: "/v1/embeddings", Status: 503}, Reply{Text: "scripted"})
	for _, want := range []string{"scripted", "ruled", "ruled"} {
		if got := ask(t, v, chatFor("m-1", "hi")); got != want {
			t.Fatalf("%q, want %q", got, want)
		}
	}
	if status, _, _ := fakeCall(t, v, "POST", "/v1/embeddings", `{"model":"m-1","input":"a"}`); status != 503 {
		t.Fatalf("embeddings: %d, want the queued 503", status)
	}
}

// A queued reply with Contains is taken only by a request whose body holds the text, once; other requests pass it
// by and take the next one they match.
func TestScriptContains(t *testing.T) {
	v := Start(t)
	v.Script(Reply{Contains: "for b", Text: "b's"}, Reply{Text: "next"})
	for _, c := range []struct{ prompt, want string }{
		{"for a", "next"},
		{"for a", defaultText},
		{"for b", "b's"},
		{"for b", defaultText},
	} {
		if got := ask(t, v, chatFor("m-1", c.prompt)); got != c.want {
			t.Fatalf("%s: %q, want %q", c.prompt, got, c.want)
		}
	}
}

func TestRulesPath(t *testing.T) {
	v := Start(t)
	fakeCall(t, v, "PUT", "/_fake/rules", `[{"path": "/v1/embeddings", "status": 503}]`)
	for range 2 {
		if status, _, _ := fakeCall(t, v, "POST", "/v1/embeddings", `{"model":"e-1","input":"a"}`); status != 503 {
			t.Fatalf("embeddings: %d", status)
		}
	}
	if got := ask(t, v, chatFor("e-1", "hi")); got != defaultText {
		t.Fatalf("chat: %q", got)
	}
}

func TestRulesStreamAndStatus(t *testing.T) {
	v := Start(t)
	fakeCall(t, v, "PUT", "/_fake/rules", `[{"model": "m-err", "status": 500}, {"stream": {"pieces": ["x", "y", "z"], "break_after": 2}}]`)
	for range 2 {
		data, _ := streamData(t, v)
		if len(data) != 3 || !strings.Contains(data[1], `"content":"x"`) || !strings.Contains(data[2], `"content":"y"`) {
			t.Fatalf("events %q, want the role chunk, x and y", data)
		}
	}
	status, _, body := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-err", "hi"))
	if e, _ := fakeJSON(t, body)["error"].(map[string]any); status != 500 || e["message"] != "fake vendor error 500" {
		t.Fatalf("chat: %d %s", status, body)
	}
	status, _, body = fakeCall(t, v, "POST", "/v1/messages", `{"model":"m-err","max_tokens":5,"messages":[]}`)
	if m := fakeJSON(t, body); status != 500 || m["type"] != "error" || m["error"].(map[string]any)["type"] != "api_error" {
		t.Fatalf("messages: %d %s", status, body)
	}
}

func TestRulesFields(t *testing.T) {
	v := Start(t)
	v.SetRules([]Rule{{Fields: map[string]string{"reasoning_effort": "high"}, Reply: Reply{Text: "thought hard"}}})
	effort := func(e string) string {
		return `{"model":"m-1","reasoning_effort":` + e + `,"messages":[{"role":"user","content":"hi"}]}`
	}
	if got := ask(t, v, effort(`"high"`)); got != "thought hard" {
		t.Fatalf("high: %q", got)
	}
	if got := ask(t, v, effort(`"low"`)); got != defaultText {
		t.Fatalf("low: %q", got)
	}
	if got := ask(t, v, chatFor("m-1", "high")); got != defaultText {
		t.Fatalf("no field: %q", got)
	}
	// A value that is not a JSON string is read as its JSON, in the rule and in the body.
	fakeCall(t, v, "PUT", "/_fake/rules", `[{"fields": {"n": 2, "user": "u-1"}, "text": "two"}]`)
	for body, want := range map[string]string{
		`{"model":"m-1","n":2,"user":"u-1"}`:   "two",
		`{"model":"m-1","n":"2","user":"u-1"}`: "two",
		`{"model":"m-1","n":3,"user":"u-1"}`:   defaultText,
		`{"model":"m-1","n":2}`:                defaultText,
	} {
		if got := ask(t, v, body); got != want {
			t.Fatalf("%s: %q, want %q", body, got, want)
		}
	}
	// An object is read with its keys sorted, so their order does not matter; a number stays as written.
	fakeCall(t, v, "PUT", "/_fake/rules", `[{"fields": {"rf": {"type": "json", "a": 1.0}}, "text": "object"}]`)
	for body, want := range map[string]string{
		`{"model":"m-1","rf":{"type":"json","a":1.0}}`: "object",
		`{"model":"m-1","rf":{"a":1.0,"type":"json"}}`: "object",
		`{"model":"m-1","rf":{"a":1,"type":"json"}}`:   defaultText,
	} {
		if got := ask(t, v, body); got != want {
			t.Fatalf("%s: %q, want %q", body, got, want)
		}
	}
}

func TestRulesFlip(t *testing.T) {
	const rules = `[{"text": "right", "flip": {"share": 0.25, "text": "wrong"}}]`
	answers := func(v *Vendor, n int) []string {
		fakeCall(t, v, "PUT", "/_fake/rules", rules)
		out := make([]string, n)
		for i := range out {
			out[i] = ask(t, v, chatFor("m-1", "hi"))
		}
		return out
	}
	v := Start(t)
	first := answers(v, 1000)
	wrong := 0
	for _, a := range first {
		switch a {
		case "wrong":
			wrong++
		case "right":
		default:
			t.Fatalf("answer %q", a)
		}
	}
	if wrong < 150 || wrong > 350 {
		t.Fatalf("%d wrong in 1000, want about 250", wrong)
	}
	fakeCall(t, v, "POST", "/_fake/reset", "")
	if again := answers(v, 1000); !slices.Equal(first, again) {
		t.Fatal("the answers after reset differ from the first run's")
	}

	one := Start(t)
	one.Seed = 1 // what 0 means, and the -seed default
	if got := answers(one, 100); !slices.Equal(got, first[:100]) {
		t.Fatal("seed 1 differs from seed 0")
	}
	two := Start(t)
	two.Seed = 2
	if got := answers(two, 100); slices.Equal(got, first[:100]) {
		t.Fatal("seed 2 gives the same answers as seed 1")
	}
}

// Requests sent at once reach the fake in any order. Each request must get the same answers whatever
// order it arrives in among other requests, or a run's score changes from one fresh fake to the next.
func TestRulesFlipIgnoresArrivalOrder(t *testing.T) {
	const rules = `[{"text": "right", "flip": {"share": 0.5, "text": "wrong"}}]`
	a, b := chatFor("m-1", "ticket a"), chatFor("m-1", "ticket b")
	answers := func(order string) map[rune][]string {
		v := Start(t)
		fakeCall(t, v, "PUT", "/_fake/rules", rules)
		out := map[rune][]string{}
		for _, c := range order {
			body := a
			if c == 'b' {
				body = b
			}
			out[c] = append(out[c], ask(t, v, body))
		}
		return out
	}
	first := answers(strings.Repeat("a", 40) + strings.Repeat("b", 40))
	for _, order := range []string{strings.Repeat("ab", 40), strings.Repeat("b", 40) + strings.Repeat("a", 40)} {
		got := answers(order)
		for _, c := range "ab" {
			if !slices.Equal(got[c], first[c]) {
				t.Fatalf("order %s...: the answers to %c are %v, want %v, as when all of a came first", order[:4], c, got[c], first[c])
			}
		}
	}
	for _, c := range "ab" {
		if !slices.Contains(first[c], "wrong") || !slices.Contains(first[c], "right") {
			t.Fatalf("40 answers to %c are %v, want both texts: the repeats of one request vary", c, first[c])
		}
	}
}

func TestRulesRoute(t *testing.T) {
	file := filepath.Join(t.TempDir(), "rules.json")
	if err := os.WriteFile(file, []byte(`[{"model": "m-1", "text": "from the file"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	fs := flag.NewFlagSet("fakevendor", flag.ContinueOnError)
	apply := DefineFlags(fs)
	if err := fs.Parse([]string{"-rules", file}); err != nil {
		t.Fatal(err)
	}
	v := Start(t)
	if err := apply(v); err != nil {
		t.Fatal(err)
	}
	const start = `[{"model":"m-1","text":"from the file"}]`
	list := func() string {
		t.Helper()
		status, _, body := fakeCall(t, v, "GET", "/_fake/rules", "")
		if status != 200 {
			t.Fatalf("GET: %d %s", status, body)
		}
		return string(body)
	}
	if got := list(); got != start {
		t.Fatalf("start rules: %s", got)
	}

	for _, bad := range []string{
		`[{"count": 2}]`,
		`[{"text": "x"}, {"delay": "soon"}]`,
		`[{"modle": "m-1"}]`,
		`[{"flip": {"share": 2, "text": "x"}}]`,
		`[{"flip": {"shar": 0.5}}]`,
		`[{"fields": {"a": [}}]`,
		`{"text": "x"}`,
		`null`,
	} {
		status, _, body := fakeCall(t, v, "PUT", "/_fake/rules", bad)
		if e, _ := fakeJSON(t, body)["error"].(string); status != 400 || e == "" {
			t.Fatalf("%s: %d %s", bad, status, body)
		}
	}
	if got := list(); got != start {
		t.Fatalf("a refused PUT changed the rules: %s", got)
	}
	if status, h, _ := fakeCall(t, v, "POST", "/_fake/rules", "[]"); status != 405 || h.Get("Allow") != "GET, PUT" {
		t.Fatalf("POST: %d %v", status, h)
	}

	full := `[{"body":"{}","contains":"a","delay":"1ms","fields":{"dimensions":"8"},"finish_reason":"length",` +
		`"flip":{"share":0.5,"text":"w"},"headers":{"X-A":"b"},"model":"e-1","path":"/v1/embeddings","retry_after":"2",` +
		`"status":503,"stream":{"break_after":1,"gap":"2ms","pieces":["p"],"reasoning":["r"]},"text":"t",` +
		`"usage":{"prompt":40,"completion":2,"cached":10,"reasoning":1,"cache_write":20,"cache_write_long":5,"cost":0.5,"completion_span":3}},{"text":"rest"}]`
	if status, _, body := fakeCall(t, v, "PUT", "/_fake/rules", full); status != 200 || string(body) != `{"rules":2}` {
		t.Fatalf("PUT: %d %s", status, body)
	}
	if got := list(); got != full {
		t.Fatalf("GET lists\n%s\nwant\n%s", got, full)
	}
	if got := ask(t, v, chatFor("m-1", "hi")); got != "rest" {
		t.Fatalf("after the PUT: %q", got)
	}

	fakeCall(t, v, "POST", "/_fake/reset", "")
	if got := list(); got != start {
		t.Fatalf("after reset: %s", got)
	}
	if got := ask(t, v, chatFor("m-1", "hi")); got != "from the file" {
		t.Fatalf("after reset: %q", got)
	}
	if _, _, body := fakeCall(t, v, "PUT", "/_fake/rules", `[]`); string(body) != `{"rules":0}` || list() != `[]` {
		t.Fatalf("[]: %s", body)
	}

	// A vendor started in Go starts with no rules: reset clears what SetRules set.
	g := Start(t)
	g.SetRules([]Rule{{Reply: Reply{Text: "x"}}})
	g.Reset()
	if got := ask(t, g, chatFor("m-1", "hi")); got != defaultText {
		t.Fatalf("after reset: %q", got)
	}
}

// A request refused for its key or its missing model, GET /v1/models and /hook take no rule, even one that
// matches every request.
func TestRulesSkipRefusedAndOwnPaths(t *testing.T) {
	v := Start(t)
	v.Key = "sk-a"
	v.SetRules([]Rule{{Reply: Reply{Status: 503}}})
	v.SetMissing("old-1")
	v.SetModels(Model{ID: "m-1"})
	key := []string{"Authorization", "Bearer sk-a"}
	if status, _, b := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("old-1", "hi"), key...); status != 404 {
		t.Fatalf("missing model: %d %s", status, b)
	}
	if status, _, b := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi"), "Authorization", "Bearer sk-b"); status != 401 {
		t.Fatalf("refused key: %d %s", status, b)
	}
	status, _, b := fakeCall(t, v, "GET", "/v1/models", "", key...)
	if data, _ := fakeJSON(t, b)["data"].([]any); status != 200 || len(data) != 1 {
		t.Fatalf("models: %d %s", status, b)
	}
	if status, _, b := fakeCall(t, v, "POST", "/hook/x", `{}`); status != 200 || string(b) != "{}" {
		t.Fatalf("hook: %d %s", status, b)
	}
	if status, _, b := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi"), key...); status != 503 {
		t.Fatalf("the rule does not answer an accepted request: %d %s", status, b)
	}
}

// Rules parse a request body only when one has a condition on it, and then once: matching costs about one
// json.Unmarshal of the body, measured in allocations.
func TestRulesParseTheBodyOnce(t *testing.T) {
	var raw strings.Builder
	raw.WriteString(`{"model":"m-1"`)
	for i := range 200 {
		fmt.Fprintf(&raw, `,"f%d":"v%d"`, i, i)
	}
	raw.WriteString(`}`)
	req := &Request{Path: "/v1/chat/completions", Body: []byte(raw.String())}
	v := &Vendor{}
	take := func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.take(req)
	}
	var one any
	parse := testing.AllocsPerRun(20, func() { _ = json.Unmarshal(req.Body, &one) })

	v.SetRules([]Rule{{Path: "/v1/embeddings"}, {Path: "/v1/chat/completions"}})
	if n := testing.AllocsPerRun(20, take); n > 2 {
		t.Fatalf("rules with only a path: %v allocations, want no parse (one parse is %v)", n, parse)
	}
	v.SetRules([]Rule{{Model: "m-2"}, {Contains: "nowhere"}, {Model: "m-1", Contains: "v7", Fields: map[string]string{"f9": "v9"}}})
	if r, ok := v.rule(req.Path, &body{raw: req.Body}); !ok || r.Status != 0 {
		t.Fatal("the third rule does not match")
	}
	if n := testing.AllocsPerRun(20, take); n > 1.2*parse { // two parses cost about 1.45 here
		t.Fatalf("rules with model, contains and fields: %v allocations, one parse is %v", n, parse)
	}
}

func TestRulesFileErrors(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`[{"count": 1}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	two := filepath.Join(dir, "two.json")
	if err := os.WriteFile(two, []byte(`[{"text": "a"}] [{"text": "b"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{bad, two, filepath.Join(dir, "none.json")} {
		fs := flag.NewFlagSet("fakevendor", flag.ContinueOnError)
		apply := DefineFlags(fs)
		if err := fs.Parse([]string{"-rules", file}); err != nil {
			t.Fatal(err)
		}
		if err := apply(Start(t)); err == nil || !strings.Contains(err.Error(), file) {
			t.Fatalf("%s: %v", file, err)
		}
	}
}
