// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package mapped

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestCompileRefusesBadExpressions(t *testing.T) {
	if _, err := compile("request", `{"a": `); err == nil {
		t.Fatal("a syntax error compiled")
	}
	_, err := compileMapping(core.Mapping{Path: "/x", Request: `"text"`, Response: `{"a": 1}`})
	if err == nil || !strings.Contains(err.Error(), "request: must give a map, gives string") {
		t.Fatalf("a request that gives a string: %v", err)
	}
	_, err = compileMapping(core.Mapping{Path: "/x", Request: `{"a": 1}`, Response: `{"a": `})
	if err == nil || !strings.HasPrefix(err.Error(), "response: ") {
		t.Fatalf("a response syntax error does not name the field: %v", err)
	}
	if _, err := compile("error", `{"a": 1}`); err == nil {
		t.Fatal("an error mapping that gives a map compiled")
	}
	if _, err := compile("request", `{"subjects": req.items.map(i, i.id)}`); err != nil {
		t.Fatalf("a request that gives a map: %v", err)
	}
	if _, err := compile("error", `resp.status == 402 ? "billing" : ""`); err != nil {
		t.Fatalf("an error that gives a string: %v", err)
	}
	if _, err := compile("response", `resp.body`); err != nil {
		t.Fatalf("a dyn response: %v", err)
	}
}

func TestNoClockNetworkOrFile(t *testing.T) {
	for _, expr := range []string{`{"t": now()}`, `{"t": time.now()}`, `{"t": http.get("x")}`, `{"t": file("x")}`} {
		if _, err := compile("request", expr); err == nil {
			t.Errorf("%s compiled", expr)
		}
	}
}

// items is a req value with n items, ids i0, i1, ...
func items(n int) map[string]any {
	list := make([]any, n)
	for i := range list {
		list[i] = map[string]any{"id": fmt.Sprintf("i%d", i)}
	}
	return map[string]any{"items": list}
}

func TestCostLimitStops(t *testing.T) {
	p, err := compile("request", `{"pairs": req.items.map(a, req.items.map(b, a.id + b.id))}`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = eval(context.Background(), p, map[string]any{"req": items(2000), "model": ""})
	if err == nil || !strings.Contains(err.Error(), "cost limit") {
		t.Fatalf("2,000 items: %v, want a cost-limit error", err)
	}
	v, err := eval(context.Background(), p, map[string]any{"req": items(3), "model": ""})
	if err != nil {
		t.Fatalf("3 items: %v", err)
	}
	if pairs := v.(map[string]any)["pairs"].([]any); len(pairs) != 3 || pairs[0].([]any)[1] != "i0i1" {
		t.Fatalf("3 items: %v", v)
	}
}

func TestDeadlineStops(t *testing.T) {
	p, err := compile("request", `{"n": req.items.filter(i, i.id.startsWith("i")).size()}`)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := eval(ctx, p, map[string]any{"req": items(50_000), "model": ""}); err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("a cancelled context: %v, want the evaluation interrupted", err)
	}
	v, err := eval(context.Background(), p, map[string]any{"req": items(500), "model": ""})
	if err != nil || v.(map[string]any)["n"] != float64(500) {
		t.Fatalf("with a live context: %v %v", v, err)
	}
}

// resetCache empties the compile cache.
func resetCache() {
	cache.Lock()
	clear(cache.m)
	cache.Unlock()
}

func cached() int {
	cache.Lock()
	defer cache.Unlock()
	return len(cache.m)
}

func TestCacheByMapping(t *testing.T) {
	resetCache()
	t.Cleanup(resetCache)
	m := core.Mapping{Path: "/score", Request: `{"a": 1}`, Response: `{"b": 2}`}
	p1, err := compileMapping(m)
	if err != nil {
		t.Fatal(err)
	}
	p2, _ := compileMapping(m)
	if p1 != p2 {
		t.Fatal("one mapping compiled twice gave two programs")
	}
	m.Request = `{"a": 2}`
	if p3, _ := compileMapping(m); p3 == p1 {
		t.Fatal("a changed mapping gave the old programs")
	}

	resetCache()
	for i := range maxCached {
		if _, err := compileMapping(core.Mapping{Path: "/x", Request: fmt.Sprintf(`{"n": %d}`, i), Response: `{}`}); err != nil {
			t.Fatal(err)
		}
	}
	if n := cached(); n != 1000 {
		t.Fatalf("after 1,000 distinct mappings the cache holds %d, want 1000", n)
	}
	if _, err := compileMapping(core.Mapping{Path: "/x", Request: `{"n": -1}`, Response: `{}`}); err != nil {
		t.Fatal(err)
	}
	if n := cached(); n != 1 {
		t.Fatalf("the next mapping leaves %d in the cache, want 1", n)
	}
}
