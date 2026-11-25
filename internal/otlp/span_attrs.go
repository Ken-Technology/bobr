// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"bytes"
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/redact"
)

// Reading a span's fields, tags, trace metadata, attributes and events from its attributes, with the cuts, the
// secret redactor and the guards that keep text and money out of every column (observability task 42).

// The limits of a span row.
const (
	maxTag            = 64       // bytes a tag
	maxTags           = 20       // tags a span
	maxMetaKeys       = 50       // trace metadata keys
	maxMetaValue      = 1 << 10  // bytes a trace metadata value
	maxMetaTotal      = 8 << 10  // bytes of trace metadata keys and values in all
	maxAttrValue      = 4 << 10  // bytes an attribute value
	maxAttrsTotal     = 16 << 10 // bytes of attribute keys and values in all
	maxEvents         = 128      // events a span
	attrBobrSensitive = "bobr.sensitive"
)

// eventAttrs are the only event attributes kept. exception.message and exception.stacktrace are text.
var eventAttrs = []string{"exception.type", "gen_ai.evaluation.name", "gen_ai.evaluation.score.value", "gen_ai.evaluation.score.label"}

// textNames and textPrefixes are the attributes task 44 reads as text, beside every family's TextSource.
var (
	textNames = []string{
		"bobr.input", "bobr.output",
		"gen_ai.system_instructions", "gen_ai.input.messages", "gen_ai.tool.call.arguments", "gen_ai.tool.definitions",
		"gen_ai.retrieval.query.text", "gen_ai.output.messages", "gen_ai.tool.call.result", "gen_ai.retrieval.documents",
		"traceloop.entity.input", "traceloop.entity.output",
		"langfuse.observation.input", "langfuse.trace.input", "langfuse.observation.output", "langfuse.trace.output",
		"langfuse.observation.status_message",
		"ai.prompt", "ai.prompt.messages", "ai.toolCall.args", "ai.response.text", "ai.response.object",
		"ai.response.toolCalls", "ai.toolCall.result",
		"input.value", "output.value",
		"mlflow.spanInputs", "mlflow.spanOutputs",
	}
	textPrefixes = []string{"gen_ai.prompt.", "gen_ai.completion.", "llm.input_messages.", "llm.output_messages.", "retrieval.documents."}
)

// guards are the sets textAttr, costAttr and fieldAttr read, built once from the registered families.
var guards struct {
	once              sync.Once
	text, cost, field map[string]bool
	textPrefixes      []string
}

func loadGuards() {
	guards.once.Do(func() {
		guards.text, guards.cost, guards.field = map[string]bool{}, map[string]bool{}, map[string]bool{}
		guards.textPrefixes = slices.Clone(textPrefixes)
		for _, n := range textNames {
			guards.text[n] = true
		}
		for _, f := range families() {
			for _, src := range f.Text {
				guards.text[src.Attr] = true
				if src.Shape == TextIndexed {
					guards.textPrefixes = append(guards.textPrefixes, src.Attr+".")
				}
			}
			for _, a := range f.Fields[FieldCost] {
				guards.cost[attrName(a)] = true
			}
		}
		for _, r := range spanFamilies {
			for _, names := range r.Fields {
				for _, n := range names {
					guards.field[n] = true
				}
			}
		}
	})
}

// attrName is the attribute a Fields entry reads: "attr" of "attr#key".
func attrName(entry string) string {
	name, _, _ := strings.Cut(entry, "#")
	return name
}

// textAttr reports whether an attribute holds text (requirement 5): it never goes into a column.
func textAttr(name string) bool {
	loadGuards()
	if guards.text[name] {
		return true
	}
	for _, p := range guards.textPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// costAttr reports whether an attribute is a cost any registered family reads (FieldCost).
func costAttr(name string) bool {
	loadGuards()
	return guards.cost[name]
}

// fieldAttr reports whether a span field reads the attribute; it is then never a trace metadata key.
func fieldAttr(name string) bool {
	loadGuards()
	return guards.field[name]
}

// firstOf answers the first value that is not "" by requirement 1's order: the span's own attributes over
// names(f) of every family by rank then general, then the same over the resource's. service.version is read
// only from the resource. It also answers the attribute the value came from ("" when none).
func firstOf(s *spanIn, names func(*Family) []string, general []string) (value, from string) {
	for pass, attrs := range []Attrs{s.own, s.resource} {
		for _, fam := range families() {
			for _, n := range names(fam) {
				if v := read(attrs, n); v != "" {
					return v, attrName(n)
				}
			}
		}
		for _, n := range general {
			if pass == 0 && n == attrServiceVersion {
				continue
			}
			if v := read(attrs, n); v != "" {
				return v, n
			}
		}
	}
	return "", ""
}

// readField answers the first value for f by requirement 1's order: the span's own attributes over every
// family by rank then the general names; then the same over the resource's attributes. It also answers the
// attribute name the value came from ("" when none).
func readField(s *spanIn, f spanField) (value, from string) {
	return firstOf(s, func(fam *Family) []string { return spanFamilies[fam.Name].Fields[f] }, generalFields[f])
}

// modelOf answers the first model over every registered family's FieldModel list by rank, own then resource.
func modelOf(s *spanIn) (value, from string) {
	return firstOf(s, func(fam *Family) []string { return fam.Fields[FieldModel] }, nil)
}

// cut answers s cut to at most n bytes at a UTF-8 character boundary.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// keep is a string as a JSON column keeps it: without NUL, which Postgres refuses in jsonb, through the
// secret redactor, then cut to n bytes.
func keep(s string, n int) string {
	return cut(redact.Text(strings.ReplaceAll(s, "\x00", "")), n)
}

// fieldText is a field read from an attribute: through the secret redactor, without control characters, cut
// to 256 bytes.
func fieldText(s string) string { return clip(redact.Text(s)) }

// readTags answers the tags (requirement 2's rule) and the attribute they came from.
func readTags(s *spanIn) (tags []string, from string) {
	v, from := readField(s, sfTags)
	if v == "" {
		return nil, ""
	}
	var list []string
	if json.Unmarshal([]byte(v), &list) != nil {
		list = []string{v}
	}
	seen := map[string]bool{}
	for _, t := range list {
		t = strings.TrimSpace(keep(strings.TrimSpace(t), maxTag))
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		if tags = append(tags, t); len(tags) == maxTags {
			break
		}
	}
	return tags, from
}

// readMetadata answers the trace metadata and every attribute name it took.
func readMetadata(s *spanIn) (meta map[string]string, took map[string]bool) {
	meta, took = map[string]string{}, map[string]bool{}
	total := 0
	add := func(key, value string) {
		k, v := keep(key, maxMetaTotal), keep(value, maxMetaValue)
		if _, dup := meta[k]; dup || k == "" || v == "" || len(meta) == maxMetaKeys || total+len(k)+len(v) > maxMetaTotal {
			return
		}
		meta[k], total = v, total+len(k)+len(v)
	}
	for _, fam := range families() {
		for _, prefix := range spanFamilies[fam.Name].Metadata {
			for _, attrs := range []Attrs{s.own, s.resource} {
				var names []string // sorted after the filter: a span holds up to 512 attributes
				for name := range attrs {
					if strings.HasPrefix(name, prefix) && !fieldAttr(name) && !textAttr(name) {
						names = append(names, name)
					}
				}
				slices.Sort(names)
				for _, name := range names {
					took[name] = true
					add(name[len(prefix):], attrs[name])
				}
			}
		}
	}
	for _, fam := range families() {
		for _, name := range spanFamilies[fam.Name].MetadataJSON {
			var obj map[string]json.RawMessage
			if json.Unmarshal([]byte(cmp.Or(s.own[name], s.resource[name])), &obj) != nil || obj == nil {
				continue
			}
			took[name] = true
			for _, k := range slices.Sorted(maps.Keys(obj)) {
				add(k, jsonText(obj[k]))
			}
		}
	}
	if len(meta) == 0 {
		meta = nil
	}
	return meta, took
}

// jsonText is a JSON value as text: a string as is, null as "", any other value as its compact JSON.
func jsonText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	if string(raw) == "null" {
		return ""
	}
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return string(raw)
	}
	return b.String()
}

// readAttributes answers every attribute not in used, not text, not a cost, not bobr.call_id or
// bobr.sensitive: the span's own under their names, the resource's as "resource.<name>".
func readAttributes(s *spanIn, used map[string]bool) map[string]string {
	var out map[string]string
	total := 0
	for _, src := range []struct {
		attrs  Attrs
		prefix string
	}{{s.own, ""}, {s.resource, "resource."}} {
		for _, name := range slices.Sorted(maps.Keys(src.attrs)) {
			if used[name] || textAttr(name) || costAttr(name) || name == attrBobrCallID || name == attrBobrSensitive {
				continue
			}
			k, v := keep(src.prefix+name, maxAttrsTotal), keep(src.attrs[name], maxAttrValue)
			if total+len(k)+len(v) > maxAttrsTotal {
				return out
			}
			if out == nil {
				out = map[string]string{}
			}
			out[k], total = v, total+len(k)+len(v)
		}
	}
	return out
}

// readEvents answers the span's first 128 events with the allow-listed attributes.
func readEvents(s *spanIn) []core.SpanEvent {
	evs := s.raw.GetEvents()
	if len(evs) == 0 {
		return nil
	}
	out := make([]core.SpanEvent, 0, min(len(evs), maxEvents))
	for _, ev := range evs[:min(len(evs), maxEvents)] {
		e := core.SpanEvent{Name: clip(ev.GetName()), At: unixNano(ev.GetTimeUnixNano())}
		a := Attrs{}
		addAttrs(a, ev.GetAttributes())
		for _, k := range eventAttrs {
			if v, ok := a[k]; ok {
				if e.Attributes == nil {
					e.Attributes = map[string]string{}
				}
				e.Attributes[k] = keep(v, maxText)
			}
		}
		out = append(out, e)
	}
	return out
}
