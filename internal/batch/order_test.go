// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// In package batch, as prefixOrder and hintedPrefix are not exported. The warm's own tests start a server, which
// this package's tests cannot import: they are in warm_test.go, in package batch_test, and use SetWarmWait.

// SetWarmWait sets the most a chunk's warms hold up its submit until the test ends. A test that calls it must not
// run in parallel.
func SetWarmWait(t testing.TB, d time.Duration) {
	t.Helper()
	prev := warmWait
	warmWait = d
	t.Cleanup(func() { warmWait = prev })
}

func textPart(s string) core.ContentPart { return core.ContentPart{Type: core.PartText, Text: s} }

func userMsg(s string) core.Message {
	return core.Message{Role: core.RoleUser, Content: []core.ContentPart{textPart(s)}}
}

// chatItem is a chat item with tools named tools (none for ""), system prompt system and first message first.
func chatItem(tools, system, first string) core.BatchItem {
	r := &core.Request{Messages: []core.Message{userMsg(first)}}
	if tools != "" {
		r.Tools = []core.Tool{{Name: tools}}
	}
	if system != "" {
		r.System = []core.ContentPart{textPart(system)}
	}
	return core.BatchItem{CustomID: fmt.Sprintf("r%s-1", first), Type: core.TypeChat, Request: r}
}

// together reports whether the items at indexes want sit next to each other in order, in want's order.
func together(order []int, want ...int) bool {
	at := slices.Index(order, want[0])
	if at < 0 || at+len(want) > len(order) {
		return false
	}
	return slices.Equal(order[at:at+len(want)], want)
}

// adjacent reports whether the items at indexes want sit next to each other, in any order.
func adjacent(order []int, want ...int) bool {
	var at []int
	for _, i := range want {
		at = append(at, slices.Index(order, i))
	}
	slices.Sort(at)
	return at[0] >= 0 && at[len(at)-1]-at[0] == len(want)-1
}

func TestOrderGroupsSharedSystemPrompts(t *testing.T) {
	var items []core.BatchItem
	for i := range 10 {
		system := "system prompt A"
		if i%2 == 1 {
			system = "system prompt B"
		}
		items = append(items, chatItem("", system, fmt.Sprintf("message %d", i)))
	}
	order := prefixOrder{}.Order(items)
	if !together(order, 0, 2, 4, 6, 8) || !together(order, 1, 3, 5, 7, 9) {
		t.Fatalf("order %v: the A items and the B items are not each together in index order", order)
	}
}

func TestOrderComparesToolsFirst(t *testing.T) {
	items := []core.BatchItem{
		chatItem("tool_x", "system A", "m"), chatItem("tool_y", "system A", "m"),
		chatItem("tool_x", "system B", "m"), chatItem("tool_y", "system B", "m"),
	}
	order := prefixOrder{}.Order(items)
	if !adjacent(order, 0, 2) || !adjacent(order, 1, 3) {
		t.Fatalf("order %v: the items with the same tools are not next to each other", order)
	}
}

func TestOrderSharedFirstMessageInsideRun(t *testing.T) {
	var items []core.BatchItem
	for i := range 6 {
		items = append(items, chatItem("", "one system prompt", fmt.Sprintf("M%d", i%2+1)))
	}
	order := prefixOrder{}.Order(items)
	if !together(order, 0, 2, 4) || !together(order, 1, 3, 5) {
		t.Fatalf("order %v: the M1 items and the M2 items are not each together", order)
	}
}

func TestOrderKeepsEmbeddings(t *testing.T) {
	var items []core.BatchItem
	for i := range 5 {
		items = append(items, core.BatchItem{CustomID: fmt.Sprintf("r%d-1", i), Type: core.TypeEmbedding,
			Embed: &core.EmbedRequest{Input: []string{fmt.Sprintf("text %d", 4-i)}}})
	}
	if order := (prefixOrder{}).Order(items); !slices.Equal(order, []int{0, 1, 2, 3, 4}) {
		t.Fatalf("order %v, want 0 to 4", order)
	}
}

// Rows that share no prefix keep their sequence order: the sort moves a row only to join an earlier one.
func TestOrderKeepsSequenceWhenNothingShared(t *testing.T) {
	var items []core.BatchItem
	for i := range 8 {
		items = append(items, chatItem("", "", fmt.Sprintf("message %d", 7-i)))
	}
	if order := (prefixOrder{}).Order(items); !slices.Equal(order, upTo(8)) {
		t.Fatalf("order %v, want 0 to 7", order)
	}
	items = append(items, chatItem("", "", "message 7")) // shares item 0's first message
	if order := (prefixOrder{}).Order(items); !slices.Equal(order, []int{0, 8, 1, 2, 3, 4, 5, 6, 7}) {
		t.Fatalf("order %v, want item 8 next to item 0 and the rest in order", order)
	}
}

func TestOrderIsAPermutation(t *testing.T) {
	var items []core.BatchItem
	for i := range 50 {
		switch i % 5 {
		case 0:
			items = append(items, core.BatchItem{Type: core.TypeEmbedding, Embed: &core.EmbedRequest{Input: []string{"e"}}})
		case 1:
			items = append(items, chatItem("tool_x", "", fmt.Sprintf("m%d", i%3)))
		case 2:
			items = append(items, core.BatchItem{Type: core.TypeChat, Request: &core.Request{System: []core.ContentPart{textPart("s")}}})
		default:
			items = append(items, chatItem("", fmt.Sprintf("system %d", i%4), fmt.Sprintf("m%d", i%7)))
		}
	}
	order := prefixOrder{}.Order(items)
	if sorted := slices.Sorted(slices.Values(order)); len(order) != 50 || !slices.Equal(sorted, upTo(50)) {
		t.Fatalf("order %v is not a permutation of 0 to 49", order)
	}
	if again := (prefixOrder{}).Order(items); !slices.Equal(order, again) {
		t.Fatalf("two orders differ: %v and %v", order, again)
	}
}

func upTo(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

// The hinted prefix is the request up to and including its last part with a cache hint: two requests that differ
// only after it share it, a request with no hint has none, and a hint later in the request makes another prefix.
func TestHintedPrefix(t *testing.T) {
	hint := &core.CacheHint{}
	base := func(first string) *core.Request {
		return &core.Request{
			Tools:    []core.Tool{{Name: "lookup"}},
			System:   []core.ContentPart{{Type: core.PartText, Text: "long system prompt", Cache: hint}},
			Messages: []core.Message{userMsg(first)},
		}
	}
	a, b := hintedPrefix(base("ticket 1")), hintedPrefix(base("ticket 2"))
	if a == "" || a != b {
		t.Fatalf("a system hint: prefixes %q and %q, want one shared", a, b)
	}

	unhinted := base("ticket 1")
	unhinted.System[0].Cache = nil
	if p := hintedPrefix(unhinted); p != "" {
		t.Fatalf("no hint: prefix %q, want none", p)
	}

	other := base("ticket 1")
	other.System = []core.ContentPart{{Type: core.PartText, Text: "another system prompt", Cache: hint}}
	if p := hintedPrefix(other); p == "" || p == a {
		t.Fatalf("another system prompt: prefix %q, want one of its own", p)
	}

	// A hint on the first message: the message is part of the prefix, so the two requests differ.
	m1, m2 := base("ticket 1"), base("ticket 2")
	for _, r := range []*core.Request{m1, m2} {
		r.Messages[0].Content[0].Cache = hint
	}
	if p1, p2 := hintedPrefix(m1), hintedPrefix(m2); p1 == "" || p1 == p2 || p1 == a {
		t.Fatalf("a message hint: prefixes %q and %q", p1, p2)
	}

	// A hint on a tool only: the system prompt is not part of the prefix.
	t1, t2 := base("ticket 1"), base("ticket 2")
	t1.System[0].Cache, t2.System[0].Cache = nil, nil
	t2.System[0].Text = "a different system prompt"
	t1.Tools[0].Cache, t2.Tools[0].Cache = hint, hint
	if p1, p2 := hintedPrefix(t1), hintedPrefix(t2); p1 == "" || p1 != p2 {
		t.Fatalf("a tool hint: prefixes %q and %q, want one shared", p1, p2)
	}

	// The same prefix as call.go's cacheKey walk: a later message with a hint carries the earlier ones.
	long := base("ticket 1")
	long.Messages = append(long.Messages, core.Message{Role: core.RoleAssistant, Content: []core.ContentPart{textPart("ok")}},
		core.Message{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "more", Cache: hint}, textPart("after")}})
	short := base("ticket 1")
	short.Messages = append(short.Messages, core.Message{Role: core.RoleAssistant, Content: []core.ContentPart{textPart("ok")}},
		core.Message{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "more", Cache: hint}}})
	if p1, p2 := hintedPrefix(long), hintedPrefix(short); p1 == "" || p1 != p2 || p1 == a {
		t.Fatalf("a hint on a later message: prefixes %q and %q, want one shared, not the system's", p1, p2)
	}
}
