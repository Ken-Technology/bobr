// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"strings"
	"sync"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The capture-off allowlist. While capture is off for a span, it keeps an attribute, a trace metadata entry or an
// event attribute only when the attribute's name is on this list: an app that writes user text into an attribute
// bobr does not know (a session title, a tool's argument, gen_ai.prompt) gets nothing stored. Fail closed: a name
// the list does not hold is dropped and counted, never kept. The span's fields (operation, tool, agent, user,
// session, tenant, trace name, environment, release, version, tags) are read as before: every attribute they read
// is on the list (TestAllowlistHoldsEveryField). While capture is on, nothing here applies.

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
}

// allowPrefixes are the attribute name prefixes kept: bobr's own attributes, and token counts.
var allowPrefixes = []string{"bobr.", "gen_ai.usage.", "llm.token_count.", "llm.usage.", "ai.usage."}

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

// captureOff reports whether capture is off for the span as its text's capture decides it: a model call's
// ledger row, else the span's own operation and tenant, as keepSpanText reads them.
func captureOff(snap *core.Snapshot, project string, s *spanIn) bool {
	if s.row != nil {
		return !captureOn(snap, s.row)
	}
	op, _ := readField(s, sfOperation)
	tenant, _ := readField(s, sfTenant)
	return !captureOn(snap, &core.CallRow{Project: project, Operation: fieldText(op), Tenant: fieldText(tenant)})
}
