// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func mustFind(t *testing.T, words ...string) Command {
	t.Helper()
	c, rest, ok := Find(words)
	if !ok || len(rest) != 0 {
		t.Fatalf("Find(%q): %v %v", words, rest, ok)
	}
	return c
}

func TestFind(t *testing.T) {
	c, rest, ok := Find([]string{"vendor", "key", "set", "fake-a", "--value", "x"})
	if !ok || !slices.Equal(c.Path, []string{"vendor", "key", "set"}) || !slices.Equal(rest, []string{"fake-a", "--value", "x"}) {
		t.Fatalf("Find: %v %v %v", c.Path, rest, ok)
	}
	c, rest, ok = Find([]string{"vendor", "add", "fake-a"})
	if !ok || !slices.Equal(c.Path, []string{"vendor", "add"}) || !slices.Equal(rest, []string{"fake-a"}) {
		t.Fatalf("Find: %v %v %v", c.Path, rest, ok)
	}
	for _, words := range [][]string{nil, {"vendor"}, {"nope"}, {"vendor", "key"}} {
		if _, _, ok := Find(words); ok {
			t.Errorf("Find(%q) found a command", words)
		}
	}
}

func TestAllIsSortedAndComplete(t *testing.T) {
	var got []string
	for _, c := range All() {
		got = append(got, strings.Join(c.Path, " "))
	}
	// A property, not the list: a task that adds a command never edits this test.
	if !slices.IsSorted(got) {
		t.Fatalf("All is not sorted by path: %q", got)
	}
	if unique := slices.Compact(slices.Clone(got)); len(unique) != len(got) {
		t.Fatalf("All repeats a path: %q", got)
	}
	for _, want := range []string{"calls list", "group add", "model add", "op add", "op show", "status", "vendor add", "vendor key set"} {
		if !slices.Contains(got, want) {
			t.Errorf("All has no %q: %q", want, got)
		}
	}
	for _, c := range All() {
		// At most three positional args, declared before every other arg: the CLI reads them in that order.
		positional, flags := 0, 0
		for _, a := range c.AllArgs() {
			switch {
			case !a.Positional:
				flags++
			case flags > 0:
				t.Errorf("%v: positional arg %s is declared after a flag", c.Path, a.Name)
			default:
				positional++
			}
		}
		if positional > 3 || c.Summary == "" || c.Build == nil {
			t.Errorf("%v: %d positional args, summary %q", c.Path, positional, c.Summary)
		}
	}
}

func TestUsage(t *testing.T) {
	c := Command{Path: []string{"get"}, Args: []Arg{{Name: "kind", Positional: true}, {Name: "name", Positional: true}, {Name: "x"}}}
	if got := c.Usage(); got != "get <kind> <name>" {
		t.Errorf("Usage = %q, want get <kind> <name>", got)
	}
}

// TestToolName checks the one rule for MCP tool names, and that every command of the catalog gets a valid,
// unique one.
func TestToolName(t *testing.T) {
	if got := ToolName(Command{Path: []string{"vendor", "key", "set"}}); got != "vendor_key_set" {
		t.Errorf("ToolName(vendor key set) = %q, want vendor_key_set", got)
	}
	valid := regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
	seen := map[string]string{}
	for _, c := range All() {
		name, words := ToolName(c), strings.Join(c.Path, " ")
		if !valid.MatchString(name) {
			t.Errorf("bobr %s: tool name %q is not 1 to 128 of A-Z, a-z, 0-9, _, . and -", words, name)
		}
		if other, dup := seen[name]; dup {
			t.Errorf("bobr %s and bobr %s both make the tool name %q", other, words, name)
		}
		seen[name] = words
	}
}

func TestPrepareWrite(t *testing.T) {
	add := mustFind(t, "vendor", "add")
	v := Values{"name": "fake-a", "adapter": "openai", "base-url": "http://127.0.0.1:9901/v1"}
	req, err := add.Prepare(v)
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "PUT" || req.Path != "/admin/v1/objects/vendor/fake-a" || req.Header[core.HeaderReason] != "" ||
		req.Query.Get("dry_run") != "" || req.Header[core.HeaderOnBehalf] != "" {
		t.Fatalf("request: %+v", req)
	}
	body, _ := json.Marshal(req.Body)
	if string(body) != `{"expected_version":0,"spec":{"adapter":"openai","base_url":"http://127.0.0.1:9901/v1","key_ref":"fake-a"}}` {
		t.Fatalf("body: %s", body)
	}

	v["reason"], v["on-behalf-of"], v["dry-run"] = "new vendor", "OPS-1", true
	req, err = add.Prepare(v)
	if err != nil || req.Header[core.HeaderReason] != "new vendor" || req.Header[core.HeaderOnBehalf] != "OPS-1" || req.Query.Get("dry_run") != "true" {
		t.Fatalf("request: %+v %v", req, err)
	}

	delete(v, "adapter")
	if _, err := add.Prepare(v); err == nil || !strings.Contains(err.Error(), "adapter") {
		t.Fatalf("missing --adapter: %v", err)
	}
	if _, err := add.Prepare(Values{"adapter": "openai", "base-url": "x"}); err == nil || !strings.Contains(err.Error(), "name") {
		t.Fatalf("missing name: %v", err)
	}

	v["adapter"], v["note"] = "openai", "a note"
	req, err = add.Prepare(v)
	if err != nil || req.Header[core.HeaderReason] != "a note" {
		t.Fatalf("--note beside --reason: %+v %v; want --note sent", req, err)
	}

	if _, err := add.Prepare(Values{"name": "fake-a", "adapter": "openai", "base-url": "x", "header": []string{"nope"}}); err == nil {
		t.Fatal("a header with no = was accepted")
	}
}

func TestAllArgsOfAWrite(t *testing.T) {
	var names []string
	for _, a := range mustFind(t, "vendor", "key", "set").AllArgs() {
		names = append(names, a.Name)
	}
	for _, want := range []string{"vendor", "value", "note", "reason", "on-behalf-of", "dry-run"} {
		if !slices.Contains(names, want) {
			t.Errorf("AllArgs of vendor key set has no %s: %v", want, names)
		}
	}
	for _, a := range mustFind(t, "op", "show").AllArgs() {
		if a.Name == "note" || a.Name == "reason" || a.Name == "dry-run" {
			t.Errorf("op show, a read, has %s", a.Name)
		}
	}
}

func TestPrepareDefaultsAndSpecs(t *testing.T) {
	req, err := mustFind(t, "op", "add").Prepare(Values{"name": "support.reply", "group": "support",
		"model": "small-1", "thinking": "low", "max-tokens": float64(512)})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(req.Body)
	want := `{"expected_version":0,"spec":{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"low","max_tokens":512}}}`
	if string(body) != want {
		t.Fatalf("op add body:\n got %s\nwant %s", body, want)
	}

	req, err = mustFind(t, "model", "add").Prepare(Values{"name": "small-1",
		"tier": []any{"fake-a", "fake-b=b-small,fake-c"}, "price-input": 1, "thinking-levels": "low, high"})
	if err != nil {
		t.Fatal(err)
	}
	body, _ = json.Marshal(req.Body)
	want = `{"expected_version":0,"spec":{"types":["chat"],"capabilities":{"thinking_levels":["low","high"]},"price":{"input":1},` +
		`"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]},` +
		`{"vendors":[{"vendor":"fake-b","vendor_model":"b-small"},{"vendor":"fake-c","vendor_model":"small-1"}]}]}}`
	if string(body) != want {
		t.Fatalf("model add body:\n got %s\nwant %s", body, want)
	}
	if _, err := mustFind(t, "model", "add").Prepare(Values{"name": "m", "tier": []string{"a,,b"}}); err == nil {
		t.Fatal("an empty vendor in a tier was accepted")
	}

	req, err = mustFind(t, "group", "add").Prepare(Values{"name": "support", "owner": []string{"a@example.com"}, "temperature": 0})
	if err != nil {
		t.Fatal(err)
	}
	body, _ = json.Marshal(req.Body)
	if want = `{"expected_version":0,"spec":{"settings":{"temperature":0},"owners":["a@example.com"]}}`; string(body) != want {
		t.Fatalf("group add body:\n got %s\nwant %s", body, want)
	}
}

// op set given only empty values would send {"settings":{}} and print "is unchanged": a usage error instead.
func TestOpSetEmptyPatch(t *testing.T) {
	set := mustFind(t, "op", "set")
	const want = "give a value for at least one of --model, --thinking, --max-tokens, --temperature, --sensitive, --vendors, " +
		"--cache-response, --cache-ttl, --cache-scope, --cache-sampling, --cache-buckets, --cache-ignore, --cache-plan, --cache-hold, " +
		"--cache-predict: an empty value or 0 changes nothing"
	for _, v := range []Values{
		{"name": "support.reply", "max-tokens": 0},
		{"name": "support.reply", "model": ""},
		{"name": "support.reply", "model": "", "max-tokens": 0}, // --thinking '' is a change: TestOpSetThinkingEmptyClears
	} {
		if _, err := set.Build(v); err == nil || err.Error() != want {
			t.Errorf("op set Build(%v) = %v, want %q", v, err, want)
		}
	}
	// No setting at all keeps its own message.
	if _, err := set.Build(Values{"name": "support.reply"}); err == nil || !strings.HasPrefix(err.Error(), "give at least one of") {
		t.Errorf("op set Build with no setting = %v", err)
	}
	// A temperature of 0 is a value: it is sent.
	req, err := set.Build(Values{"name": "support.reply", "temperature": 0, "max-tokens": 0})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(req.Body)
	if want := `{"patch":{"settings":{"temperature":0}}}`; string(body) != want {
		t.Fatalf("op set --temperature 0 body:\n got %s\nwant %s", body, want)
	}
}

// op set with an empty --thinking sends a null, which clears the level: a switch to a model with no thinking control
// needs it.
func TestOpSetThinkingEmptyClears(t *testing.T) {
	set := mustFind(t, "op", "set")
	for _, c := range []struct {
		v    Values
		want string
	}{
		{Values{"name": "support.reply", "thinking": ""}, `{"patch":{"settings":{"thinking":null}}}`},
		{Values{"name": "support.reply", "model": "", "thinking": "", "max-tokens": 0}, `{"patch":{"settings":{"thinking":null}}}`},
		{Values{"name": "support.reply", "model": "small-2", "thinking": ""}, `{"patch":{"settings":{"model":"small-2","thinking":null}}}`},
		{Values{"name": "support.reply", "thinking": "high"}, `{"patch":{"settings":{"thinking":"high"}}}`},
	} {
		req, err := set.Build(c.v)
		if err != nil {
			t.Errorf("op set %v: %v", c.v, err)
			continue
		}
		if b, _ := json.Marshal(req.Body); string(b) != c.want {
			t.Errorf("op set %v body:\n got %s\nwant %s", c.v, b, c.want)
		}
	}
}

// op set --sensitive and --vendors (L2): each is a change on its own, --sensitive=false and an empty --vendors included.
func TestOpSetSensitiveAndVendors(t *testing.T) {
	set := mustFind(t, "op", "set")
	for _, c := range []struct {
		v    Values
		want string
	}{
		{Values{"sensitive": true}, `{"patch":{"sensitive":true}}`},
		{Values{"sensitive": false}, `{"patch":{"sensitive":false}}`},
		{Values{"vendors": []string{"fake-b,fake-a"}}, `{"patch":{"settings":{"vendors":["fake-b","fake-a"]}}}`},
		{Values{"vendors": []any{"fake-b", " fake-a "}}, `{"patch":{"settings":{"vendors":["fake-b","fake-a"]}}}`},
		{Values{"vendors": []string{""}}, `{"patch":{"settings":{"vendors":null}}}`},
		{Values{"vendors": []any{}}, `{"patch":{"settings":{"vendors":null}}}`},
		{Values{"vendors": []string{"fake-a"}, "model": "small-1", "sensitive": true},
			`{"patch":{"sensitive":true,"settings":{"model":"small-1","vendors":["fake-a"]}}}`},
		{Values{"sensitive": false, "max-tokens": 0}, `{"patch":{"sensitive":false}}`},
	} {
		c.v["name"], c.v["reason"] = "support.reply", "r"
		req, err := set.Prepare(c.v)
		if err != nil {
			t.Errorf("op set %v: %v", c.v, err)
			continue
		}
		if body, _ := json.Marshal(req.Body); string(body) != c.want {
			t.Errorf("op set %v body:\n got %s\nwant %s", c.v, body, c.want)
		}
	}
	if _, err := set.Build(Values{"name": "support.reply", "vendors": []string{"fake-a,,fake-b"}}); err == nil || !strings.Contains(err.Error(), "empty vendor") {
		t.Errorf("op set --vendors fake-a,,fake-b: %v", err)
	}
	if _, err := set.Build(Values{"name": "support.reply"}); err == nil || !strings.Contains(err.Error(), "--sensitive, --vendors") {
		t.Errorf("op set with nothing: %v", err)
	}
}

func TestRegisterPanicsOnDuplicate(t *testing.T) {
	before := len(commands)
	defer func() {
		if recover() == nil {
			t.Fatal("register of a duplicate path did not panic")
		}
		if len(commands) != before {
			t.Fatal("a duplicate was added")
		}
	}()
	register(Command{Path: []string{"status"}})
}

// A float flag refuses NaN and Inf, which strconv parses: op set --temperature NaN would send what JSON cannot carry.
func TestParseValueRefusesNaNAndInf(t *testing.T) {
	for _, s := range []string{"NaN", "nan", "Inf", "+Inf", "-inf", "Infinity", "1e400"} {
		if x, err := ParseValue(ArgFloat, s); err == nil || err.Error() != `"`+s+`" is not a number` {
			t.Errorf("ParseValue(ArgFloat, %q) = %v, %v; want the error %q is not a number", s, x, err, s)
		}
	}
	if x, err := ParseValue(ArgFloat, "0.5"); err != nil || x != 0.5 {
		t.Errorf("ParseValue(ArgFloat, 0.5) = %v, %v", x, err)
	}
}

// otel test exits 0 when the exporter took the span, 7 when it did not, and 8 on an answer with no ok,
// which it cannot read: a CI gate never passes on it.
func TestOtelTestExit(t *testing.T) {
	exit := mustFind(t, "otel", "test").Exit
	for body, want := range map[string]int{
		`{"exporter":"local","ok":true,"status":200}`:                      0,
		`{"exporter":"local","ok":false,"status":401,"message":"refused"}`: 7,
		`{"ok": "yes"}`:      8,
		`{"changed": false}`: 8,
		`{}`:                 8,
		`not json`:           8,
	} {
		if got := exit([]byte(body)); got != want {
			t.Errorf("otel test Exit(%s) = %d, want %d", body, got, want)
		}
	}
}

func TestValues(t *testing.T) {
	v := Values{"i": float64(3), "f": 2, "l": []any{"a", "b"}, "s": "x", "b": true}
	if v.Int("i") != 3 || v.Float("f") != 2 || !slices.Equal(v.List("l"), []string{"a", "b"}) ||
		v.String("s") != "x" || !v.Bool("b") || !v.Has("s") || v.Has("nope") || v.String("nope") != "" {
		t.Fatalf("Values: %v", v)
	}
}
