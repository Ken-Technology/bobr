// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// A settings object with every observability field set decodes, and the decoded spec holds each of them.
func TestObservabilitySettingsValid(t *testing.T) {
	spec := `{"observability":{
		"exporters":{"local":{"endpoint":"http://127.0.0.1:4318/v1/traces","protocol":"http/json","headers_ref":"otel-headers",
			"content":"full","sample":0.5,"groups":["support"],"operations":["support.reply"],"service_name":"bobr-test",
			"legacy":true,"disabled":true}},
		"channels":{"hook":{"type":"webhook","url":"https://hooks.example.com/bobr","secret_ref":"hook-key"},
			"team":{"type":"slack","url_ref":"slack-url"}},
		"ingest":{"gateway_hosts":["bobr.example.com"],"operation_attributes":["app.operation"],"max_spans_per_minute":100},
		"trace_url":"http://localhost:16686/trace/{trace_id}",
		"health_channel":"hook"}}`
	got, err := DecodeSpec(KindSettings, json.RawMessage(spec))
	if err != nil {
		t.Fatal(err)
	}
	want := &ObservabilitySettings{
		Exporters: map[string]ExporterSpec{"local": {Endpoint: "http://127.0.0.1:4318/v1/traces", Protocol: ProtocolJSON,
			HeadersRef: "otel-headers", Content: ContentFull, Sample: 0.5, Groups: []string{"support"},
			Operations: []string{"support.reply"}, ServiceName: "bobr-test", Legacy: true, Disabled: true}},
		Channels: map[string]ChannelSpec{
			"hook": {Type: ChannelWebhook, URL: "https://hooks.example.com/bobr", SecretRef: "hook-key"},
			"team": {Type: ChannelSlack, URLRef: "slack-url"},
		},
		Ingest: IngestSettings{GatewayHosts: []string{"bobr.example.com"}, OperationAttributes: []string{"app.operation"},
			MaxSpansPerMinute: 100},
		TraceURL:      "http://localhost:16686/trace/{trace_id}",
		HealthChannel: "hook",
	}
	if o := got.(*SettingsSpec).Observability; !reflect.DeepEqual(o, want) {
		t.Fatalf("decoded:\n got  %+v\n want %+v", o, want)
	}
}

// Each bad observability field is refused with its path and its message.
func TestObservabilitySettingsInvalid(t *testing.T) {
	exporter := func(fields string) string {
		return `{"observability":{"exporters":{"local":{"endpoint":"http://127.0.0.1:4318/v1/traces"` + fields + `}}}}`
	}
	channel := func(body string) string { return `{"observability":{"channels":{"hook":` + body + `}}}` }
	for _, c := range []struct{ name, spec, want string }{
		{"metadata endpoint", `{"observability":{"exporters":{"local":{"endpoint":"http://169.254.169.254/"}}}}`,
			`observability.exporters.local.endpoint: must be an http or https URL with no user info or fragment, and not a link-local or metadata address, got "http://169.254.169.254/"`},
		{"user info", `{"observability":{"exporters":{"local":{"endpoint":"https://user:pass@otel.example.com/v1/traces"}}}}`,
			`observability.exporters.local.endpoint: must be an http or https URL with no user info`},
		{"protocol", exporter(`,"protocol":"grpc"`), `observability.exporters.local.protocol: must be http/protobuf or http/json, got "grpc"`},
		{"content", exporter(`,"content":"all"`), `observability.exporters.local.content: must be ref, none or full, got "all"`},
		{"sample over 1", exporter(`,"sample":1.5`), `observability.exporters.local.sample: must be more than 0 and at most 1 (0 or absent means 1), got 1.5`},
		{"sample below 0", exporter(`,"sample":-0.1`), `observability.exporters.local.sample: must be more than 0 and at most 1 (0 or absent means 1), got -0.1`},
		{"headers_ref", exporter(`,"headers_ref":"Bad Name"`), `observability.exporters.local.headers_ref: must be a secret name, got "Bad Name"`},
		{"group", exporter(`,"groups":["ok","Bad"]`), `observability.exporters.local.groups[1]: "Bad" is not a group name`},
		{"operation", exporter(`,"operations":["-x"]`), `observability.exporters.local.operations[0]: "-x" is not an operation name`},
		{"service_name", exporter(`,"service_name":"a\nb"`), `observability.exporters.local.service_name: must be at most 128 characters with no control characters`},
		{"exporter name", `{"observability":{"exporters":{"Local":{"endpoint":"http://127.0.0.1:4318/v1/traces"}}}}`,
			`observability.exporters: "Local" is not a valid exporter name`},
		{"channel name", `{"observability":{"channels":{"Hook":{"type":"webhook","url":"https://h.example.com/"}}}}`,
			`observability.channels: "Hook" is not a valid channel name`},
		{"webhook with url and url_ref", channel(`{"type":"webhook","url":"https://h.example.com/","url_ref":"h"}`),
			`observability.channels.hook: set one of url and url_ref`},
		{"webhook with neither", channel(`{"type":"webhook"}`), `observability.channels.hook: set one of url and url_ref`},
		{"webhook url", channel(`{"type":"webhook","url":"http://169.254.169.254/"}`), `observability.channels.hook.url: must be an http or https URL`},
		{"slack with url", channel(`{"type":"slack","url":"https://hooks.example.com/x","url_ref":"s"}`),
			`observability.channels.hook.url: a slack webhook URL is a secret: store it with bobr secret set and name it in url_ref`},
		{"slack without url_ref", channel(`{"type":"slack"}`),
			`observability.channels.hook.url_ref: a slack channel needs url_ref, the secret that holds its webhook URL`},
		{"slack with secret_ref", channel(`{"type":"slack","url_ref":"s","secret_ref":"k"}`),
			`observability.channels.hook.secret_ref: slack does not sign: leave secret_ref empty`},
		{"channel type", channel(`{"type":"email"}`), `observability.channels.hook.type: must be webhook or slack, got "email"`},
		{"gateway host", `{"observability":{"ingest":{"gateway_hosts":["https://x"]}}}`,
			`observability.ingest.gateway_hosts[0]: "https://x" must be a host name, without a scheme, port or path`},
		{"operation attribute", `{"observability":{"ingest":{"operation_attributes":["a b"]}}}`,
			`observability.ingest.operation_attributes[0]: "a b" is not an attribute name`},
		{"max spans", `{"observability":{"ingest":{"max_spans_per_minute":-1}}}`, `observability.ingest.max_spans_per_minute: must be 0 or more`},
		{"trace_url without trace_id", `{"observability":{"trace_url":"https://traces.example.com/trace/"}}`,
			`observability.trace_url: must be an http or https URL that holds {trace_id}, like https://traces.example.com/trace/{trace_id}, got "https://traces.example.com/trace/"`},
		{"javascript trace_url", `{"observability":{"trace_url":"javascript:alert(1)//{trace_id}"}}`,
			`observability.trace_url: must be an http or https URL that holds {trace_id}`},
		{"health_channel", `{"observability":{"health_channel":"nope"}}`,
			`observability.health_channel: names channel "nope", which is not in observability.channels`},
		{"unknown field", `{"observability":{"exporter":{}}}`, `unknown field "exporter"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := DecodeSpec(KindSettings, json.RawMessage(c.spec))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("DecodeSpec = %v, want an error containing %q", err, c.want)
			}
		})
	}
}

// The alert of the spec decodes; each bad field is refused with its message; min_calls tells absent from 0.
func TestAlertSpec(t *testing.T) {
	good := `{"measure":"error_rate","where":"operation:support.reply","by":"vendor","window":"5m",
		"condition":{"op":">","value":0.2},"compare":"","min_calls":20,"for":"2m","repeat":"4h","notify":["ops-hook"],
		"severity":"warning","muted_until":null,"mute_reason":"","disabled":false}`
	got, err := DecodeSpec(KindAlert, json.RawMessage(good))
	if err != nil {
		t.Fatal(err)
	}
	a := got.(*AlertSpec)
	if a.Measure != "error_rate" || a.By != "vendor" || a.Condition != (Condition{">", 0.2}) || a.MinCalls == nil ||
		*a.MinCalls != 20 || !slices.Equal(a.Notify, []string{"ops-hook"}) || a.MutedUntil != nil {
		t.Fatalf("decoded %+v", a)
	}

	base := map[string]any{"measure": "error_rate", "window": "5m", "condition": map[string]any{"op": ">", "value": 0.2}}
	with := func(field string, value any) json.RawMessage {
		m := map[string]any{}
		for k, v := range base {
			m[k] = v
		}
		m[field] = value
		data, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for _, c := range []struct {
		field string
		value any
		want  string
	}{
		{"measure", "cost", `measure: unknown measure "cost"`},
		{"by", "trace_id", `by: unknown dimension "trace_id", or one that is only a filter`},
		{"by", "nope", `by: unknown dimension "nope", or one that is only a filter`},
		{"window", "30s", `window: must be a duration from 1m to 24h, like 5m, got "30s"`},
		{"window", "25h", `window: must be a duration from 1m to 24h, like 5m, got "25h"`},
		{"condition", map[string]any{"op": "==", "value": 1}, `condition.op: must be >, >=, < or <=, got "=="`},
		{"compare", "month", `compare: must be previous or week, got "month"`},
		{"min_calls", -1, `min_calls: must be 0 or more`},
		{"for", "soon", `for: must be a duration, like 2m, got "soon"`},
		{"repeat", "-1m", `repeat: must be a duration, like 2m, got "-1m"`},
		{"notify", []string{"Ops Hook"}, `notify[0]: "Ops Hook" is not a channel name`},
		{"severity", "page", `severity: must be warning or critical, got "page"`},
	} {
		t.Run(c.field+"="+string(with(c.field, c.value)), func(t *testing.T) {
			_, err := DecodeSpec(KindAlert, with(c.field, c.value))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("DecodeSpec = %v, want an error containing %q", err, c.want)
			}
		})
	}

	absent, err := DecodeSpec(KindAlert, with("by", "operation"))
	if err != nil || absent.(*AlertSpec).MinCalls != nil {
		t.Fatalf("min_calls absent: %+v %v", absent, err)
	}
	zero, err := DecodeSpec(KindAlert, with("min_calls", 0))
	if err != nil || zero.(*AlertSpec).MinCalls == nil || *zero.(*AlertSpec).MinCalls != 0 {
		t.Fatalf("min_calls 0: %+v %v", zero, err)
	}

	// where is parsed outside core, but its length is bounded here, as OpenAPI's maxLength says.
	if _, err := DecodeSpec(KindAlert, with("where", "tenant:"+strings.Repeat("a", 2048-len("tenant:")))); err != nil {
		t.Fatalf("where of 2048 bytes: %v", err)
	}
	long := "tenant:" + strings.Repeat("a", 2049-len("tenant:"))
	if _, err := DecodeSpec(KindAlert, with("where", long)); err == nil || !strings.Contains(err.Error(), "where: must be at most 2048 bytes") {
		t.Fatalf("where of 2049 bytes: %v", err)
	}
}

// The catalogs hold the spec's measures and dimensions, each once, and the test vectors of the grammar name only
// dimensions.
func TestCatalogs(t *testing.T) {
	want := []string{"calls", "attempts", "errors", "failed_calls", "error_rate", "fallback_rate", "cost_usd",
		"wasted_cost_usd", "cost_per_call_usd", "input_tokens", "cache_read_tokens", "cache_write_tokens",
		"cache_write_long_tokens", "reasoning_tokens", "output_tokens", "units", "cache_share", "cache_savings_usd",
		"cache_write_premium_usd", "latency_p50_ms", "latency_p95_ms", "latency_p99_ms", "call_latency_p95_ms",
		"ttft_p50_ms", "ttft_p95_ms", "truncated_share", "unpriced_calls", "price_drift"}
	var names, after []string
	for _, m := range Measures {
		names = append(names, m.Name)
		if !slices.Contains([]string{UnitCount, UnitUSD, UnitRatio, UnitMS}, m.Unit) {
			t.Errorf("measure %s has unit %q", m.Name, m.Unit)
		}
		if !slices.Contains([]string{GrainAttempts, GrainCalls, GrainBoth}, m.Grain) {
			t.Errorf("measure %s has grain %q", m.Name, m.Grain)
		}
		if m.AfterAggregation {
			after = append(after, m.Name)
		}
		if got, ok := MeasureByName(m.Name); !ok || got != m {
			t.Errorf("MeasureByName(%s) = %+v %v", m.Name, got, ok)
		}
	}
	if !slices.Equal(names, want) {
		t.Errorf("measures:\n got  %v\n want %v", names, want)
	}
	if !slices.Equal(after, []string{"cache_savings_usd", "cache_write_premium_usd"}) {
		t.Errorf("measures after aggregation: %v", after)
	}
	if _, ok := MeasureByName("nope"); ok {
		t.Error("MeasureByName finds nope")
	}

	var dims, filterOnly, rollup []string
	for _, d := range Dimensions {
		if slices.Contains(dims, d.Name) {
			t.Errorf("dimension %s is listed twice", d.Name)
		}
		dims = append(dims, d.Name)
		if d.Column == "" {
			t.Errorf("dimension %s has no column", d.Name)
		}
		if d.FilterOnly {
			filterOnly = append(filterOnly, d.Name)
		}
		if d.InRollup {
			rollup = append(rollup, d.Name)
		}
		if got, ok := DimensionByName(d.Name); !ok || got != d {
			t.Errorf("DimensionByName(%s) = %+v %v", d.Name, got, ok)
		}
	}
	if want := []string{"trace_id", "call_id", "model_version", "tagged", "cost", "latency", "ttft", "tokens"}; !slices.Equal(filterOnly, want) {
		t.Errorf("filter-only dimensions:\n got  %v\n want %v", filterOnly, want)
	}
	// The fifteen dimension columns of calls_hourly (group is grp there), plus tagged.
	if want := []string{"operation", "group", "variant", "model", "vendor", "vendor_model", "tier", "status",
		"error_kind", "cache_status", "caller", "source", "trusted", "payer", "tagged"}; !sameSet(rollup, want) {
		t.Errorf("rollup dimensions:\n got  %v\n want %v", rollup, want)
	}
	for alias, dim := range FilterAliases {
		if _, ok := DimensionByName(dim); !ok || slices.Contains(dims, alias) {
			t.Errorf("alias %s resolves to %s, which is not a dimension, or is itself one", alias, dim)
		}
	}
	for _, k := range NumericFilterKeys {
		if _, ok := DimensionByName(k); !ok {
			t.Errorf("numeric filter key %s is not a dimension", k)
		}
	}

	data, err := os.ReadFile("../analytics/testdata/where.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []map[string]json.RawMessage
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatalf("where.json: %v", err)
	}
	if len(vectors) == 0 {
		t.Fatal("where.json has no vectors")
	}
	for i, v := range vectors {
		var in string
		_, hasOut := v["out"]
		_, hasErr := v["error"]
		if json.Unmarshal(v["in"], &in) != nil || hasOut == hasErr || len(v) != 2 {
			t.Errorf("where.json entry %d needs in and exactly one of out and error: %v", i, v)
			continue
		}
		if !hasOut {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(string(v["out"])))
		dec.DisallowUnknownFields()
		var out []Filter
		if err := dec.Decode(&out); err != nil || out == nil {
			t.Errorf("where.json entry %d (%q): out is not a list of filters: %v", i, in, err)
		}
		for _, f := range out {
			if _, ok := DimensionByName(f.Key); !ok {
				t.Errorf("where.json entry %d (%q) names key %s, which is not a dimension", i, in, f.Key)
			}
			if !slices.Contains([]string{FilterEq, FilterPrefix, FilterGt, FilterGte, FilterLt, FilterLte}, f.Op) || len(f.Values) == 0 {
				t.Errorf("where.json entry %d (%q): filter %+v", i, in, f)
			}
		}
	}
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// An alert is a registry kind a change key may write; the settings that send data out need admin; a vendor's
// otel_provider is a lowercase name.
func TestAlertKind(t *testing.T) {
	if !slices.Contains(AllKinds, KindAlert) {
		t.Fatal("AllKinds has no alert")
	}
	alert := json.RawMessage(`{"measure":"error_rate","window":"5m","condition":{"op":">","value":0.5},"notify":["hook"]}`)
	if NeedsAdmin(KindAlert, nil, alert) {
		t.Error("an alert write needs admin")
	}
	before := json.RawMessage(`{"capture_days":7}`)
	after := json.RawMessage(`{"capture_days":7,"observability":{"exporters":{"local":{"endpoint":"http://127.0.0.1:4318/v1/traces"}}}}`)
	if !NeedsAdmin(KindSettings, before, after) {
		t.Error("a settings write that adds an exporter does not need admin")
	}
	vendor := func(provider string) json.RawMessage {
		return json.RawMessage(`{"adapter":"openai","base_url":"https://api.example.com/v1","otel_provider":"` + provider + `"}`)
	}
	got, err := DecodeSpec(KindVendor, vendor("aws.bedrock"))
	if err != nil || got.(*VendorSpec).OTelProvider != "aws.bedrock" {
		t.Fatalf("otel_provider aws.bedrock: %+v %v", got, err)
	}
	for _, bad := range []string{"AWS", "1x", "a-b", strings.Repeat("a", 65)} {
		if _, err := DecodeSpec(KindVendor, vendor(bad)); err == nil || !strings.Contains(err.Error(), "otel_provider: must be a lowercase name") {
			t.Errorf("otel_provider %q: %v", bad, err)
		}
	}
}

// The JSON names of the observability types are a contract too: their cases join TestJSONContract's.
func init() {
	minCalls := 20
	exporter := ExporterSpec{Endpoint: "https://otel.example.com/v1/traces", Protocol: ProtocolJSON, HeadersRef: "otel-headers",
		Content: ContentFull, Sample: 0.5, Groups: []string{"g"}, Operations: []string{"o"}, ServiceName: "bobr", Legacy: true, Disabled: true}
	channel := ChannelSpec{Type: ChannelWebhook, URL: "https://hooks.example.com/x", URLRef: "hook-url", SecretRef: "hook-key", Disabled: true}
	ingest := IngestSettings{GatewayHosts: []string{"bobr.example.com"}, OperationAttributes: []string{"app.operation"}, MaxSpansPerMinute: 10}
	query := QuerySpec{Grain: GrainCalls, Measures: []string{"calls"}, By: []string{"vendor"}, Where: "status:ok", Since: t0, Until: t1,
		Window: "24h", Interval: "day", Compare: "previous", Order: "-calls", Limit: 5, Raw: true, Saved: "v1"}
	row := QueryRow{Keys: []string{"fake-a"}, Values: []*float64{f(1)}, Previous: []*float64{f(0.5)}, Delta: []*float64{f(0.5)}}
	health := ExportHealth{Project: "p", Exporter: "local", Instance: "i1", LastSuccessAt: t0, LastErrorAt: t1, LastError: "timeout",
		Sent: 3, Dropped: 2, Failed: 1, UpdatedAt: t1}
	day := IngestDay{Day: "2026-01-02", Counts: map[string]int64{"accepted": 3}}
	filter := Filter{Key: "status", Op: FilterEq, Values: []string{"ok"}, Negate: true}
	chart := DashboardChart{Title: "Cost by model", Type: "line", Query: query, Span: 2}
	contractCases = append(contractCases,
		contractCase{name: "ObservabilitySettings",
			value: ObservabilitySettings{Exporters: map[string]ExporterSpec{"local": exporter}, Channels: map[string]ChannelSpec{"hook": channel},
				Ingest: ingest, TraceURL: "https://traces.example.com/trace/{trace_id}", HealthChannel: "hook",
				Traces: &TraceSettings{KeepDays: 30}},
			keys:   "exporters channels ingest trace_url health_channel traces",
			always: ""},
		contractCase{name: "ExporterSpec", value: exporter,
			keys:   "endpoint protocol headers_ref content sample groups operations service_name legacy disabled",
			always: "endpoint"},
		contractCase{name: "ChannelSpec", value: channel, keys: "type url url_ref secret_ref disabled", always: "type"},
		contractCase{name: "IngestSettings", value: ingest, keys: "gateway_hosts operation_attributes max_spans_per_minute", always: ""},
		contractCase{name: "AlertSpec",
			value: AlertSpec{Measure: "error_rate", Where: "status:error", By: "vendor", Window: "5m", Condition: Condition{Op: ">", Value: 0.2},
				Compare: "previous", MinCalls: &minCalls, For: "2m", Repeat: "4h", Notify: []string{"hook"}, Severity: "critical",
				MutedUntil: &t1, MuteReason: "deploy", Disabled: true},
			keys:   "measure where by window condition compare min_calls for repeat notify severity muted_until mute_reason disabled",
			always: "measure window condition"},
		contractCase{name: "Condition", value: Condition{Op: ">", Value: 0.2}, keys: "op value", always: "op value"},
		contractCase{name: "AlertData",
			value:  AlertData{State: "firing", Alert: "a1", Series: "fake-a", Measure: "error_rate", Value: 0.3, Threshold: 0.2},
			keys:   "state alert series measure value threshold",
			always: "state alert measure value threshold"},
		contractCase{name: "View",
			value: View{Project: "p", Name: "v1", Owner: "ana@example.com", Page: "analytics", Query: query, Charts: []DashboardChart{chart},
				UpdatedAt: t0, UpdatedBy: "ana@example.com"},
			keys:   "project name owner page query charts updated_at updated_by",
			always: "project name owner page query updated_by"}, // a preset has no updated_at, and only a dashboard has charts
		contractCase{name: "DashboardChart", value: chart, keys: "title type query span", always: "title type query span"},
		contractCase{name: "AlertState",
			value:  AlertState{Project: "p", Alert: "a1", Series: "fake-a", State: "firing", Since: t0, Value: 0.3, Calls: 40, LastNotifiedAt: t1},
			keys:   "project alert series state since value calls last_notified_at",
			always: "project alert series state since value calls"},
		contractCase{name: "AlertEvent",
			value: AlertEvent{ID: 1, Project: "p", Alert: "a1", Series: "fake-a", From: "pending", To: "firing", Value: 0.3, Threshold: 0.2,
				At: t0, Channels: map[string]string{"hook": "200"}},
			keys:   "id project alert series from to value threshold at channels",
			always: "id project alert series from to value threshold at channels"},
		contractCase{name: "ExportHealth", value: health,
			keys:   "project exporter instance last_success_at last_error_at last_error sent dropped failed updated_at",
			always: "project exporter instance sent dropped failed updated_at"},
		contractCase{name: "OtelStatus", value: OtelStatus{Exporters: []ExportHealth{health}, Ingest: day},
			keys: "exporters ingest", always: "exporters ingest"},
		contractCase{name: "IngestDay", value: day, keys: "day counts", always: "day counts"},
		contractCase{name: "ExportTest", value: ExportTest{Exporter: "local", OK: true, Status: 200, Message: "m"},
			keys: "exporter ok status message", always: "exporter ok status"},
		contractCase{name: "ReplayInput", value: ReplayInput{Exporter: "local", Since: t0, Until: t1, Where: "status:ok", DryRun: true},
			keys: "exporter since until where dry_run", always: "exporter since"},
		contractCase{name: "ReplayResult", value: ReplayResult{Exporter: "local", Since: t0, Until: t1, DryRun: true, Calls: 3, Spans: 6},
			keys: "exporter since until dry_run calls spans", always: "exporter since until dry_run calls spans"},
		contractCase{name: "QuerySpec", value: query,
			keys:   "grain measures by where since until window interval compare order limit raw saved",
			always: ""},
		contractCase{name: "QueryResult",
			value: QueryResult{Columns: []Column{{Name: "calls", Kind: "measure"}}, Rows: []QueryRow{row}, Totals: row,
				Filters: []Filter{filter}, Source: "raw", Approximate: true},
			keys:   "columns rows totals filters source approximate",
			always: "columns rows totals filters source approximate"},
		contractCase{name: "QueryRow", value: row, keys: "keys values previous delta", always: "keys values"},
		contractCase{name: "Column", value: Column{Name: "cost_usd", Kind: "measure", Unit: UnitUSD, Additive: true},
			keys: "name kind unit additive", always: "name kind"},
		contractCase{name: "Filter", value: filter, keys: "key op values negate", always: "key op values"},
	)
}
