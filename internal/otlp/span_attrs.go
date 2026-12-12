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

	// keepRoom is how many bytes past a cut are still read for secrets, so a secret that crosses the cut is
	// masked. Nothing past it is read: all spans of a resource share its values, so the redactor never runs
	// over a whole long value once per span.
	keepRoom = 512
	// maxParse is the longest tags or metadata value parsed as JSON; a longer one is not parsed. The trace
	// metadata holds at most 8 KiB.
	maxParse = 8 << 10
	// maxWord is the most of a type, level or kind value that is lowercased: no valid one is that long.
	maxWord = 64
	// maxTagsRead is the most elements of a tags array read: the 20 tags come from the first of them.
	maxTagsRead = 256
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
		// Beyond task 44's list: user text these instrumentations also write.
		"ai.value", "ai.values", "ai.response.reasoning", "llm.prompt_template.variables", "reranker.query",
		"exception.message", "exception.stacktrace",
		"ai.result.text", "ai.result.object", "ai.result.toolCalls", "llm.prompts",
	}
	textPrefixes = []string{"gen_ai.prompt.", "gen_ai.completion.", "llm.input_messages.", "llm.output_messages.", "retrieval.documents.",
		"llm.prompts.", "reranker.input_documents.", "reranker.output_documents."}
)

// OpenInference writes each embedded text as embedding.embeddings.<i>.embedding.text.
const textEmbeddingPrefix, textEmbeddingSuffix = "embedding.embeddings.", ".embedding.text"

// costPrefix names OpenInference's cost attributes, llm.cost.prompt and llm.cost.completion beside the
// registered llm.cost.total: money lives only on ledger rows.
const costPrefix = "llm.cost."

// guards are the sets textAttr, costAttr, fieldAttr and namingAttr read, built once from the registered families.
var guards struct {
	once                      sync.Once
	text, cost, field, naming map[string]bool
	textPrefixes              []string
}

func loadGuards() {
	guards.once.Do(func() {
		guards.text, guards.cost, guards.field, guards.naming = map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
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
			for f, names := range r.Fields {
				for _, n := range names {
					guards.field[n] = true
					guards.naming[n] = guards.naming[n] || f == sfTraceName || f == sfTags
				}
			}
		}
		for _, n := range slices.Concat(generalFields[sfTraceName], generalFields[sfTags]) {
			guards.naming[n] = true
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
	return strings.HasPrefix(name, textEmbeddingPrefix) && strings.HasSuffix(name, textEmbeddingSuffix)
}

// costAttr reports whether an attribute is a cost any registered family reads (FieldCost) or an llm.cost. one.
func costAttr(name string) bool {
	loadGuards()
	return guards.cost[name] || strings.HasPrefix(name, costPrefix)
}

// fieldAttr reports whether a span field reads the attribute; it is then never a trace metadata key.
func fieldAttr(name string) bool {
	loadGuards()
	return guards.field[name]
}

// namingAttr reports whether a trace name or tags are read from the attribute. Its value is free text an app may set
// to the user's words, so with capture off it is never kept as an attribute, only through its field's name check.
func namingAttr(name string) bool {
	loadGuards()
	return guards.naming[name]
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

// keep is a value as a JSON column keeps it: cut to n bytes and keepRoom more, without NUL, which Postgres
// refuses in jsonb, through the secret redactor, then cut to n bytes.
func keep(s string, n int) string {
	return cut(redact.Text(strings.ReplaceAll(cut(s, n+keepRoom), "\x00", "")), n)
}

// keepKey is a key as a JSON column keeps it: cut to n bytes, without NUL. Only values pass the redactor.
func keepKey(s string, n int) string { return strings.ReplaceAll(cut(s, n), "\x00", "") }

// fieldText is a field read from an attribute: cut to 256 bytes and keepRoom more, through the secret
// redactor, without control characters, cut to 256 bytes.
func fieldText(s string) string { return clip(redact.Text(cut(s, maxText+keepRoom))) }

// readTags answers the tags (requirement 2's rule) and the attribute they came from.
func readTags(s *spanIn) (tags []string, from string) {
	v, from := readField(s, sfTags)
	if v == "" {
		return nil, ""
	}
	var list []string
	if len(v) > maxParse { // all spans of a resource share v: nothing past maxParse is read
		if v = cut(v, maxParse); strings.HasPrefix(strings.TrimSpace(v), "[") {
			return nil, "" // an array too long to parse: kept in attributes, cut and redacted, not as one junk tag
		}
		list = []string{v}
	} else if json.Unmarshal([]byte(v), &list) != nil {
		list = []string{v}
	}
	seen := map[string]bool{}
	for _, t := range list[:min(len(list), maxTagsRead)] {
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
	full := false // the first key that does not fit ends the metadata: no value after it passes the redactor
	add := func(key, value string) {
		if full {
			return
		}
		k := keepKey(key, maxMetaTotal)
		if _, dup := meta[k]; dup || k == "" || value == "" {
			return
		}
		if len(meta) == maxMetaKeys {
			full = true
			return
		}
		v := keep(value, maxMetaValue)
		if v == "" {
			return
		}
		size := len(k) + max(len(v), min(len(value), maxMetaValue)) // a value the redactor shortened counts what it read
		if total+size > maxMetaTotal {
			full = true
			return
		}
		meta[k], total = v, total+size
	}
	for _, fam := range families() {
		for _, prefix := range spanFamilies[fam.Name].Metadata {
			for _, attrs := range []Attrs{s.own, s.resource} {
				var names []string // sorted after the filter: a span holds up to 512 attributes
				// A name capture off does not keep is left to readAttributes, which drops and counts it.
				for name := range attrs {
					if len(name) <= maxAttrsTotal && strings.HasPrefix(name, prefix) && !fieldAttr(name) && !textAttr(name) &&
						s.keep.allows(name) {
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
			var b bytes.Buffer // compact, so a nested value is kept without its spaces
			var obj map[string]json.RawMessage
			if !s.keep.allows(name) {
				continue
			}
			if v := cmp.Or(s.own[name], s.resource[name]); len(v) > maxParse || json.Compact(&b, []byte(v)) != nil ||
				json.Unmarshal(b.Bytes(), &obj) != nil || obj == nil {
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

// jsonText is a JSON value as text: a string as is, null as "", any other value as its JSON.
func jsonText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	if string(raw) == "null" {
		return ""
	}
	return string(raw)
}

// readAttributes answers every attribute not in used, not text, not a cost, not bobr.call_id or
// bobr.sensitive: the span's own under their names, the resource's as "resource.<name>". While capture is off
// it keeps only the names s.keep allows, never one a trace name or tags are read from (a second trace name beside
// the one the field took, or tags too long to parse, which the field did not take), and answers how many others it
// dropped.
func readAttributes(s *spanIn, used map[string]bool) (out map[string]string, dropped int) {
	total, full := 0, false
	for _, src := range []struct {
		attrs  Attrs
		prefix string
	}{{s.own, ""}, {s.resource, "resource."}} {
		for _, name := range slices.Sorted(maps.Keys(src.attrs)) {
			if len(src.prefix)+len(name) > maxAttrsTotal || used[name] || textAttr(name) || costAttr(name) ||
				name == attrBobrCallID || name == attrBobrSensitive { // a key that never fits is not read: all spans share it
				continue
			}
			if s.keep != nil && (namingAttr(name) || !s.keep.allows(name)) {
				dropped++
				continue
			}
			if full { // past the limit only what capture off drops is still counted
				continue
			}
			raw := src.attrs[name]
			k, v := keepKey(src.prefix+name, maxAttrsTotal), keep(raw, maxAttrValue)
			size := len(k) + max(len(v), min(len(raw), maxAttrValue)) // a value the redactor shortened counts what it read
			if total+size > maxAttrsTotal {
				full = true
				continue
			}
			if out == nil {
				out = map[string]string{}
			}
			out[k], total = v, total+size
		}
	}
	return out, dropped
}

// readEvents answers the span's first 128 events with the allow-listed attributes. While capture is off it keeps
// only the names s.keep allows too, and only an event name that is a name (an app may name an event after the
// user's text); it answers how many others it dropped.
func readEvents(s *spanIn) (out []core.SpanEvent, dropped int) {
	evs := s.raw.GetEvents()
	if len(evs) == 0 {
		return nil, 0
	}
	out = make([]core.SpanEvent, 0, min(len(evs), maxEvents))
	for _, ev := range evs[:min(len(evs), maxEvents)] {
		e := core.SpanEvent{Name: fieldText(ev.GetName()), At: unixNano(ev.GetTimeUnixNano())}
		if s.keep != nil && e.Name != "" && !isName(e.Name) {
			e.Name = ""
			dropped++
		}
		a := Attrs{}
		addAttrs(a, ev.GetAttributes())
		for _, k := range eventAttrs {
			if v, ok := a[k]; ok {
				if !s.keep.allows(k) {
					dropped++
					continue
				}
				if e.Attributes == nil {
					e.Attributes = map[string]string{}
				}
				e.Attributes[k] = keep(v, maxText)
			}
		}
		out = append(out, e)
	}
	return out, dropped
}
