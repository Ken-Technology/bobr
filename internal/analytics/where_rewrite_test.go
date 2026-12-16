// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"slices"
	"testing"
)

func TestRewriteWhere(t *testing.T) {
	for _, tc := range []struct {
		in, key, from, to, want string
		changed                 bool
	}{
		{"vendor:fake-a", "vendor", "fake-a", "fake-c", "vendor:fake-c", true},
		{"vendor:fake-a,fake-b status:error", "vendor", "fake-a", "fake-c", "vendor:fake-c,fake-b status:error", true},
		{"-vendor:fake-a", "vendor", "fake-a", "fake-c", "-vendor:fake-c", true},
		{"op:support.reply", "operation", "support.reply", "support.answer", "op:support.answer", true},
		{`tenant:"acme corp" operation:"support.reply"`, "operation", "support.reply", "support.answer", `tenant:"acme corp" operation:support.answer`, true},
		{"model:small-1   cost:>0.01", "model", "small-1", "small-2", "model:small-2 cost:>0.01", true},
		{"prompt:support/greeting", "prompt", "support/greeting", "support/welcome", "prompt:support/welcome", true},
		{"group:support", "group", "support", "help desk", `group:"help desk"`, true},
		{"vendor:fake-*", "vendor", "fake-a", "fake-c", "vendor:fake-*", false},
		{"vendor:fake-ab", "vendor", "fake-a", "fake-c", "vendor:fake-ab", false},
		{"vendor_model:fake-a", "vendor", "fake-a", "fake-c", "vendor_model:fake-a", false},
		{"model:small-1   cost:>0.01", "vendor", "small-1", "x", "model:small-1   cost:>0.01", false},
		{"", "vendor", "fake-a", "fake-c", "", false},
		// Every term with the key, each value of it; the other values keep their meaning when written again.
		{`vendor:fake-a -vendor:"fake b",fake-a`, "vendor", "fake-a", "fake-c", `vendor:fake-c -vendor:"fake b",fake-c`, true},
		{`model:small-1,"x\"y"`, "model", "small-1", "small-2", `model:small-2,"x\"y"`, true},
		// A prompt's values carry a version (name@version): each version of the prompt, and every version at once,
		// follow it. Another prompt that starts with the name does not.
		{"prompt:support/greeting@3,support/greeting@12", "prompt", "support/greeting", "support/welcome", "prompt:support/welcome@3,support/welcome@12", true},
		{"prompt:support/greeting@*", "prompt", "support/greeting", "support/welcome", "prompt:support/welcome@*", true},
		{"prompt:support/greeting-old@3 prompt:support/greeting@x", "prompt", "support/greeting", "support/welcome", "prompt:support/greeting-old@3 prompt:support/greeting@x", false},
		{"vendor:fake-a@3", "vendor", "fake-a", "fake-c", "vendor:fake-a@3", false},
		// The spans grain shares the grammar: its keys are not the call keys, and its terms are rewritten the same way.
		{"span_type:tool operation:support.reply", "operation", "support.reply", "support.answer", "span_type:tool operation:support.answer", true},
	} {
		got, changed, err := RewriteWhere(tc.in, tc.key, tc.from, tc.to)
		if err != nil || got != tc.want || changed != tc.changed {
			t.Errorf("RewriteWhere(%q, %s, %s, %s) = %q, %v, %v; want %q, %v", tc.in, tc.key, tc.from, tc.to, got, changed, err, tc.want, tc.changed)
			continue
		}
		if !changed {
			continue
		}
		keys := callKeys
		if tc.key == "operation" && tc.in[:4] == "span" {
			keys = SpanKeys
		}
		filters, err := ParseWhereWith(got, keys)
		if err != nil {
			t.Errorf("%q does not parse back: %v", got, err)
			continue
		}
		found := false
		for _, f := range filters {
			found = found || f.Key == tc.key && slices.ContainsFunc(f.Values, func(v string) bool { return v == tc.to || len(v) > len(tc.to) && v[:len(tc.to)+1] == tc.to+"@" })
		}
		if !found {
			t.Errorf("%q parses to %+v, with no %s value %q", got, filters, tc.key, tc.to)
		}
	}
	for _, bad := range []string{`vendor:"fake-a`, "vendor", "vendor:fake-a\x00"} {
		if got, changed, err := RewriteWhere(bad, "vendor", "fake-a", "fake-c"); err == nil || changed || got != bad {
			t.Errorf("RewriteWhere(%q) = %q, %v, %v; want it unchanged, with an error", bad, got, changed, err)
		}
	}
}
