// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// MapSpanCaptureOffForTest is MapSpanForTest with capture off for the span: it keeps only what the capture-off
// allowlist, with keep added as keep_attributes, names.
func MapSpanCaptureOffForTest(raw *tracepb.Span, resource, own Attrs, keep []string) core.SpanRecord {
	s := &spanIn{raw: raw, resource: resource, own: own, keep: newKeepSet(keep), span: &Span{
		Name: raw.GetName(), TraceID: hex.EncodeToString(raw.GetTraceId()), SpanID: hex.EncodeToString(raw.GetSpanId()),
		Start: unixNano(raw.GetStartTimeUnixNano()), End: unixNano(raw.GetEndTimeUnixNano()),
	}}
	return mapSpanRecord(s)
}

// Every attribute a span field, a family's row field or a family's type rule reads is on the built-in allowlist, so
// capture off never changes a span's columns or the trace filters that read them (agent, tool, user, session, ...).
// The event attributes kept with capture on are on it too.
func TestAllowlistHoldsEveryField(t *testing.T) {
	k := newKeepSet(nil)
	check := func(where, name string) {
		if !k.allows(name) {
			t.Errorf("%s reads %s, which the capture-off allowlist does not hold", where, name)
		}
	}
	for fam, r := range spanFamilies {
		for _, names := range r.Fields {
			for _, n := range names {
				check("span family "+fam, n)
			}
		}
	}
	for _, names := range generalFields {
		for _, n := range names {
			check("the general fields", n)
		}
	}
	for _, f := range families() {
		for field, names := range f.Fields {
			for _, n := range names {
				if field != FieldCost {
					check("family "+f.Name+"'s "+string(field), attrName(n))
				}
			}
		}
	}
	for _, n := range []string{"gen_ai.operation.name", attrOpenInferenceKind, "traceloop.span.kind", "ai.operationId",
		"langfuse.observation.type", attrServiceName, attrErrorType} {
		check("a type rule or a span column", n)
	}
	for _, n := range eventAttrs {
		check("the event allow-list", n)
	}
}

// The built-in allowlist names no attribute that holds text or money: those never reach a span, whatever the list.
func TestAllowlistNamesNoTextOrMoney(t *testing.T) {
	for _, n := range allowNames {
		if textAttr(n) || costAttr(n) {
			t.Errorf("the allowlist names %s, a text or cost attribute", n)
		}
	}
	for _, p := range allowPrefixes {
		if !strings.HasSuffix(p, ".") {
			t.Errorf("allow prefix %q does not end in .", p)
		}
	}
}

// An entry ending in "." is a prefix, any other an exact name; the built-in list stays under the project's entries;
// nil (capture on) keeps every name.
func TestKeepSetMatches(t *testing.T) {
	k := newKeepSet([]string{"app.step", "app.flags."})
	for name, want := range map[string]bool{
		"app.step": true, "app.step.more": false, "app.stepx": false, "app.flags.beta": true, "app.flags": false,
		"bobr.anything": false, "bobr.metadata.plan": false, "bobr.operation": true, "bobr.trace.name": true,
		"bobr.attempts": true, "gen_ai.usage.input_tokens": true, "service.name": true, "gen_ai.agent.name": true,
		"session.title": false, "gen_ai.prompt": false, "app.note": false, "langfuse.trace.metadata.topic": false,
	} {
		if got := k.allows(name); got != want {
			t.Errorf("allows(%q) = %v, want %v", name, got, want)
		}
	}
	if b := newKeepSet(nil); b.allows("app.step") || b.allows("bobr.metadata.plan") {
		t.Error("the built-in list alone keeps app.step or bobr.metadata.plan")
	}
	if !newKeepSet([]string{"bobr.metadata."}).allows("bobr.metadata.plan") {
		t.Error("keep_attributes bobr.metadata. does not keep bobr.metadata.plan")
	}
	if k.allows("app.step") && newKeepSet(nil).allows("app.flags.beta") {
		t.Error("a project's entries leaked into the built-in list")
	}
	var none *keepSet
	if !none.allows("session.title") {
		t.Error("capture on (no keep set) drops an attribute")
	}
}

// docs/traces.md lists every name and prefix of the built-in allowlist, each in backticks, under its own heading.
func TestAllowlistDocumented(t *testing.T) {
	b, err := os.ReadFile("../../docs/traces.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(b), "### The capture-off allowlist")
	section, _, _ = strings.Cut(section, "\n### ")
	if !ok {
		t.Fatal("docs/traces.md has no section The capture-off allowlist")
	}
	for _, n := range allowNames {
		if !strings.Contains(section, "`"+n+"`") {
			t.Errorf("docs/traces.md's allowlist does not name %s", n)
		}
	}
	for _, p := range allowPrefixes {
		if !strings.Contains(section, "`"+p+"`") {
			t.Errorf("docs/traces.md's allowlist does not name the prefix %s", p)
		}
	}
}
