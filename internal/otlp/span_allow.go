// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The capture-off allowlist. While capture is off for a span, it keeps an attribute, a trace metadata entry or an
// event attribute only when the attribute's name is on this list: an app that writes user text into an attribute
// bobr does not know (a session title, a tool's argument, gen_ai.prompt) gets nothing stored. Fail closed: a name
// the list does not hold is dropped and counted, never kept. The span's fields (operation, tool, agent, user,
// session, tenant, environment, release, version) are read as before: every attribute they read is on the list
// (TestAllowlistHoldsEveryField). A span name, trace name, tag or event name, which an app may set to the user's
// first message, is kept only when it is name-shaped (nameShaped). While capture is on, nothing here applies.
//
// Capture is decided per trace (traceCapture): when any span of a trace resolves to capture off, by its row, its
// operation or its tenant, every span of the trace in the request is read with capture off, and so is every span
// of it a later request brings, through the stored spans' capture_off.

// allowNames are the attributes kept by name: structure, never content.
var allowNames = []string{
	// The OpenTelemetry resource: the service, the SDK, the deployment, the host and the runtime.
	"service.name", "service.version", "service.namespace", "service.instance.id",
	"deployment.environment", "deployment.environment.name",
	"telemetry.sdk.name", "telemetry.sdk.language", "telemetry.sdk.version", "telemetry.auto.version",
	"telemetry.distro.name", "telemetry.distro.version",
	"otel.scope.name", "otel.scope.version", "otel.library.name", "otel.library.version",
	"host.name", "host.id", "host.arch", "host.type", "os.type", "os.name", "os.version",
	"process.pid", "process.runtime.name", "process.runtime.version", "process.executable.name",
	"container.id", "container.name", "container.image.name", "container.image.tag", "container.runtime",
	"k8s.cluster.name", "k8s.namespace.name", "k8s.node.name", "k8s.pod.name", "k8s.pod.uid", "k8s.container.name",
	"k8s.deployment.name", "k8s.replicaset.name", "k8s.statefulset.name", "k8s.daemonset.name", "k8s.job.name",
	"k8s.cronjob.name",
	"cloud.provider", "cloud.platform", "cloud.region", "cloud.availability_zone", "cloud.account.id",
	"faas.name", "faas.version", "faas.trigger", "faas.coldstart",
	// Span kind and status, errors, and the transport's structure (never a URL, a query or a statement).
	"span.kind", "otel.span.kind", "otel.status_code", "status.code",
	"error.type", "exception.type",
	"http.request.method", "http.response.status_code", "http.method", "http.status_code", "http.route",
	"rpc.system", "rpc.service", "rpc.method", "rpc.grpc.status_code",
	"server.address", "server.port", "network.protocol.name", "network.protocol.version", "url.scheme",
	// The GenAI conventions' attributes that carry no content.
	"gen_ai.system", "gen_ai.provider.name", "gen_ai.operation.name", "gen_ai.output.type",
	"gen_ai.request.model", "gen_ai.request.max_tokens", "gen_ai.request.temperature", "gen_ai.request.top_p",
	"gen_ai.request.top_k", "gen_ai.request.frequency_penalty", "gen_ai.request.presence_penalty",
	"gen_ai.request.seed", "gen_ai.request.choice.count", "gen_ai.request.encoding_formats",
	"gen_ai.response.model", "gen_ai.response.id", "gen_ai.response.finish_reasons",
	"gen_ai.conversation.id", "gen_ai.agent.id", "gen_ai.agent.name", "gen_ai.agent.version",
	"gen_ai.tool.name", "gen_ai.tool.call.id", "gen_ai.tool.type", "gen_ai.data_source.id",
	"gen_ai.embeddings.dimension.count", "gen_ai.token.type",
	"gen_ai.evaluation.name", "gen_ai.evaluation.score.value", "gen_ai.evaluation.score.label",
	"gen_ai.openai.request.service_tier", "gen_ai.openai.response.service_tier",
	"gen_ai.openai.response.system_fingerprint",
	// The span kinds and names other instrumentations write.
	"openinference.span.kind", "traceloop.span.kind", "traceloop.entity.name", "traceloop.workflow.name",
	"llm.request.type", "llm.model_name", "llm.provider", "llm.system",
	"ai.operationId", "ai.model.id", "ai.model.provider", "ai.response.id", "ai.response.model",
	"ai.response.finishReason", "ai.toolCall.name", "ai.toolCall.id", "ai.telemetry.functionId",
	"langfuse.observation.type", "langfuse.observation.level",
	// Common ids, names, counts and durations.
	"user.id", "enduser.id", "session.id", "tenant.id", "request.id", "tool.name",
	"code.function", "code.function.name", "code.namespace", "code.lineno", "code.line.number",
	"thread.id", "duration", "duration_ms", "retry.count", "http.request.resend_count",
	// The structure bobr's own spans carry (internal/otel, traces export): ids, counts, flags and statuses. The bobr.*
	// names a field reads are added from the families; no other bobr.* name is kept, bobr.metadata.<key> included.
	"bobr.project", "bobr.row_id", "bobr.run", "bobr.config_hash", "bobr.variant", "bobr.variant_forced",
	"bobr.attempts", "bobr.attempt", "bobr.attempt.sent", "bobr.tier", "bobr.fell_back", "bobr.stream",
	"bobr.overhead_ms", "bobr.http_status", "bobr.ttft_ms", "bobr.cost.source", "bobr.cache.status",
	"bobr.thinking.asked", "bobr.units", "bobr.payer", "bobr.budget.action", "bobr.input_ref", "bobr.output_ref",
}

// allowPrefixes are the attribute name prefixes kept: token counts. bobr.metadata.<key> holds what an app passes
// to trace(metadata=...), which may be the user's text, so bobr.* is kept by exact name only.
var allowPrefixes = []string{"gen_ai.usage.", "llm.token_count.", "llm.usage.", "ai.usage."}

// builtIn is the built-in allowlist: allowNames, every attribute a family reads into a field of a span or a
// ledger row (a model, token count, finish reason, tool, agent, user, session, tenant, ...), and allowPrefixes.
var builtIn struct {
	once  sync.Once
	names map[string]bool
}

func loadBuiltIn() {
	builtIn.once.Do(func() {
		builtIn.names = map[string]bool{}
		for _, n := range allowNames {
			builtIn.names[n] = true
		}
		for _, f := range families() {
			for field, names := range f.Fields {
				if field == FieldCost { // money lives only on ledger rows, never in a span
					continue
				}
				for _, n := range names {
					builtIn.names[attrName(n)] = true
				}
			}
		}
		for _, r := range spanFamilies {
			for _, names := range r.Fields {
				for _, n := range names {
					builtIn.names[n] = true
				}
			}
		}
		for _, names := range generalFields {
			for _, n := range names {
				builtIn.names[n] = true
			}
		}
	})
}

// keepSet is the allowlist a span is read under while capture is off: the built-in list and the project's
// observability.traces.keep_attributes, each entry an exact name or a prefix ending in ".".
type keepSet struct {
	names    map[string]bool
	prefixes []string
}

// newKeepSet answers the allowlist with the project's entries added.
func newKeepSet(extra []string) *keepSet {
	loadBuiltIn()
	k := &keepSet{names: builtIn.names, prefixes: allowPrefixes}
	if len(extra) == 0 {
		return k
	}
	k.names = make(map[string]bool, len(builtIn.names)+len(extra))
	for n := range builtIn.names {
		k.names[n] = true
	}
	k.prefixes = append([]string(nil), allowPrefixes...)
	for _, e := range extra {
		if strings.HasSuffix(e, ".") {
			k.prefixes = append(k.prefixes, e)
		} else {
			k.names[e] = true
		}
	}
	return k
}

// allows reports whether a span keeps the attribute name: nil (capture on) keeps every name.
func (k *keepSet) allows(name string) bool {
	if k == nil || k.names[name] {
		return true
	}
	for _, p := range k.prefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// ownCaptureOff reports whether capture is off for the span on its own, as its text's capture decides it for a
// call. A model call's row decides with its operation, group and entity; any other span's operation is
// operationOf's (the project's operation_attributes when set, else bobr.operation, then ai.telemetry.functionId,
// through nameOf, as a row takes it) or its operation field's through nameOf, its group bobr.group (else unsorted)
// and its entity bobr.entity. Its tenant is its row's, its tenant field's or the families' tenant attribute's. Fail
// closed: capture off under any of them is enough.
func ownCaptureOff(snap *core.Snapshot, project string, s *spanIn) bool {
	op, _ := readField(s, sfOperation)
	tenant, _ := readField(s, sfTenant)
	tenants := names(fieldText(tenant), clip(familyValue(s, FieldTenant)))
	if s.row != nil {
		if !captureOn(snap, s.row) {
			return true
		}
		for _, t := range tenants {
			row := *s.row
			row.Tenant = t
			if !captureOn(snap, &row) {
				return true
			}
		}
		return false
	}
	group, entity := familyValue(s, FieldGroup), clip(familyValue(s, FieldEntity))
	if !core.ValidName(group) {
		group = core.UnsortedGroup
	}
	for _, o := range names(operationOf(snap, s), nameOf(op)) {
		for _, t := range tenants {
			if !captureOn(snap, &core.CallRow{Project: project, Operation: o, Group: group, Tenant: t, Entity: entity}) {
				return true
			}
		}
	}
	return false
}

// names answers the distinct values of vs that are not "", or [""] when every one is "": a span that names an
// operation or a tenant is not also read as naming none, which an override for that one could turn capture on for.
func names(vs ...string) []string {
	var out []string
	for _, v := range vs {
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	if out == nil {
		return []string{""}
	}
	return out
}

// familyValue is the first value of f's attributes over every family by rank, the span's own over its resource's,
// as a row reads it; "" when none holds one.
func familyValue(s *spanIn, f Field) string {
	for _, fam := range families() {
		for _, a := range fam.Fields[f] {
			from := s.resource
			if _, ok := s.own[attrName(a)]; ok {
				from = s.own
			}
			if v := strings.TrimSpace(read(from, a)); v != "" {
				return v
			}
		}
	}
	return ""
}

// traceCapture sets captureOff on every span of list whose trace has capture off: a span of the trace in the
// request has capture off on its own (ownCaptureOff), or a span of it already stored has capture_off (one
// CaptureOffTraces read for the request). A trace's spans are not all sent together: an SDK sends a span when it
// ends, so a model call can arrive before the agent span around it, and only the agent span names the tenant.
// Run it before the rows' text is captured: a model call's text is its row's capture.
func (in *Ingester) traceCapture(ctx context.Context, project string, snap *core.Snapshot, list []*spanIn) error {
	off := map[string]bool{}
	for _, s := range list {
		if !off[s.span.TraceID] && ownCaptureOff(snap, project, s) {
			off[s.span.TraceID] = true
		}
	}
	var ask []string
	seen := map[string]bool{}
	for _, s := range list {
		if t := s.span.TraceID; !off[t] && !seen[t] {
			seen[t] = true
			ask = append(ask, t)
		}
	}
	if len(ask) > 0 {
		readCtx, cancel := context.WithTimeout(ctx, in.o.InsertTimeout)
		stored, err := in.st.CaptureOffTraces(readCtx, project, ask)
		cancel()
		if err != nil {
			return err
		}
		for t := range stored {
			off[t] = true
		}
	}
	for _, s := range list {
		s.captureOff = off[s.span.TraceID]
	}
	return nil
}

// nameShaped reports whether a span keeps v as its name, trace name, tool, agent, tag or event name while capture is
// off. An app may name a span or a trace after the user's first message, so only a name is kept: 1 to 128 letters
// (in any case), digits, '.', '_' and '-', starting with a letter or digit (core.ValidName, case aside); or the
// GenAI conventions' "<gen_ai.operation.name> <model, tool or agent>" ("chat gpt-4o", "execute_tool lookup"), where
// the first word is the span's own gen_ai.operation.name and the rest a name or the span's own model, tool or agent.
func nameShaped(s *spanIn, v string) bool {
	if isName(v) {
		return true
	}
	word, rest, ok := strings.Cut(v, " ")
	if !ok || word == "" || rest == "" || word != s.attr("gen_ai.operation.name") {
		return false
	}
	if isName(rest) {
		return true
	}
	for _, a := range []string{"gen_ai.request.model", "gen_ai.response.model", "gen_ai.tool.name", "gen_ai.agent.name"} {
		if x := s.attr(a); x != "" && x == rest {
			return true
		}
	}
	return false
}

// isName reports whether v is a name, case aside: core.ValidName of v lowercased.
func isName(v string) bool { return core.ValidName(strings.ToLower(v)) }
