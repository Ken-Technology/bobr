// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// The JSON field names below are a contract that the API, the SDKs and the
// web app share. A renamed or dropped JSON tag must fail this test.

var (
	t0    = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	t1    = time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	f     = func(v float64) *float64 { return &v }
	yes   = true
	id42  = int64(42)
	maxIn = 2400
	raw   = json.RawMessage(`{"a":1}`)
	price = Price{Input: 1, CacheRead: 0.1, CacheWrite: 1.25, CacheWriteLong: 2, Reasoning: 4, Output: 4, PerUnit: 0.5, UnitKind: "second", SourceURL: "https://example.com/p", AsOf: "2026-11-01", Source: "catalog",
		AudioInput: 3, ImageInput: 2.5, AudioOutput: 8, ImageOutput: 30, UnitName: "credits", UnitRules: []UnitRule{unitRule}, Included: true}
	usage = Usage{InputTokens: 1, CacheReadTokens: 2, CacheWriteTokens: 3, CacheWriteLongTokens: 7, ReasoningTokens: 4, OutputTokens: 5, Units: 6, UnitKind: "second", VendorCostUSD: f(0.01), Raw: raw,
		AudioInputTokens: 8, ImageInputTokens: 9, AudioOutputTokens: 10, ImageOutputTokens: 11, UnitsCounted: true, Facts: map[string]string{FactVoice: "alto"}}
	part = ContentPart{Type: PartText, Text: "hi", ImageURL: "https://example.com/a.png", ToolCallID: "tc1", Signature: "sig", Cache: &CacheHint{TTLSeconds: 300}, Raw: raw,
		DocumentURL: "https://example.com/a.pdf", Filename: "a.pdf"}
	call     = ToolCall{ID: "tc1", Name: "lookup", Arguments: raw}
	delta    = ToolCallDelta{Index: 1, ID: "tc1", Name: "lookup", Arguments: `{"lo`}
	endpoint = VendorEndpoint{Adapter: "openai", BaseURL: "https://example.com/v1", KeyHeader: "api-key", MaxTokensField: "max_completion_tokens"}
	sett     = Settings{Model: "m1", Vendors: []string{"v1"}, Thinking: ThinkingLow, MaxTokens: 100, Temperature: f(0.5), Prompt: &PromptRef{Name: "p", Label: "prod"}, Cache: &CachePolicy{Response: true, TTLSeconds: 60, Scope: "project", Sampling: true, Buckets: 2, IgnoreFields: []string{"user_ref"}, Plan: "off", HoldMS: 500, Predict: &yes}, Capture: &yes, Privacy: &need, Picks: &picks, TenantKeys: TenantKeysRequired, Flex: &flex, EvalGate: EvalGateRequired}
	rv       = RouteVendor{Vendor: "v1", VendorModel: "vm1", Weight: 2, Limits: Limits{Concurrency: 1, RPM: 2, TPM: 3}, On: map[ErrorKind]Action{ErrTimeout: ActionRetry}, ServiceTier: "flex", Lane: LaneBatch, Price: &price, Speed: SpeedFast, Capabilities: &Capabilities{ThinkingLevels: []ThinkingLevel{ThinkingHigh}}, TimeoutMS: 30000, FirstTokenMS: 3000, FirstAnswerMS: 5000, IdleMS: 10000, RetryMS: 60000,
		PromptCacheRules: &PromptCacheRules{Mode: "auto", BlockTokens: 64}, Dialect: &dialect, Via: TypeChat, Body: map[string]json.RawMessage{"provider": json.RawMessage(`{"sort":"price"}`)}, Privacy: &vpriv, Credential: "tk_1", Send: &sendExtra, NoTemperature: &yes, MaxTokens: 3000, Reasoning: ThinkingHigh, MaxInputTokens: &maxIn, RateLimit: "per-entry"}
	model = ModelSpec{Family: "fam", Catalog: "lab/m1", Aliases: []string{"lab/m1"}, Types: []OperationType{TypeChat}, Capabilities: Capabilities{ThinkingLevels: []ThinkingLevel{ThinkingLow}, Tools: true, JSONSchema: true, Streaming: true, PromptCache: true, MaxOutputTokens: 8192, ContextWindow: 128000,
		NoTemperature: true, ThinkingBudgets: map[ThinkingLevel]int{ThinkingLow: 1024}}, Price: price, Route: []Tier{{Vendors: []RouteVendor{rv}}}, ReserveMS: 3000}
	expSpec     = ExperimentSpec{Operation: "op1", Control: "default", Unit: UnitTenant, Primary: MetricRef{Metric: "cost_per_call", Better: BetterLower}, Guardrails: []Guardrail{{Metric: "error_rate", MaxWorse: 0.02, Relative: true}}, Metrics: []string{"outcome:reply"}, OutcomeWindowSeconds: 3600, MDE: 0.05, PlannedUnits: 1000, Alpha: 0.05, Mode: ExperimentModeFixed, AutoStop: &yes, State: ExperimentConcluded, StartedAt: &t0, EndedAt: &t1, EndReason: "concluded", Shipped: "concise"}
	phase       = Phase{Number: 2, Start: t0, End: &t1, ChangeID: 7, Weights: map[string]int{"default": 50, "concise": 50}, Arms: []string{"concise", "default"}, Variants: []Variant{{Name: "default", Weight: 50, Settings: sett}}}
	event       = PhaseEvent{At: t0, Type: EventModel, Phase: 2, ChangeID: 8, Kind: KindModel, Name: "m1", Detail: "route v1 to v2"}
	armValue    = ArmValue{Variant: "concise", Value: f(0.5), N: 120, Low: f(0.4), High: f(0.6)}
	comparison  = Comparison{Variant: "concise", Change: f(-0.1), Low: f(-0.2), High: f(0.01), Relative: f(-0.2), RelativeLow: f(-0.3), RelativeHigh: f(0.02), Verdict: VerdictUndecided, Alpha: 0.025, UnitsNeeded: &id42, UnitsNeededOver10x: true}
	metric      = MetricResult{Metric: "cost_per_call", Better: BetterLower, Role: MetricDecides, Arms: []ArmValue{armValue}, Comparisons: []Comparison{comparison}, Note: "matured units 0 of 10", Scores: &scoreDetail}
	scoreDetail = ScoreDetail{Sources: []string{"judge"}, Judge: "helpful", JudgeVersion: 2, Status: JudgeGate, Others: []ScoreGroup{scoreGroup}}
	scoreGroup  = ScoreGroup{Source: "judge", Judge: "helpful", JudgeVersion: 1, Calls: 40}
	verdict     = Verdict{Status: StatusBetter, Winner: "concise", Decided: true, Arms: map[string]string{"concise": VerdictBetter}}
	alert       = ReportAlert{Type: AlertDecided, At: t0, Channels: []AlertDelivery{{Channel: "ops", Sent: true, Error: "x"}}}
	replay      = ReplaySummary{RunID: "r1", Dataset: "d1", StartedAt: t0, Phase: 2, Summary: raw, Gate: raw, Changed: []string{"concise"}}
	archArm     = ABArchiveArm{Name: "short", Control: true, Description: "d", Config: raw}
	dialect     = Dialect{Thinking: DialectEnableThinking, StreamUsage: DialectAlways, CostField: DialectOpenRouter, ImageOptions: DialectProviderOptions, ImageAPI: DialectChat, ImageInputs: DialectURL, Speed: DialectProviderOptions, Upstream: DialectStream}
	unitRule    = UnitRule{When: map[string]string{FactSize: "1024x1024"}, PerUnit: 0.04}
	mapping     = Mapping{Method: "POST", Path: "/v1/classify", Request: "{'input': req.input}", Response: "{'text': resp.body.text}", Usage: "{'units': 1.0}", Error: "'bad_request'", Refuse: "''"}
	sample      = Sample{Type: TypeChat, Request: raw, Status: 200, Headers: map[string]string{"x-request-id": "r1"}, Response: raw}
	reqVal      = Request{System: []ContentPart{part}, Messages: []Message{{Role: RoleUser, Content: []ContentPart{part}}}, Tools: []Tool{{Name: "lookup"}}, ToolChoice: &ToolChoice{Mode: "auto"}, ResponseFormat: &ResponseFormat{Type: "text"}, MaxTokens: 10, Temperature: f(0.2), TopP: f(0.9), Stop: []string{"\n"}, Thinking: ThinkingHigh, Stream: true, PromptCacheKey: "k", SessionID: "s", Format: "native", Variables: map[string]string{"name": "Ana"}, Extra: map[string]json.RawMessage{"x": raw}}
	pmsg        = PromptMessage{Role: RoleUser, Content: "Hi {{name}}", Placeholder: "history"}
	pvar        = PromptVariable{Name: "name", Required: &yes, Default: "Ana", Description: "who"}
	pref        = PromptVersionRef{Name: "support/tone", Version: 2}
	resolved    = ResolvedPrompt{Name: "support/a", Version: 3, Label: "production", Type: "chat", Text: "t",
		Messages: []PromptMessage{pmsg}, Variables: []PromptVariable{pvar}, Includes: []PromptVersionRef{pref}, Hash: "0123456789abcdef"}
	inboxCost, inboxNewCost, inboxUnconfirmed = 3.5, 1.75, false
)

type contractCase struct {
	name   string
	value  any    // every top-level field set
	keys   string // every JSON key, space separated
	always string // the keys a zero value still writes (no omitempty)
}

var contractCases = []contractCase{
	{name: "Object",
		value:  Object{Project: "p", Kind: KindModel, Name: "m1", Version: 3, Spec: raw, Deleted: true, UpdatedAt: t0, UpdatedBy: "k", FormerNames: []string{"m0"}},
		keys:   "project kind name version spec deleted updated_at updated_by former_names",
		always: "project kind name version spec updated_at updated_by"},
	{name: "Change",
		value:  Change{ID: 1, Project: "p", Kind: KindModel, Name: "m1", Version: 3, Before: raw, After: raw, Reason: "r", Actor: "a", ActorKind: "key", OnBehalfOf: "o", RevertOf: &id42, OriginAt: &t0, OriginBy: "git:ana", ChangeSet: &id42, RenamedFrom: "m0", CreatedAt: t1},
		keys:   "id project kind name version before after reason actor actor_kind on_behalf_of revert_of origin_at origin_by change_set renamed_from created_at",
		always: "id project kind name version reason actor actor_kind created_at"},
	{name: "ChangeSet",
		value:  ChangeSet{ID: 7, Project: "p", Title: "Edit 2 models", Note: "n", Actor: "a", ActorKind: "key", OnBehalfOf: "o", RevertOf: &id42, Size: 2, CreatedAt: t1, NoUndo: true, UndoneBy: &id42},
		keys:   "id project title note actor actor_kind on_behalf_of revert_of size created_at no_undo undone_by",
		always: "id project title note actor actor_kind size created_at"},
	{name: "VendorSpec",
		value: VendorSpec{Adapter: "openai", BaseURL: "https://example.com/v1", KeyRef: "k", KeyHeader: "api-key", Headers: map[string]string{"h": "v"}, MaxTokensField: "max_completion_tokens", Catalog: &vcat,
			Auth: AuthSigV4, Region: "us-east-1", Service: "bedrock", Platform: "vertex", Project: "p1", Query: map[string]string{"api-version": "1"},
			Dialect: &dialect, Mapping: map[OperationType]Mapping{TypeChat: mapping}, Samples: []Sample{sample}, Privacy: &vpriv, OTelProvider: "aws.bedrock",
			Batch: &vbatch, Upstream: &upstreamRules},
		keys:   "adapter base_url key_ref key_header headers max_tokens_field catalog upstream auth region service platform project query dialect mapping samples privacy otel_provider batch",
		always: "adapter base_url"},
	{name: "Price", value: price,
		keys:   "input cache_read cache_write cache_write_long reasoning output audio_input image_input audio_output image_output per_unit unit_kind unit_name unit_rules source_url as_of source included",
		always: ""},
	{name: "Capabilities", value: model.Capabilities,
		keys:   "thinking_levels tools json_schema streaming prompt_cache max_output_tokens context_window no_temperature thinking_budgets",
		always: ""},
	{name: "Limits", value: rv.Limits, keys: "concurrency rpm tpm", always: ""},
	{name: "RouteVendor", value: rv,
		keys:   "vendor vendor_model weight limits on service_tier lane price speed capabilities no_temperature max_tokens reasoning max_input_tokens rate_limit timeout_ms first_token_ms first_answer_ms idle_ms retry_ms prompt_cache_rules dialect via body privacy credential send",
		always: "vendor vendor_model"},
	{name: "Tier", value: Tier{Vendors: []RouteVendor{rv}, Pool: &budPool}, keys: "vendors pool", always: "vendors"},
	{name: "ModelSpec", value: model,
		keys:   "family catalog aliases types capabilities price route reserve_ms",
		always: "types route"},
	{name: "CachePolicy", value: *sett.Cache, keys: "response ttl_seconds scope sampling buckets ignore_fields plan hold_ms predict", always: ""},
	{name: "PromptRef", value: PromptRef{Name: "p", Label: "prod", Version: 4}, keys: "name label version", always: "name"},
	{name: "Settings", value: sett,
		keys:   "model vendors thinking max_tokens temperature prompt cache capture privacy picks tenant_keys flex eval_gate",
		always: ""},
	{name: "GroupSpec", value: GroupSpec{Settings: sett, Owners: []string{"o"}}, keys: "settings owners", always: ""},
	{name: "Variant", value: Variant{Name: "a", Weight: 50, Settings: sett}, keys: "name weight settings", always: "name weight"},
	{name: "OperationSpec",
		value: OperationSpec{Group: "g", Type: TypeChat, Sensitive: true, NoBatch: true, Settings: sett, Variants: []Variant{{Name: "a", Weight: 1}},
			BudgetModel: "m2"},
		keys:   "group type sensitive no_batch settings variants budget_model",
		always: "group type"},
	{name: "OverrideSpec",
		value:  OverrideSpec{Tenant: "t", Entity: "e", Operation: "o", Group: "g", Settings: sett},
		keys:   "tenant entity operation group settings",
		always: ""},
	{name: "SettingsSpec",
		value: SettingsSpec{Defaults: sett, ChangeWebhookURL: "https://example.com/hook", WebhookSecretRef: "hook.key",
			CaptureDays: 7, Members: map[string]Role4Key{"@example.com": RoleRead}, AB: &ABSettings{ReportEverySeconds: 60}, Catalog: catSettings,
			CacheMaxBytes: 1, CacheMaxTTLSeconds: 60, CacheHotShare: 0.9, CacheWarmShare: 0.6, CacheFingerprintDays: 7, CacheNotify: []string{"ops"},
			Prompts: &PromptSettings{ProtectedLabels: []string{"production"}, Locked: []string{"billing/"}},
			Tests:   &TestSettings{RunCapUSD: 2}, VerdictDays: 60,
			Observability: &ObservabilitySettings{TraceURL: "https://traces.example.com/trace/{trace_id}"},
			Batch:         &batchSettings,
			AdminOnly:     []string{"support.private"}},
		keys: "defaults change_webhook_url webhook_secret_ref capture_days members ab catalog " +
			"cache_max_bytes cache_max_ttl_seconds cache_hot_share cache_warm_share cache_fingerprint_days cache_notify " +
			"prompts tests verdict_days observability batch admin_only",
		always: ""},
	{name: "CacheHint", value: CacheHint{TTLSeconds: 300}, keys: "ttl_seconds", always: ""},
	{name: "ContentPart", value: part,
		keys:   "type text image_url document_url filename tool_call_id signature cache raw",
		always: "type"},
	{name: "ToolCall", value: call, keys: "id name arguments", always: "id name arguments"},
	{name: "ToolCallDelta", value: delta, keys: "index id name arguments", always: "index"},
	{name: "Message",
		value:  Message{Role: RoleAssistant, Content: []ContentPart{part}, ToolCalls: []ToolCall{call}, ToolCallID: "tc1", IsError: true},
		keys:   "role content tool_calls tool_call_id is_error",
		always: "role"},
	{name: "Tool",
		value:  Tool{Name: "lookup", Description: "d", Schema: raw, Strict: true, Cache: &CacheHint{TTLSeconds: 1}},
		keys:   "name description schema strict cache",
		always: "name"},
	{name: "ToolChoice", value: ToolChoice{Mode: "tool", Name: "lookup", DisableParallel: true}, keys: "mode name disable_parallel", always: "mode"},
	{name: "ResponseFormat",
		value:  ResponseFormat{Type: "json_schema", Name: "n", Schema: raw, Strict: true},
		keys:   "type name schema strict",
		always: "type"},
	{name: "Request", value: reqVal,
		keys:   "system messages tools tool_choice response_format max_tokens temperature top_p stop thinking stream prompt_cache_key session_id format variables extra",
		always: "messages"},
	{name: "Usage", value: usage,
		keys: "input_tokens cache_read_tokens cache_write_tokens cache_write_long_tokens reasoning_tokens output_tokens units unit_kind vendor_cost_usd raw " +
			"audio_input_tokens image_input_tokens audio_output_tokens image_output_tokens units_counted facts",
		always: "input_tokens cache_read_tokens cache_write_tokens cache_write_long_tokens reasoning_tokens output_tokens"},
	{name: "Response",
		value:  Response{ID: "r1", VendorModel: "vm1", Content: []ContentPart{part}, ToolCalls: []ToolCall{call}, FinishReason: "stop", Usage: usage, SchemaMode: "json_schema", Format: "openai", Extra: map[string]json.RawMessage{"x": raw}},
		keys:   "id vendor_model content tool_calls finish_reason usage format extra",
		always: "id vendor_model finish_reason usage"},
	{name: "Chunk",
		value:  Chunk{ID: "r1", VendorModel: "vm1", Content: []ContentPart{part}, ToolCalls: []ToolCallDelta{delta}, FinishReason: "stop", Usage: &usage},
		keys:   "id vendor_model content tool_calls finish_reason usage",
		always: ""},
	{name: "EmbedRequest", value: EmbedRequest{Input: []string{"a"}, Dimensions: 8}, keys: "input dimensions", always: "input"},
	{name: "EmbedResponse", value: EmbedResponse{Vectors: [][]float32{{0.5, 0.25}}, Usage: usage}, keys: "vectors usage", always: "vectors usage"},
	{name: "RerankRequest", value: RerankRequest{Query: "q", Documents: []string{"d"}, TopN: 1}, keys: "query documents top_n", always: "query documents"},
	{name: "RerankResult", value: RerankResult{Index: 1, Score: 0.5}, keys: "index score", always: "index score"},
	{name: "RerankResponse", value: RerankResponse{Results: []RerankResult{{Index: 1, Score: 0.5}}, Usage: usage}, keys: "results usage", always: "results usage"},
	{name: "CallRow",
		value: CallRow{ID: "id", CallID: "cid", Attempt: 2, Project: "p", StartedAt: t0, Operation: "o", Group: "g", Variant: "v",
			Type: TypeChat, Model: "m", ModelVersion: 3, Vendor: "v1", VendorModel: "vm1", Status: "error", ErrorKind: ErrTimeout,
			ErrorMessage: "upstream timed out", HTTPStatus: 504, FinishReason: "length", Tier: 1, FellBack: true, Stream: true, Usage: usage, CostUSD: 0.02, CostSource: CostPriceTable, LatencyMS: 900,
			TTFTMS: 100, CacheStatus: CacheHit, ThinkingAsked: ThinkingHigh, ThinkingSent: ThinkingMedium, PromptName: "p", PromptVersion: 2,
			Tenant: "t", Entity: "e", UnitKey: "u", ConfigHash: "h", Trusted: true, Source: SourceGateway, ExternalID: "x", Sensitive: true, HasCapture: true,
			CacheReason: "no-store", CacheHitOf: "cid0", SavedUSD: 0.01, CachePlanID: 7, BudgetAction: BudgetRerouted, BudgetName: "b1",
			Lane: LaneFlex, JobID: "j1", Run: "r1", VariantForced: true, Experiment: "x1", Family: "fam", CatalogModel: "lab/m1",
			TraceID: "0af7651916cd43dd8448eb211c80319c", ParentSpanID: "b7ad6b7169203331", SessionID: "s1", Caller: "ci",
			Payer: PayerTenant, TenantKeyID: "tk1", Privacy: "zdr", PrivacyMet: true, Picked: "m2", Dimensions: 256, SchemaMode: "tool",
			ThinkingCaller: ThinkingNone, LeftOut: "left out for an input of about 3000 tokens: v1 vm1 (max_input_tokens 2400)"},
		keys: "id call_id attempt project started_at operation group variant type model model_version vendor vendor_model status " +
			"error_kind error_message http_status finish_reason tier fell_back stream usage cost_usd cost_source latency_ms ttft_ms cache_status thinking_asked thinking_sent " +
			"prompt_name prompt_version tenant entity unit_key config_hash trusted source external_id sensitive has_capture " +
			"cache_reason cache_hit_of saved_usd cache_plan_id budget_action budget_name lane job_id run variant_forced experiment family catalog_model " +
			"trace_id parent_span_id session_id caller payer tenant_key_id privacy privacy_met picked dimensions schema_mode thinking_caller left_out",
		always: "id call_id attempt project started_at operation group variant type model model_version vendor vendor_model status " +
			"tier usage cost_usd cost_source latency_ms cache_status trusted source"},
	{name: "SpendRow",
		value: SpendRow{Key: "g", Day: "2026-01-02", Others: true, Calls: 3, CostUSD: 0.5, WastedCostUSD: 0.25, UnpricedCalls: 2,
			InputTokens: 1, CacheReadTokens: 2, CacheWriteTokens: 3, CacheWriteLongTokens: 6, ReasoningTokens: 4, OutputTokens: 5, Errors: 1, Total: true},
		keys: "key day others calls cost_usd wasted_cost_usd unpriced_calls input_tokens cache_read_tokens cache_write_tokens " +
			"cache_write_long_tokens reasoning_tokens output_tokens errors",
		always: "key calls cost_usd wasted_cost_usd unpriced_calls input_tokens cache_read_tokens cache_write_tokens cache_write_long_tokens " +
			"reasoning_tokens output_tokens errors"},
	{name: "Capture",
		value: Capture{CallID: "c", Project: "p", Operation: "o", CreatedAt: t0, ExpiresAt: t1, Request: []byte("req"), Response: []byte("resp"),
			TraceID: "4bf92f3577b34da6a3ce929d0e0e4736"},
		keys:   "call_id project operation created_at expires_at request response",
		always: "call_id project operation created_at expires_at request response"},
	{name: "APIKey",
		value:  APIKey{ID: "k1", Project: "p", Name: "ci", Role: RoleChange, Prefix: "bobr_abcdefg", CreatedAt: t0, RevokedAt: &t1, LastUsedAt: &t1, Client: "claude-code", Tenant: "acme", Grants: []string{GrantTenantKeys}},
		keys:   "id project name role prefix created_at revoked_at last_used_at client tenant grants",
		always: "id project name role prefix created_at"},
	{name: "Resolved",
		value: Resolved{Operation: "o", Group: "g", Variant: "v", Type: TypeChat, Sensitive: true, Settings: sett,
			ModelName: "m1", ModelVersion: 3, Prompt: &resolved, PromptLatest: map[string]int64{"support/a": 3}, PromptFromOverride: true,
			Model: model, ConfigHash: "h", Vendors: map[string]VendorEndpoint{"v1": endpoint},
			Experiment: "x1", NoDirectFallback: true, BudgetSwitch: &budSwitch, Privacy: &need, Picked: "m2", Dropped: []RouteDrop{drop}, Lane: LaneFlex},
		keys: "operation group variant type sensitive settings model_name model_version prompt model config_hash vendors experiment no_direct_fallback " +
			"budget_switch privacy picked dropped lane",
		always: "operation group variant type sensitive settings model_name model_version model config_hash"},
	{name: "VendorEndpoint", value: endpoint, keys: "adapter base_url key_header max_tokens_field", always: "adapter base_url"},
	{name: "Principal",
		value:  Principal{Project: "p", Name: "ci", Kind: "key", Role: RoleRead, Tenant: "acme", Grants: []string{GrantTenantKeys}},
		keys:   "project name kind role tenant grants",
		always: "project name kind role"},
	{name: "SecretInfo",
		value:  SecretInfo{Name: "hook-secret", UpdatedAt: t0},
		keys:   "name updated_at",
		always: "name updated_at"},
	{name: "Notification",
		value:  Notification{Kind: "budget", Title: "t", Text: "x", Severity: "warning", At: t0, Link: "/app/budgets", Data: raw},
		keys:   "kind title text severity at link data",
		always: "kind title text severity at"},

	// budgets: the budgets' types.
	{name: "BudgetScope", value: budScope, keys: "vendor model group operation tenant payer caller", always: ""},
	{name: "BudgetSpec", value: budSpec,
		keys:   "match exclude split_by metric limit bucket_limits window timezone starts_at alert_at notify hard mode fail switch_to exempt former_names note",
		always: "limit"},
	{name: "BudgetExemption", value: budExemption, keys: "models until", always: "models until"},
	{name: "BudgetSwitch", value: budSwitch, keys: "from to budgets", always: "from to budgets"},
	{name: "Quota",
		value: Quota{Budget: "quota.caller.c1", Caller: "c1", Tenant: "t1", LimitUSD: 50, Window: BudgetMonth, AlertAt: 0.8,
			AtLimit: QuotaSwitch, SwitchTo: "m2", SpentUSD: 12.5, Share: 0.25},
		keys:   "budget caller tenant limit_usd window alert_at at_limit switch_to spent_usd share",
		always: "budget limit_usd window alert_at at_limit spent_usd share"},
	{name: "QuotaRequest",
		value: QuotaRequest{Callers: []string{"c1"}, Tenants: []string{"t1"}, LimitUSD: 50, Window: BudgetDay, AlertAt: f(0.5),
			AtLimit: QuotaSwitch, SwitchTo: "m2"},
		keys:   "callers tenants limit_usd window alert_at at_limit switch_to",
		always: "limit_usd window at_limit"},
	{name: "BudgetKey", value: BudgetKey{Budget: "b1", DefHash: "h1", WindowStart: t0},
		keys: "budget def_hash window_start", always: "budget def_hash window_start"},
	{name: "BudgetDef", value: BudgetDef{Budget: "b1", DefHash: "h1", CreatedAt: t0, CountedAt: &t1},
		keys: "budget def_hash created_at counted_at", always: "budget def_hash created_at"},
	{name: "BudgetBucket", value: budBucket,
		keys:   "bucket spent limit used remaining state forecast",
		always: "bucket spent limit used remaining state"},
	{name: "BudgetStatus",
		value: BudgetStatus{Name: "b1", Spec: budSpec, DefHash: "h1", State: BudgetLevelAlert, WindowStart: t0, ResetsAt: &t1,
			Spent: 10, Limit: 300, Used: 0.03, BucketCounts: map[BudgetLevel]int{BudgetLevelOK: 2}, Buckets: []BudgetBucket{budBucket},
			NextCursor: "c", Forecast: &budForecast, Bounds: &budBounds, UntrustedSpent: f(1.5)},
		keys: "name spec def_hash state window_start resets_at spent limit used bucket_counts buckets next_cursor forecast bounds " +
			"untrusted_spent",
		always: "name spec def_hash state window_start spent limit used bucket_counts"},
	{name: "BudgetBounds", value: budBounds,
		keys: "in_flight overshoot_estimate early_refusal_max", always: "in_flight overshoot_estimate early_refusal_max"},
	{name: "BudgetForecast", value: budForecast,
		keys:   "bucket spent remaining rate_per_day since runs_out_at runs_out_in_window",
		always: "bucket spent remaining rate_per_day since runs_out_in_window"},
	{name: "BudgetExplain",
		value:  BudgetExplain{Name: "b1", Sentence: "s", SQL: "SELECT 1", WindowStart: t0, Counter: 10, Ledger: 9.5, Drift: 0.5},
		keys:   "name sentence sql window_start counter ledger drift",
		always: "name sentence sql window_start counter ledger drift"},
	{name: "BudgetPreview", value: BudgetPreview{Windows: []BudgetPreviewWindow{budWindow}}, keys: "windows", always: "windows"},
	{name: "BudgetPreviewWindow", value: budWindow, keys: "start end buckets", always: "start buckets"},
	{name: "BudgetPreviewBucket", value: budPreviewBucket,
		keys:   "bucket spent limit crossed days exhausted_at calls_after_limit",
		always: "bucket spent limit crossed days calls_after_limit"},
	{name: "BudgetBurnDay", value: budDay, keys: "day spent", always: "day spent"},
	{name: "BudgetCrossing", value: budCrossing, keys: "fraction at", always: "fraction at"},
	{name: "BudgetCheck",
		value:  BudgetCheck{Operation: "o", Tenant: "t1", WouldAdmit: true, SwitchTo: "m2", Budgets: []BudgetCheckRow{budCheckRow}},
		keys:   "operation tenant would_admit switch_to budgets",
		always: "operation would_admit budgets"},
	{name: "BudgetCheckRow", value: budCheckRow,
		keys:   "budget bucket metric spent limit remaining hard mode would_admit resets_at",
		always: "budget bucket metric spent limit remaining hard mode would_admit"},
	{name: "BudgetAlert",
		value: BudgetAlert{ID: 7, Project: "p", Budget: "b1", DefHash: "h1", Bucket: "tenant=t1", WindowStart: t0, Kind: BudgetAlertThreshold,
			Fraction: 0.8, Spent: 240, Limit: 300, Metric: BudgetUSD, Mode: BudgetEnforce, RunsOutAt: &t1, Vendor: "v1", KeyID: "k1",
			Model: "m2", FiredAt: t0, DeliveredAt: &t1, DeliveryError: "e"},
		keys: "id project budget def_hash bucket window_start kind fraction spent limit metric mode runs_out_at vendor key_id model " +
			"fired_at delivered_at delivery_error",
		always: "id project budget def_hash bucket window_start kind fraction spent limit fired_at"},
	{name: "PoolSpec", value: budPool, keys: "initial min queue_ms", always: ""},
	{name: "VendorCapacity",
		value: VendorCapacity{Credential: "0123456789abcdef", VendorModel: "vm1", Node: "n1", Project: "p", Vendor: "v1", Concurrency: 4.5,
			RPM: 60, TPM: 100000, InFlight: 2, LimitsSource: "learned", LastRateLimitAt: &t1, UpdatedAt: t0},
		keys:   "credential vendor_model node project vendor concurrency rpm tpm in_flight limits_source last_rate_limit_at updated_at",
		always: "credential vendor_model node project vendor concurrency rpm tpm in_flight limits_source updated_at"},
	{name: "CapacityMember", value: capMember,
		keys: "model vendor vendor_model concurrency ceiling in_flight rpm tpm limits_source last_rate_limit_at share_last_hour " +
			"rate_limits_last_hour saved_at",
		always: "model vendor vendor_model concurrency ceiling in_flight rpm tpm limits_source share_last_hour rate_limits_last_hour"},
	{name: "CapacityList", value: CapacityList{Members: []CapacityMember{capMember}, Holds: []VendorHold{budHold},
		Circuits: []OpenCircuit{{Model: "m1", Vendor: "v1", Until: t0, Trial: true}}},
		keys: "members holds circuits", always: "members holds circuits"},
	{name: "OpenCircuit", value: OpenCircuit{Model: "m1", Vendor: "v1", Until: t0, Trial: true},
		keys: "model vendor until trial", always: "vendor until trial"},
	{name: "CapacityReset", value: CapacityReset{Vendor: "v1", VendorModel: "vm1"}, keys: "vendor vendor_model", always: "vendor"},
	{name: "VendorHold", value: budHold,
		keys: "project vendor key_id reason held_until set_at", always: "project vendor key_id reason held_until set_at"},
	{name: "HoldRelease", value: HoldRelease{Vendor: "v1", KeyID: "k1"}, keys: "vendor key_id", always: "vendor"},
	{name: "NodeInfo", value: NodeInfo{ID: "n1", StartedAt: t0, LastSeen: t1, Version: "1.0"},
		keys: "id started_at last_seen version", always: "id started_at last_seen version"},
	{name: "VendorBill", value: VendorBill{Vendor: "v1", Day: "2026-11-01", AmountUSD: 12.5, Source: "csv", ImportedAt: t0},
		keys: "vendor day amount_usd source imported_at", always: "vendor day amount_usd"},
	{name: "BillsImport", value: BillsImport{CSV: "vendor,day,amount_usd\nv1,2026-11-01,12.5\n"}, keys: "csv", always: "csv"},
	{name: "BillReconcileRow",
		value: BillReconcileRow{Vendor: "v1", Day: "2026-11-01", LedgerTrustedUSD: 10, LedgerUSD: 11, BilledUSD: f(12.5), Diff: 2.5,
			DiffPct: 0.25, Flag: true},
		keys:   "vendor day ledger_trusted_usd ledger_usd billed_usd diff diff_pct flag",
		always: "vendor day ledger_trusted_usd ledger_usd diff diff_pct flag"},

	// The A/B workstream's types (ab.go).
	{name: "ExperimentSpec", value: expSpec,
		keys:   "operation control unit primary guardrails metrics outcome_window_seconds mde planned_units alpha mode auto_stop state started_at ended_at end_reason shipped",
		always: "operation primary"},
	{name: "MetricRef", value: expSpec.Primary, keys: "metric better", always: "metric"},
	{name: "Guardrail", value: expSpec.Guardrails[0], keys: "metric max_worse relative", always: "metric max_worse"},
	{name: "ABSettings",
		value:  ABSettings{ReportEverySeconds: 60, MaxRunning: 5, Notify: []string{"ops"}, ReplayCapUSD: 1.5},
		keys:   "report_every_seconds max_running notify replay_cap_usd",
		always: ""},
	{name: "Outcome",
		value:  Outcome{ID: "o1", Name: "reply", Unit: "u1", Tenant: "t1", Entity: "e1", CallID: "c1", Value: 2, At: t0, ExternalID: "x1", ReceivedAt: t1},
		keys:   "id name unit tenant entity call_id value at external_id received_at",
		always: "id name value at received_at"},
	{name: "Phase", value: phase,
		keys:   "number start end change_id weights arms variants",
		always: "number start change_id weights arms variants"},
	{name: "PhaseEvent", value: event, keys: "at type phase change_id kind name detail", always: "at type phase"},
	{name: "SplitCheck",
		value: SplitCheck{Status: SplitOK, Evidence: f(0.3), Units: map[string]int64{"concise": 10}, Expected: map[string]float64{"concise": 0.5},
			Crossovers: 1, LeakUnits: 2, NoUnitCalls: 3},
		keys:   "status evidence units expected crossovers leak_units no_unit_calls",
		always: "status units expected crossovers leak_units no_unit_calls"},
	{name: "ArmSummary",
		value: ArmSummary{Variant: "concise", Weight: 50, Control: true, Units: 10, Calls: 20, SpendUSD: 0.5, Crossovers: 1, NoUnitCalls: 2,
			Models: map[string]int64{"m1": 20}, Sent: []ArmSent{{Model: "m1", Calls: 20}}, ExtraCostPerDayUSD: f(1.5)},
		keys:   "variant weight control units calls spend_usd crossovers no_unit_calls models sent extra_cost_per_day_usd",
		always: "variant weight units calls spend_usd crossovers no_unit_calls"},
	{name: "ArmSent",
		value:  ArmSent{Model: "m1", Thinking: ThinkingLow, Prompt: "support-reply", PromptVersion: &id42, Calls: 20},
		keys:   "model thinking prompt prompt_version calls",
		always: "model calls"},
	{name: "ArmValue", value: armValue, keys: "variant value n low high", always: "variant n"},
	{name: "Comparison", value: comparison,
		keys:   "variant change low high relative relative_low relative_high verdict alpha units_needed units_needed_over_10x",
		always: "variant verdict alpha"},
	{name: "MetricResult", value: metric, keys: "metric better role arms comparisons note scores", always: "metric better role arms"},
	{name: "ScoreDetail", value: scoreDetail, keys: "sources judge judge_version status others", always: "sources"},
	{name: "ScoreGroup", value: scoreGroup, keys: "source judge judge_version calls", always: "source calls"},
	{name: "GuardrailResult",
		value:  GuardrailResult{Metric: "error_rate", MaxWorse: 0.02, Relative: true, Variant: "concise", Change: f(0.01), Low: f(0), High: f(0.03), Bound: f(0.03), Broken: true},
		keys:   "metric max_worse relative variant change low high bound broken",
		always: "metric max_worse variant broken"},
	{name: "Verdict", value: verdict, keys: "status winner decided arms", always: "status decided"},
	{name: "AlertDelivery", value: alert.Channels[0], keys: "channel sent error", always: "channel sent"},
	{name: "ReportAlert", value: alert, keys: "type at channels", always: "type at channels"},
	{name: "ReplaySummary", value: replay, keys: "run_id dataset started_at phase summary gate changed", always: "run_id dataset started_at phase"},
	{name: "ABArchiveArm", value: archArm, keys: "name control description config", always: "name"},
	{name: "ABArchiveExperiment",
		value: ABArchiveExperiment{Name: "subject/short", Tenant: "acme", Kind: "subject_line", Title: "Short subjects", Hypothesis: "h",
			PrimaryMetric: "reply_rate", Arms: []ABArchiveArm{archArm}, Status: "concluded", Decision: raw, StartedAt: &t0, EndedAt: &t1,
			OriginAt: t0, OriginBy: "ana", Meta: raw, ExternalID: "x1", Line: 3},
		keys:   "name tenant kind title hypothesis primary_metric arms status decision started_at ended_at origin_at origin_by meta external_id",
		always: "name arms origin_at external_id"},
	{name: "ABArchiveReadout",
		value:  ABArchiveReadout{Experiment: "subject/short", At: t0, Payload: raw, ExternalID: "x1"},
		keys:   "experiment at payload external_id",
		always: "experiment at payload external_id"},
	{name: "ABArchiveAssignment",
		value:  ABArchiveAssignment{Experiment: "subject/short", UnitKey: "u1", Arm: "short", At: t0, Meta: raw, ExternalID: "x1"},
		keys:   "experiment unit_key arm at meta external_id",
		always: "experiment unit_key arm at external_id"},
	{name: "ABArchiveExperimentCounts",
		value: ABArchiveExperimentCounts{Inserted: 1, Updated: 2, Unchanged: 3}, keys: "inserted updated unchanged", always: "inserted updated unchanged"},
	{name: "ABArchiveRowCounts", value: ABArchiveRowCounts{Inserted: 1, Skipped: 2}, keys: "inserted skipped", always: "inserted skipped"},
	{name: "ABArchiveResult",
		value: ABArchiveResult{Experiments: ABArchiveExperimentCounts{Inserted: 1}, Readouts: ABArchiveRowCounts{Inserted: 1},
			Assignments: ABArchiveRowCounts{Skipped: 1}, DryRun: true, UnknownExperiments: []string{"ghost"},
			Renamed: map[string]string{"subject/short": "subject/shorter"}},
		keys:   "experiments readouts assignments dry_run unknown_experiments renamed",
		always: "experiments readouts assignments dry_run"},
	{name: "ABArchiveSummary",
		value: ABArchiveSummary{Name: "subject/short", Tenant: "acme", Kind: "subject_line", Title: "Short subjects", Status: "concluded",
			PrimaryMetric: "reply_rate", Arms: 2, StartedAt: &t0, EndedAt: &t1, OriginAt: t0, OriginBy: "ana", Readouts: 3, Assignments: 4,
			ReadOnly: true},
		keys:   "name tenant kind title status primary_metric arms started_at ended_at origin_at origin_by readouts assignments read_only",
		always: "name tenant kind title status primary_metric arms started_at ended_at origin_at origin_by readouts assignments read_only"},
	{name: "ABArchivePage",
		value:  ABArchivePage{Experiments: []ABArchiveSummary{{Name: "subject/short"}}, Total: 1, NextCursor: "c"},
		keys:   "experiments total next_cursor",
		always: "experiments total next_cursor"},
	{name: "ABArchiveDetail",
		// The embedded experiment's Line is internal and never written, so the round trip needs it zero.
		value: ABArchiveDetail{ABArchiveExperiment: ABArchiveExperiment{Name: "subject/short", Tenant: "acme", Kind: "subject_line",
			Title: "Short subjects", Hypothesis: "h", PrimaryMetric: "reply_rate", Arms: []ABArchiveArm{archArm}, Status: "concluded",
			Decision: raw, StartedAt: &t0, EndedAt: &t1, OriginAt: t0, OriginBy: "ana", Meta: raw, ExternalID: "x1"},
			ImportedAt: t1, ImportedBy: "importer", ReadOnly: true,
			Readouts:          []ABArchiveReadout{{Experiment: "subject/short", At: t0, Payload: raw, ExternalID: "r1"}},
			ReadoutsTruncated: true, NextAfter: "c1", AssignmentsByArm: map[string]int64{"short": 2}},
		keys: "name tenant kind title hypothesis primary_metric arms status decision started_at ended_at origin_at origin_by meta " +
			"external_id imported_at imported_by read_only readouts readouts_truncated next_after assignments_by_arm",
		always: "name arms origin_at external_id imported_at imported_by read_only readouts readouts_truncated assignments_by_arm"},
	{name: "Report",
		value: Report{Project: "p", Experiment: "x1", Operation: "op1", Phase: 2, Phases: 3, Start: t0, End: &t1, ComputedAt: t1,
			State: ExperimentRunning, Control: "default", Unit: UnitUnit, Mode: ExperimentModeSequential, Alpha: 0.05,
			NoControl: true, NotInForce: true, Stale: true, Hourly: true, SplitCheck: SplitCheck{Status: SplitOK},
			Arms: []ArmSummary{{Variant: "default"}}, Metrics: []MetricResult{metric},
			Guardrails: []GuardrailResult{{Metric: "error_rate", Variant: "concise"}}, Verdict: verdict,
			Result: &ExperimentResult{Status: StatusUndecided, Control: "default", Sentence: "s"},
			Events: []PhaseEvent{event}, Replay: &replay, Alerts: []ReportAlert{alert}},
		keys: "project experiment operation phase phases start end computed_at state control unit mode alpha no_control " +
			"not_in_force stale hourly split_check arms metrics guardrails verdict result events replay alerts",
		always: "project experiment operation phase phases start computed_at state control unit mode alpha split_check arms metrics verdict"},
	{name: "ExperimentResult",
		value: ExperimentResult{Status: StatusUndecided, Winner: "concise", Control: "default", Arm: "concise", Metric: "cost_per_call",
			Change: f(-0.1), Low: f(-0.2), High: f(0.01), Relative: f(-0.2), RelativeLow: f(-0.3), RelativeHigh: f(0.02),
			UnitsNeeded: &id42, Sentence: "Undecided: concise against control default on cost_per_call is -20.0%."},
		keys:   "status winner control arm metric change low high relative relative_low relative_high units_needed sentence",
		always: "status control sentence"},
	{name: "ReportPoint",
		value:  ReportPoint{Hour: t0, ComputedAt: t1, Phase: 2, Metric: "cost_per_call", Arms: []ArmValue{armValue}, Comparisons: []Comparison{comparison}},
		keys:   "hour computed_at phase metric arms comparisons",
		always: "hour computed_at phase metric arms"},
	{name: "ExperimentSummary",
		value: ExperimentSummary{Name: "x1", Version: 3, Spec: expSpec, Phase: &phase, ReportPhase: 2, ComputedAt: &t1, Split: SplitOK,
			Verdict: &verdict, Primary: &metric},
		keys:   "name version spec phase report_phase computed_at split verdict primary",
		always: "name version spec"},
	{name: "ExperimentDetail",
		value:  ExperimentDetail{Name: "x1", Version: 3, Spec: expSpec, Phases: []Phase{phase}, Events: []PhaseEvent{event}},
		keys:   "name version spec phases events",
		always: "name version spec phases events"},
	{name: "PlanCounts", value: PlanCounts{Fixed: 100, Sequential: 140}, keys: "fixed sequential", always: "fixed sequential"},
	{name: "Plan",
		value: Plan{Operation: "op1", Metric: "cost_per_call", MDE: 0.05, Alpha: 0.05, Power: 0.8, Share: 0.5, Since: t0, Units: 600, Baseline: 0.01,
			UnitVariance: 0.002, UnitsPerDay: 300, UnitsPerArm: PlanCounts{Fixed: 100, Sequential: 140}, Days: 3, DaysFixed: 2},
		keys:   "operation metric mde alpha power share since units baseline unit_variance units_per_day units_per_arm days days_fixed",
		always: "operation metric mde alpha power share since units baseline unit_variance units_per_day units_per_arm days days_fixed"},

	// rate limits: the rate limits' types.
	{name: "RateLimitScope", value: RateLimitScope{Group: []string{"g"}, Operation: []string{"o"}, Model: []string{"m1"}, Tenant: []string{"t1"}},
		keys: "group operation model tenant", always: ""},
	{name: "RateLimitSpec",
		value: RateLimitSpec{Match: RateLimitScope{Group: []string{"g"}}, Exclude: RateLimitScope{Tenant: []string{"t2"}},
			SplitBy: []BudgetDim{BudgetDimTenant}, RPM: 60, BucketLimits: map[string]int{"t-big": 600}, WaitMS: 30000,
			NoTenant: RateLimitCount, Mode: RateLimitObserve, At: RateLimitAtCall, Note: "n"},
		keys:   "match exclude split_by rpm bucket_limits wait_ms no_tenant mode at note",
		always: "rpm"},

	// catalog: the model catalog's types.
	{name: "FamilySpec",
		value:  FamilySpec{CatalogFamily: "acme/swift", Current: "swift-2", Follow: "latest", Locked: true},
		keys:   "catalog_family current follow locked",
		always: "catalog_family current"},
	{name: "CatalogSourceSpec",
		value:  CatalogSourceSpec{Kind: "file", Location: "demo.yaml", Enabled: &yes, EverySeconds: 3600},
		keys:   "kind location enabled every_seconds",
		always: "kind"},
	{name: "VendorCatalog", value: vcat, keys: "provider list prices templates map", always: ""},
	{name: "IDTemplate", value: tmpl, keys: "labs template", always: "labs template"},
	{name: "CatalogSettings", value: catSettings, keys: "probe notify eval_monthly_cap_usd upstream", always: ""},
	{name: "UpstreamRules", value: upstreamRules, keys: "price_change new_version new_model limits_change", always: ""},
	{name: "CatalogModel", value: catModel,
		keys: "id lab name family release_date knowledge_cutoff status open_weights input_modalities output_modalities " +
			"context_window max_input max_output facts source first_seen_run last_seen_run updated_run",
		always: "id lab name status source"},
	{name: "Offer", value: offer,
		keys: "provider provider_model model_id linked_by price context_window max_output capabilities quantization status " +
			"deprecated_at retires_at successor source_url fetched_at first_seen_run last_seen_run",
		always: "provider provider_model model_id fetched_at"},
	{name: "CatalogFamily",
		value:  CatalogFamily{ID: "acme/swift", Lab: "acme", Members: []CatalogModel{catModel}},
		keys:   "id lab members",
		always: "id lab members"},
	{name: "SourceState",
		value:  SourceState{Name: "demo", ETag: `"e1"`, LastModified: "Mon, 02 Jan 2026 03:04:05 GMT", LastRun: 4, LastOKRun: 3, LastOKAt: t0, Failures: 1, LastError: "timeout"},
		keys:   "name etag last_modified last_run last_ok_run last_ok_at failures last_error",
		always: "name failures"},
	{name: "CatalogRun", value: catRun,
		keys:   "id source project started_at finished_at status payload_sha256 counts error",
		always: "id source project started_at status"},
	{name: "CatalogChange", value: catChange, keys: "run_id subject field before after", always: "run_id subject field before after"},
	{name: "CatalogDiff",
		value: CatalogDiff{Changes: []CatalogChange{catChange}, Missing: []string{"offer:demo-a/swift-1"}, Conflicts: []ReviewItem{review},
			Unattached: 2},
		keys:   "changes missing conflicts",
		always: "changes"},
	{name: "Listing",
		value: Listing{Project: "p", Vendor: "v1", VendorModel: "swift-2-0601", BaseID: "swift-2", ModelID: "acme/swift-2", MatchedBy: "offer",
			Facts: raw, FirstSeen: t0, LastSeen: t1, Missed: 1, GoneSince: t1, GoneReason: "listing"},
		keys:   "project vendor vendor_model base_id model_id matched_by facts first_seen last_seen missed gone_since gone_reason",
		always: "project vendor vendor_model model_id first_seen last_seen missed"},
	{name: "ReviewItem", value: review,
		keys:   "id project kind subject details status opened_at resolved_at resolved_by reason sentence routed",
		always: "id project kind subject status opened_at"},
	{name: "Move",
		value: Move{ID: 1, Project: "p", Family: "swift", ChangeID: 9, FromModel: "swift-2", ToModel: "swift-3", ToCatalog: "acme/swift-3",
			Trigger: "catalog", TemplateRoute: []Tier{{Vendors: []RouteVendor{rv}}}, Predicted: estimate, Measured: raw, MeasuredAt: &t1,
			Evals: []CompareResult{compare}, Status: "moved", CreatedAt: t0},
		keys: "id project family change_id from_model to_model to_catalog trigger template_route predicted measured measured_at " +
			"evals status created_at",
		always: "id project family change_id from_model to_model to_catalog trigger template_route predicted measured measured_at " +
			"evals status created_at"},
	{name: "Notice",
		value: Notice{ID: 1, Project: "p", Type: "family.moved", Subject: "family:swift", Text: "swift moved", Data: raw, CreatedAt: t0,
			Delivery: "pending", Deliveries: map[string]NoticeDelivery{"ops": delivery}, NextAttemptAt: t1},
		keys:   "id project type subject text data created_at delivery deliveries next_attempt_at",
		always: "id project type subject text created_at delivery"},
	{name: "NoticeDelivery", value: delivery, keys: "state attempts last_error sent_at", always: "state attempts"},
	{name: "InboxRef", value: InboxRef{Kind: "model", Name: "small-1"}, keys: "kind name", always: "kind name"},
	{name: "InboxChange", value: InboxChange{Field: "context_window", Before: "128000", After: "200000"},
		keys: "field before after", always: "field before after"},
	{name: "InboxImpact", value: InboxImpact{Operations: 2, Calls7d: 1200, CostUSD7d: &inboxCost, NewCostUSD7d: &inboxNewCost},
		keys: "operations calls_7d cost_usd_7d new_cost_usd_7d", always: "operations calls_7d cost_usd_7d new_cost_usd_7d"},
	{name: "InboxItem",
		value: InboxItem{ID: "price_change:small-1:fake-a:0123456789ab", Kind: InboxPriceChange, Group: InboxGroupModels, State: InboxOpen,
			Title: "fake-a lowered the price of small-1.", Lines: []string{"Its run 7 would have changed nothing."},
			Subject: InboxRef{Kind: "model", Name: "small-1"},
			Touches: []InboxRef{{Kind: "operation", Name: "support.reply"}}, Actions: []string{InboxActApplyPrice, InboxActDismiss},
			Guess: true, Vendor: "fake-a", Model: "small-1", NewModel: "small-1-1214", VendorModel: "small-1-1214",
			PriceConfirmed: &inboxUnconfirmed, PriceBefore: &price, PriceAfter: &price, SetByHand: true, Due: "2027-01-15",
			Changes: []InboxChange{{Field: "context_window", Before: "128000", After: "200000"}},
			Impact:  &InboxImpact{Operations: 1}, ChangeIDs: []int64{9}, CreatedAt: t0, UpdatedAt: t1, ResolvedBy: "ana@example.com"},
		keys: "id kind group state title lines subject touches actions guess vendor model new_model vendor_model price_confirmed " +
			"price_before price_after set_by_hand due changes impact change_ids created_at updated_at resolved_by",
		always: "id kind group state title subject touches actions created_at updated_at"},
	{name: "UpstreamVendorSeen",
		value: UpstreamVendorSeen{Vendor: "fake-a", LastChangeAt: t0, LastChangeKind: InboxNewModel, LastChangeState: InboxOpen,
			LastChangeTitle: "fake-a lists large-1, a model this project does not use yet.", LastChangeResolvedBy: "ana@example.com"},
		keys: "vendor last_change_at last_change_kind last_change_state last_change_title last_change_resolved_by", always: "vendor"},
	{name: "MoveMessage",
		value: MoveMessage{MoveID: 1, Family: "swift", From: "swift-2", To: "swift-3", Identity: "acme/swift-3", Released: "2026-11-20",
			Trigger: "catalog", ServedBy: []VendorSince{since}, NotYet: []string{"v2"}, Prices: []PriceLine{priceLine}, Predicted: estimate,
			Moved: []string{"support.reply"}, Pinned: map[string]string{"support.draft": "swift-2"}, Evals: []string{"support.reply: started"}},
		keys:   "move_id family from to identity released trigger served_by not_yet prices predicted moved pinned evals",
		always: "move_id family from to identity trigger served_by prices predicted moved"},
	{name: "VendorSince", value: since, keys: "vendor since", always: "vendor since"},
	{name: "PriceLine", value: priceLine, keys: "vendor old new unknown", always: "vendor old new"},
	{name: "Estimate", value: estimate,
		keys: "from to delta_monthly_usd delta_percent old_monthly_usd new_monthly_usd calls days operations tenant_calls " +
			"basis unknown notes",
		always: "from to delta_monthly_usd delta_percent old_monthly_usd new_monthly_usd calls days operations tenant_calls"},
	{name: "FamilyStatus",
		value: FamilyStatus{Name: "swift", CatalogFamily: "acme/swift", Follow: "latest", Current: "swift-2", NewestServed: "acme/swift-3",
			Waiting: &FamilyWait{Model: "acme/swift-4", Reason: "no route vendor serves it yet"}, Skipped: []string{"acme/swift-1"}},
		keys:   "name catalog_family follow current newest_served waiting skipped",
		always: "name catalog_family follow current newest_served waiting skipped"},
	{name: "FamilyWait", value: FamilyWait{Model: "acme/swift-4", Reason: "preview"}, keys: "model reason", always: "model reason"},
	{name: "CompareResult", value: compare,
		keys:   "id operation cases cap_usd done error from to spend_usd gate",
		always: "id operation cases cap_usd done from to spend_usd"},
	{name: "CompareSide", value: compare.From,
		keys:   "model score score_low score_high cost_per_call_usd p50_latency_ms",
		always: "model score score_low score_high cost_per_call_usd p50_latency_ms"},

	// adapters:
	{name: "Dialect", value: dialect, keys: "thinking stream_usage cost_field image_options image_api image_inputs speed upstream", always: ""},
	{name: "UnitRule", value: unitRule, keys: "when per_unit", always: "when per_unit"},
	{name: "Mapping", value: mapping, keys: "method path request response usage error refuse", always: "path request response"},
	{name: "Sample", value: sample, keys: "type request status headers response", always: "type request response"},
	{name: "MediaInput",
		value: MediaInput{URL: "https://example.com/a.wav", Data: []byte("RIFF"), MIME: "audio/wav", Name: "a.wav",
			Fetch: func(context.Context, string) ([]byte, string, error) { return nil, "", nil }},
		keys:   "url data mime name",
		always: ""},
	{name: "VerdictRow",
		value: VerdictRow{CallID: "c1", Project: "p", Operation: "o", Vendor: "v1", VendorModel: "vm1", ItemID: "i1", QuestionID: "q1",
			Kind: "score", ValueText: "high", ValueNum: f(0.8), Probability: f(0.7), Confidence: f(0.9), Abstained: true, Source: "vendor",
			CreatedAt: t0, ExpiresAt: t1},
		keys: "call_id project operation vendor vendor_model item_id question_id kind value_text value_num probability confidence " +
			"abstained probability_source created_at expires_at",
		always: "call_id project operation vendor vendor_model item_id question_id kind abstained probability_source created_at expires_at"},
	{name: "CapturedMedia",
		value: CapturedMedia{Role: "input", MIME: "audio/wav", Size: 3, SHA256: "ba78", Host: "example.com"},
		keys:  "role mime size sha256 host", always: "role"},
	{name: "OCRRequest",
		value: OCRRequest{Document: OCRDocument{Type: OCRDocumentURL, DocumentURL: "https://example.com/a.pdf"}, Pages: []int{0, 2},
			IncludeImageBase64: true},
		keys: "document pages include_image_base64", always: "document"},
	{name: "OCRDocument",
		value: OCRDocument{Type: OCRImageURL, DocumentURL: "https://example.com/a.pdf", ImageURL: "https://example.com/a.png", Name: "a"},
		keys:  "type document_url image_url document_name", always: "type"},
	{name: "OCRResponse",
		value: OCRResponse{Model: "ocr-v1", Pages: []OCRPage{{Index: 1, Markdown: "# A"}}, Usage: Usage{Units: 1, UnitKind: UnitPage}},
		keys:  "model pages usage", always: "pages usage"},
	{name: "OCRPage",
		value: OCRPage{Index: 1, Markdown: "# A", Images: json.RawMessage(`[{"id":"img-0"}]`), Dimensions: json.RawMessage(`{"dpi":200}`)},
		keys:  "index markdown images dimensions", always: "index markdown"},
	{name: "ImageRequest",
		value: ImageRequest{Prompt: "a red cube", N: 2, Size: "1024x1024", Quality: "high", ResponseFormat: "b64_json",
			Background: "transparent", OutputFormat: "gif", OutputCompression: new(80), Moderation: "low", Style: "vivid", User: "u-1",
			AspectRatio: "3:2", Resolution: "1k", FrameCount: 9, FrameDurationMs: 200,
			Images: []MediaInput{{URL: "https://example.com/ref.png"}}, Mask: &MediaInput{URL: "data:image/png;base64,aGk="}},
		keys: "prompt n size quality response_format background output_format output_compression moderation style user " +
			"aspect_ratio resolution frame_count frame_duration_ms images mask",
		always: "prompt"},
	{name: "ImageResponse",
		value: ImageResponse{Created: 1700000000, Images: []ImageData{{URL: "https://example.com/i.png"}}, Usage: Usage{Units: 1, UnitKind: UnitImage}},
		keys:  "created images usage", always: "images usage"},
	{name: "ImageData", value: ImageData{URL: "https://example.com/i.png", B64JSON: "aGk=", RevisedPrompt: "r", MIME: "image/png"},
		keys: "url b64_json revised_prompt", always: ""},
	{name: "EvalItem", value: EvalItem{ID: "c1", Text: "t", JSON: raw, Parts: []ContentPart{part}},
		keys: "id text json parts", always: "id"},
	{name: "EvalQuestion",
		value: EvalQuestion{ID: "q1", Kind: EvalChoice, Instructions: "i", Options: []string{"a", "b"}, Levels: []string{"low", "high"}, Criteria: "c"},
		keys:  "id kind instructions options levels criteria", always: "id kind instructions"},
	{name: "EvalRequest",
		value: EvalRequest{Items: []EvalItem{{ID: "c1", Text: "t"}}, Questions: []EvalQuestion{{ID: "q1", Kind: EvalBoolean, Instructions: "i"}},
			Context: "c", AllowAbstain: true, Extra: raw},
		keys: "items questions context allow_abstain extra", always: "items questions"},
	{name: "EvalAnswer",
		value: EvalAnswer{Question: "q1", Kind: EvalScore, Boolean: &yes, Probability: f(0.9), Choice: "a", Probabilities: map[string]float64{"a": 1},
			Confidence: f(0.8), Score: f(1), Level: "high", Abstained: true, Reason: "r"},
		keys:   "question kind boolean probability choice probabilities confidence score level abstained reason",
		always: "question kind"},
	{name: "EvalVerdict", value: EvalVerdict{Item: "c1", Answers: []EvalAnswer{{Question: "q1", Kind: EvalBoolean}}},
		keys: "item answers", always: "item answers"},
	{name: "EvalResponse",
		value: EvalResponse{Verdicts: []EvalVerdict{{Item: "c1", Answers: []EvalAnswer{}}}, Usage: Usage{Units: 600, UnitKind: UnitVendorUnit},
			ProbabilitySource: ProbabilityStated},
		keys: "verdicts usage", always: "verdicts usage"},
	{name: "TranscribeRequest",
		value: TranscribeRequest{Media: MediaInput{URL: "https://example.com/a.wav"}, Language: "en", Prompt: "p", ResponseFormat: TranscribeVerbose,
			TimestampGranularities: []string{"word"}, Diarize: true, Multichannel: true, DetectLanguage: []string{"en"}},
		keys:   "media language prompt response_format timestamp_granularities diarize multichannel detect_language",
		always: "media"},
	{name: "TranscribeResponse",
		value: TranscribeResponse{Text: "hi", Language: "en", Duration: 1.5, Segments: []TranscribeSegment{{Text: "hi"}},
			Words: []TranscribeWord{{Word: "hi"}}, Channels: []TranscribeChannel{{Text: "hi"}}, Usage: usage},
		keys:   "text language duration segments words channels usage",
		always: "text usage"},
	{name: "TranscribeSegment", value: TranscribeSegment{ID: 1, Start: 0.5, End: 1.5, Text: "hi", Speaker: "s0", Channel: new(int)},
		keys: "id start end text speaker channel", always: "id start end text"},
	{name: "TranscribeChannel", value: TranscribeChannel{Channel: 1, Text: "hi", Language: "en", Words: []TranscribeWord{{Word: "hi"}}},
		keys: "channel text language words", always: "channel text"},
	{name: "TranscribeWord", value: TranscribeWord{Word: "hi", Start: 0.5, End: 1, Speaker: "s0"},
		keys: "word start end speaker", always: "word start end"},
	{name: "SpeakRequest",
		value: SpeakRequest{Input: "hi", Voice: "alto", ResponseFormat: "wav", Speed: 1.25, Instructions: "calm",
			VoiceSettings: &VoiceSettings{Speed: f(0.9)}, MaxBytes: 1 << 20},
		keys: "input voice response_format speed instructions voice_settings", always: "input"},
	{name: "VoiceSettings", value: VoiceSettings{Stability: f(0.5), SimilarityBoost: f(0.75), Style: f(0), UseSpeakerBoost: &yes, Speed: f(1.1)},
		keys: "stability similarity_boost style use_speaker_boost speed", always: ""},
	{name: "SpeakResponse", value: SpeakResponse{Audio: []byte("ID3"), ContentType: "audio/mpeg", Usage: usage},
		keys: "audio content_type usage", always: "audio usage"},

	// prompts
	{name: "PromptSpec",
		value: PromptSpec{Type: "chat", Text: "t", Messages: []PromptMessage{pmsg}, Variables: []PromptVariable{pvar},
			Examples: []PromptExample{{Name: "e", Variables: map[string]string{"name": "Bo"}}}, Description: "d", Tags: []string{"x"}, Config: raw},
		keys:   "type text messages variables examples description tags config",
		always: "type"},
	{name: "PromptMessage", value: pmsg, keys: "role content placeholder", always: ""},
	{name: "PromptVariable", value: pvar, keys: "name required default description", always: "name"},
	{name: "PromptExample", value: PromptExample{Name: "e", Variables: map[string]string{"name": "Bo"}}, keys: "name variables", always: "name variables"},
	{name: "PromptLabelsSpec", value: PromptLabelsSpec{Labels: map[string]int64{"production": 3}}, keys: "labels", always: "labels"},
	{name: "PromptSettings",
		value:  PromptSettings{ProtectedLabels: []string{"production"}, Locked: []string{"billing/"}},
		keys:   "protected_labels locked",
		always: ""},
	{name: "ResolvedPrompt", value: resolved,
		keys:   "name version label type text messages variables includes hash",
		always: "name version type variables hash"},
	{name: "PromptVersionRef", value: pref, keys: "name version", always: "name version"},
	{name: "CheckResult", value: CheckResult{Name: "variables", OK: true, Message: "m", Advisory: true}, keys: "name ok message advisory", always: "name ok"},
	{name: "PromptVersionStats",
		value: PromptVersionStats{Version: 3, Calls: 10, Refused: 1, Errors: 2, CostUSD: 0.5, P50MS: 300, P95MS: 900,
			MeanInputTokens: 120.5, MeanOutputTokens: 40.25},
		keys:   "version calls refused errors cost_usd p50_ms p95_ms mean_input_tokens mean_output_tokens",
		always: "version calls refused errors cost_usd p50_ms p95_ms mean_input_tokens mean_output_tokens"},
	{name: "ArchivedPrompt",
		value: ArchivedPrompt{Tenant: "acme", Name: "support/a", Spec: PromptSpec{Type: "text", Text: "t"}, Source: "git", OriginAt: t0,
			OriginBy: "ana", Meta: raw, ExternalID: "x1"},
		keys:   "tenant name spec source origin_at origin_by meta external_id",
		always: "name spec origin_at external_id"},
	{name: "PromptArchiveResult", value: PromptArchiveResult{Inserted: 3, Skipped: 1, OutOfOrder: 1, DryRun: true},
		keys:   "inserted skipped out_of_order dry_run",
		always: "inserted skipped out_of_order dry_run"},
	{name: "ArchivedPromptSummary",
		value: ArchivedPromptSummary{Tenant: "acme", Name: "support/a", Versions: 2, OldestAt: t0, NewestAt: t0.Add(time.Hour), Source: "git",
			ReadOnly: true},
		keys:   "tenant name versions oldest_at newest_at source read_only",
		always: "tenant name versions oldest_at newest_at source read_only"},
	{name: "PromptArchiveCount", value: PromptArchiveCount{Prompts: 3, Tenants: 2}, keys: "prompts tenants", always: "prompts tenants"},
	{name: "ArchivedPromptVersion",
		value: ArchivedPromptVersion{Version: 1, Spec: raw, Source: "git", OriginAt: t0, OriginBy: "ana", Meta: raw, ExternalID: "x1",
			ImportedAt: t0, ImportedBy: "importer"},
		keys:   "version spec source origin_at origin_by meta external_id imported_at imported_by",
		always: "version spec source origin_at origin_by meta external_id imported_at imported_by"},

	// tenancy: privacy routing, picks and tenant keys.
	{name: "PrivacyNeed", value: need, keys: "zdr no_training regions", always: ""},
	{name: "VendorPrivacy", value: vpriv, keys: "zdr no_training regions evidence request", always: ""},
	{name: "SendExtra", value: sendExtra, keys: "headers body", always: ""},
	{name: "PickPolicy", value: picks, keys: "models", always: "models"},
	{name: "PickModel", value: PickModel{Model: "m2", OwnKey: true}, keys: "model own_key", always: "model"},
	{name: "TenantKey",
		value: TenantKey{ID: "tk_01jd0000000000000000000000", Project: "p", Tenant: "acme", Vendor: "v1", Hint: "wxyz", Privacy: &vpriv,
			Verified: "ok", Mode: KeyModeExclusive, CreatedAt: t0, CreatedBy: "ci", RevokedAt: &t1, Sealed: []byte("sealed")},
		keys:   "id project tenant vendor hint privacy verified mode created_at created_by revoked_at",
		always: "id project tenant vendor hint verified mode created_at created_by"},
	{name: "TenantDeletion",
		value: TenantDeletion{Calls: 1, KeptCalls: 19, Captures: 2, CallPrefixes: 3, CallVerdicts: 4, Scores: 5, LabelItems: 6, Outcomes: 7,
			EvalRuns: 8, EvalResults: 9, Traces: 10, Spans: 11, Comments: 12, Media: 13, PromptVersions: 14, ABArchive: 15, TenantKeys: 16,
			Picks: 17, CacheEntries: 18, BatchRows: 20},
		keys: "calls kept_calls captures call_prefixes call_verdicts scores label_items outcomes eval_runs eval_results traces spans " +
			"comments media prompt_versions ab_archive tenant_keys picks cache_entries batch_rows",
		always: "calls kept_calls captures call_prefixes call_verdicts scores label_items outcomes eval_runs eval_results traces spans " +
			"comments media prompt_versions ab_archive tenant_keys picks cache_entries batch_rows"},
	{name: "TenantDeleteResult",
		value: TenantDeleteResult{Tenant: "acme", Keep: TenantKeepUsage, DryRun: true, Counts: TenantDeletion{Calls: 1}, ChangeID: 7,
			Complete: new(false), Remaining: &TenantRemaining{Calls: 1}, ForgottenKeys: []string{"tk_1"}},
		keys:   "tenant keep dry_run counts change_id complete remaining",
		always: "tenant dry_run counts"},
	{name: "TenantRemaining",
		value:  TenantRemaining{Calls: 1, Spans: 6, EvalRuns: 2, TenantKeys: 3, Picks: 4, CacheEntries: 5, BatchRows: 7},
		keys:   "calls spans eval_runs tenant_keys picks cache_entries batch_rows",
		always: "calls spans eval_runs tenant_keys picks cache_entries batch_rows"},
	{name: "SessionScoreDeletion",
		value:  SessionScoreDeletion{Scores: 2, EvalResults: 1, LabelItems: 1},
		keys:   "scores eval_results label_items",
		always: "scores eval_results label_items"},
	{name: "SessionScoreDeleteResult",
		value:  SessionScoreDeleteResult{Tenant: "acme", Session: "chat-1", DryRun: true, Counts: SessionScoreDeletion{Scores: 2}, ChangeID: 7},
		keys:   "tenant session dry_run counts change_id",
		always: "tenant session dry_run counts"},
	{name: "KeyHealth", value: KeyHealth{LastOKAt: &t0, LastErrorAt: &t1, LastErrorKind: ErrAuth, Calls30d: 4},
		keys: "last_ok_at last_error_at last_error_kind calls_30d", always: "calls_30d"},
	{name: "Pick",
		value:  Pick{Project: "p", Operation: "o", Group: "g", Tenant: "acme", Entity: "e", Model: "m2", SetAt: t0, SetBy: "ci"},
		keys:   "project operation group tenant entity model set_at set_by",
		always: "project model set_at set_by"},
	{name: "RouteDrop", value: drop, keys: "vendor credential reason", always: "vendor reason"},
	{name: "PrivacyRequirement", value: PrivacyRequirement{Scope: "operation op1", Need: "zdr", MetBy: []string{"v1"}},
		keys: "scope need met_by", always: "scope need met_by"},
	{name: "PrivacyUnmetPair", value: PrivacyUnmetPair{Override: "o1", Operation: "op1", Need: "zdr", Reasons: []string{"v1 (zdr: not declared)"}, Model: "m1"},
		keys: "override operation need reasons", always: "override operation need reasons"},
	{name: "PrivacyReport", value: PrivacyReport{Requirements: []PrivacyRequirement{}, Unmet: []PrivacyUnmetPair{}, Skipped: []string{}},
		keys: "requirements unmet skipped", always: "requirements unmet skipped"},

	// batch: the batch workstream's types (batch*.go).
	{name: "VendorBatch", value: vbatch,
		keys:   "api max_rows max_bytes max_active queued_tokens window_hours expected_minutes cancel_minutes upload_path file_purpose file_name_field",
		always: ""},
	{name: "FlexPolicy", value: flex, keys: "min_deadline_ms", always: "min_deadline_ms"},
	{name: "BatchSettings", value: batchSettings, keys: "notify results_days max_stored_bytes max_running_jobs", always: ""},
	{name: "BatchJobSpec", value: jobSpec,
		keys:   "operation within deadline lanes escalate max_cost_usd confidence open min_chunk_rows max_wait_s max_concurrency",
		always: "operation"},
	{name: "RowCounts", value: rowCounts, keys: "total queued running succeeded failed canceled", always: "total queued running succeeded failed canceled"},
	{name: "LaneTotals", value: laneTotals, keys: "rows attempts cost_usd sync_equivalent_usd savings_usd superseded_usd unpriced_lane",
		always: "rows attempts cost_usd sync_equivalent_usd savings_usd superseded_usd"},
	{name: "BatchTotals",
		value:  BatchTotals{CostUSD: 1.5, SyncEquivalentUSD: 3, SupersededUSD: 0.1, ByLane: map[string]LaneTotals{LaneBatch: laneTotals}},
		keys:   "cost_usd sync_equivalent_usd superseded_usd by_lane",
		always: "cost_usd sync_equivalent_usd superseded_usd by_lane"},
	{name: "BatchJob", value: batchJob,
		keys: "id project operation state source spec open sensitive created_by created_by_kind deadline_at counts bytes by_lane cost_usd " +
			"sync_equivalent_usd savings_usd superseded_usd cancel_reason created_at started_at ended_at results_expire_at",
		always: "id project operation state source spec open sensitive created_by created_by_kind counts bytes by_lane cost_usd " +
			"sync_equivalent_usd savings_usd superseded_usd created_at"},
	{name: "BatchRowIn", value: rowIn, keys: "custom_id tenant entity unit privacy request embed", always: "custom_id"},
	{name: "BatchRowError", value: rowErr, keys: "kind message", always: "kind message"},
	{name: "BatchRowResult", value: rowResult,
		keys:   "custom_id state lane response embedding error cost_usd text_deleted attempts",
		always: "custom_id state cost_usd attempts"},
	{name: "BatchAttempt", value: attempt,
		keys: "attempt lane vendor vendor_model tier status error_kind http_status latency_ms usage cost_usd cost_source fell_back " +
			"schema_mode payer tenant_key_id",
		always: "attempt lane vendor vendor_model tier status latency_ms usage cost_usd cost_source fell_back"},
	{name: "TargetKey", value: targetKey, keys: "vendor vendor_model lane", always: "vendor vendor_model lane"},
	{name: "BatchChunk", value: chunk,
		keys: "id job_id project lane model vendor vendor_model tier state vendor_batch_id vendor_files rows counts est_usd created_at " +
			"submitted_at cancel_requested_at ended_at next_poll_at poll_lease_until poll_every_s error",
		always: "id job_id project lane model vendor vendor_model tier state rows counts est_usd created_at poll_every_s"},
	{name: "BatchEvent", value: batchEvent, keys: "id job_id at kind chunk_id rows detail node", always: "id job_id at kind"},
	{name: "BatchExplain",
		value: BatchExplain{Job: batchJob, Chunks: []BatchChunk{chunk}, Events: []BatchEvent{batchEvent}, Plans: []BatchEvent{batchEvent},
			Escalations: []BatchEvent{batchEvent}, CallID: "c1", Row: &rowResult, Calls: []CallRow{{ID: "c1", CallID: "c1"}}},
		keys:   "job chunks events plans escalations call_id row calls",
		always: "job chunks events plans escalations"},
	{name: "TargetStats", value: targetStats,
		keys: "source samples turnaround_s turnaround_p50_s turnaround_p95_s cancel_s row_fail_rate latency_p50_ms latency_p95_ms flex_busy_rate",
		always: "source samples turnaround_s turnaround_p50_s turnaround_p95_s cancel_s row_fail_rate latency_p50_ms latency_p95_ms " +
			"flex_busy_rate"},
	{name: "TargetView",
		value:  TargetView{Target: targetKey, Model: "m1", Tier: 1, Stats: targetStats, InFlight: 2, MaxActive: 20},
		keys:   "target model tier stats in_flight max_active",
		always: "target model tier stats in_flight max_active"},
	{name: "Assignment", value: assignment,
		keys:   "target model tier rows bytes est_usd est_finish at_risk",
		always: "target model tier rows bytes est_usd est_finish"},
	{name: "PlanTotal", value: planTotal,
		keys:   "target rows at_risk est_usd est_finish stats_source",
		always: "target rows at_risk est_usd est_finish stats_source"},
	{name: "PlanNote", value: planNote, keys: "code target rows detail", always: "code"},
	{name: "BatchPlan",
		value: BatchPlan{Assignments: []Assignment{assignment}, Targets: []PlanTotal{planTotal}, Rows: 10, AtRisk: 1, EstUSD: 0.5,
			SyncEquivalentUSD: 1, EstFinish: &t1, StatsSource: "mixed", Notes: []PlanNote{planNote}},
		keys:   "assignments targets rows at_risk est_usd sync_equivalent_usd est_finish stats_source notes",
		always: "assignments targets rows at_risk est_usd sync_equivalent_usd stats_source"},
	{name: "BatchJobCreate", value: BatchJobCreate{Spec: jobSpec, Rows: []BatchRowIn{rowIn}}, keys: "spec rows", always: "spec"},
	{name: "BatchRowsIn", value: BatchRowsIn{Rows: []BatchRowIn{rowIn}}, keys: "rows", always: "rows"},
	{name: "BatchRowsAdded", value: BatchRowsAdded{Added: 3, Skipped: 1}, keys: "added skipped", always: "added skipped"},
	{name: "BatchCancel", value: BatchCancel{Reason: "no longer needed"}, keys: "reason", always: ""},
	{name: "BatchJobPage", value: BatchJobPage{Jobs: []BatchJob{batchJob}, NextCursor: "c2"}, keys: "jobs next_cursor", always: "jobs"},
	{name: "BatchResultPage", value: BatchResultPage{Results: []BatchRowResult{rowResult}, NextCursor: "c2"},
		keys: "results next_cursor", always: "results"},
	{name: "BatchFile",
		value:  BatchFile{ID: "file-1", Object: "file", Bytes: 2048, CreatedAt: 1767323045, ExpiresAt: &unix1, Filename: "rows.jsonl", Purpose: "batch"},
		keys:   "id object bytes created_at expires_at filename purpose",
		always: "id object bytes created_at filename purpose"},
	{name: "OpenAIBatchCreate",
		value: OpenAIBatchCreate{InputFileID: "file-1", Endpoint: "/v1/chat/completions", CompletionWindow: "24h",
			Metadata: map[string]string{"bobr_operation": "support.reply"}},
		keys:   "input_file_id endpoint completion_window metadata",
		always: "input_file_id endpoint completion_window"},
	{name: "OpenAIRequestCounts", value: oaCounts, keys: "total completed failed", always: "total completed failed"},
	{name: "OpenAIBatchBobr", value: oaBobr, keys: "job_id by_lane cost_usd savings_usd superseded_usd",
		always: "job_id by_lane cost_usd savings_usd superseded_usd"},
	{name: "OpenAIBatch", value: oaBatch,
		keys: "id object endpoint input_file_id completion_window status output_file_id error_file_id created_at in_progress_at expires_at " +
			"finalizing_at completed_at failed_at expired_at cancelling_at cancelled_at request_counts metadata bobr",
		always: "id object endpoint input_file_id completion_window status output_file_id error_file_id created_at in_progress_at expires_at " +
			"finalizing_at completed_at failed_at expired_at cancelling_at cancelled_at request_counts metadata bobr"},
	{name: "OpenAIBatchList",
		value:  OpenAIBatchList{Object: "list", Data: []OpenAIBatch{oaBatch}, FirstID: &fileID, LastID: &fileID, HasMore: true},
		keys:   "object data first_id last_id has_more",
		always: "object data first_id last_id has_more"},

	// where used: a field of a live object that names another object (reference.go).
	{name: "Reference",
		value: Reference{ID: "group/support#/settings/model", Kind: KindGroup, Name: "support", Path: "/settings/model", Field: "model",
			Role: "model", Follows: []string{"operation/support.classify"}},
		keys:   "id kind name path field role follows",
		always: "id kind name path field role"},
}

// Values of the batch workstream's types the contract cases share.
var (
	vbatch = VendorBatch{API: "openai", MaxRows: 50000, MaxBytes: 200 << 20, MaxActive: 10, QueuedTokens: 1000000, WindowHours: 24,
		ExpectedMinutes: 60, CancelMinutes: 5, UploadPath: "/files/upload", FilePurpose: "batch-api", FileNameField: "file_name"}
	flex          = FlexPolicy{MinDeadlineMS: 300000}
	batchSettings = BatchSettings{Notify: []string{"ops"}, ResultsDays: 3, MaxStoredBytes: 1 << 30, MaxRunningJobs: 50}
	jobSpec       = BatchJobSpec{Operation: "support.reply", Within: "2h", Deadline: &t1, Lanes: []string{LaneBatch, LaneSync},
		Escalate: EscalateAuto, MaxCostUSD: 5, Confidence: 0.9, Open: true, MinChunkRows: 500, MaxWaitS: 60, MaxConcurrency: 4}
	rowCounts  = RowCounts{Total: 6, Queued: 1, Running: 1, Succeeded: 2, Failed: 1, Canceled: 1}
	laneTotals = LaneTotals{Rows: 2, Attempts: 3, CostUSD: 0.5, SyncEquivalentUSD: 1, SavingsUSD: 0.5, SupersededUSD: 0.1, UnpricedLane: true}
	batchJob   = BatchJob{ID: "0190a5b2-0000-7000-8000-000000000001", Project: "p", Operation: "support.reply", State: JobRunning,
		Source: JobSourceNative, Spec: jobSpec, Open: true, Sensitive: true, CreatedBy: "ci", CreatedByKind: "key", DeadlineAt: &t1,
		Counts: rowCounts, Bytes: 4096, ByLane: map[string]LaneTotals{LaneBatch: laneTotals}, CostUSD: 0.5, SyncEquivalentUSD: 1,
		SavingsUSD: 0.5, SupersededUSD: 0.1, CancelReason: "r", CreatedAt: t0, StartedAt: &t0, EndedAt: &t1, ResultsExpireAt: &t1}
	rowIn = BatchRowIn{CustomID: "row-1", Tenant: "acme", Entity: "e1", Unit: "u1", Privacy: &need,
		Request: &Request{Messages: []Message{{Role: RoleUser, Content: []ContentPart{{Type: PartText, Text: "hi"}}}}},
		Embed:   &EmbedRequest{Input: []string{"hi"}}}
	rowErr  = BatchRowError{Kind: ErrExpired, Message: "the vendor batch ended without an answer"}
	attempt = BatchAttempt{Attempt: 1, Lane: LaneBatch, Vendor: "v1", VendorModel: "vm1", Tier: 1, Status: "error", ErrorKind: ErrTimeout,
		HTTPStatus: 504, LatencyMS: 900, Usage: usage, CostUSD: 0.02, CostSource: CostPriceTable, FellBack: true, SchemaMode: "tool",
		Payer: PayerTenant, TenantKeyID: "tk1"}
	rowResult = BatchRowResult{CustomID: "row-1", State: RowSucceeded, Lane: LaneBatch,
		Response:  &Response{ID: "r1", VendorModel: "vm1", FinishReason: "stop", Usage: usage},
		Embedding: &EmbedResponse{Vectors: [][]float32{{0.5}}, Usage: usage}, Error: &rowErr, CostUSD: 0.02, TextDeleted: true,
		Attempts: []BatchAttempt{attempt}}
	targetKey = TargetKey{Vendor: "v1", VendorModel: "vm1-batch", Lane: LaneBatch}
	chunk     = BatchChunk{ID: "0190a5b2-0000-7000-8000-000000000002", JobID: batchJob.ID, Project: "p", Lane: LaneBatch, Model: "m1",
		Vendor: "v1", VendorModel: "vm1", Tier: 1, State: ChunkRunning, VendorBatchID: "batch_1", VendorFiles: []string{"file-in"}, Rows: 6,
		Counts: rowCounts, EstUSD: 0.4, CreatedAt: t0, SubmittedAt: &t0, CancelRequestedAt: &t1, EndedAt: &t1, NextPollAt: &t1,
		PollLeaseUntil: &t1, PollEveryS: 60, Error: "x"}
	batchEvent  = BatchEvent{ID: 7, JobID: batchJob.ID, At: t0, Kind: "submitted", ChunkID: chunk.ID, Rows: 6, Detail: raw, Node: "n1"}
	targetStats = TargetStats{Source: "measured", Samples: 12, TurnaroundS: 3600, TurnaroundP50S: 1800, TurnaroundP95S: 3000, CancelS: 120,
		RowFailRate: 0.01, LatencyP50MS: 900, LatencyP95MS: 2000, FlexBusyRate: 0.1}
	assignment = Assignment{Target: targetKey, Model: "m1", Tier: 1, Rows: []int64{0, 1}, Bytes: 512, EstUSD: 0.1, EstFinish: t1, AtRisk: true}
	planTotal  = PlanTotal{Target: targetKey, Rows: 2, AtRisk: 1, EstUSD: 0.1, EstFinish: t1, StatsSource: "prior"}
	planNote   = PlanNote{Code: "batch_too_slow", Target: &targetKey, Rows: 2, Detail: "d"}
	unix1      = int64(1767323045)
	fileID     = "file-1"
	oaCounts   = OpenAIRequestCounts{Total: 6, Completed: 4, Failed: 1}
	oaBobr     = OpenAIBatchBobr{JobID: batchJob.ID, ByLane: map[string]LaneTotals{LaneBatch: laneTotals}, CostUSD: 0.5, SavingsUSD: 0.5,
		SupersededUSD: 0.1}
	oaBatch = OpenAIBatch{ID: batchJob.ID, Object: "batch", Endpoint: "/v1/chat/completions", InputFileID: "file-1", CompletionWindow: "24h",
		Status: "in_progress", OutputFileID: &fileID, ErrorFileID: &fileID, CreatedAt: unix1, InProgressAt: &unix1, ExpiresAt: &unix1,
		FinalizingAt: &unix1, CompletedAt: &unix1, FailedAt: &unix1, ExpiredAt: &unix1, CancellingAt: &unix1, CancelledAt: &unix1,
		RequestCounts: oaCounts, Metadata: map[string]string{"k": "v"}, Bobr: oaBobr}
)

// Values of the budgets' types the contract cases share.
var (
	budScope = BudgetScope{Vendor: []string{"v1"}, Model: []string{"m1"}, Group: []string{"g"}, Operation: []string{"o"},
		Tenant: []string{"t1"}, Payer: []string{PayerTenant}, Caller: []string{"c1"}}
	budSpec = BudgetSpec{Match: budScope, Exclude: BudgetScope{Vendor: []string{"v2"}}, SplitBy: []BudgetDim{BudgetDimTenant},
		Metric: BudgetTokens, Limit: 300, BucketLimits: map[string]float64{"t-big": 2000}, Window: BudgetTotal, Timezone: "Europe/Paris",
		StartsAt: &t0, AlertAt: []float64{0.5, 0.8}, Notify: []string{"ops"}, Hard: true, Mode: BudgetObserve, Fail: BudgetFailClosed,
		SwitchTo: "m2", Exempt: []BudgetExemption{budExemption}, FormerNames: BudgetFormerNames{"model": {"m0": "m1"}}, Note: "n"}
	budExemption     = BudgetExemption{Models: []string{"m3"}, Until: t1}
	budSwitch        = BudgetSwitch{From: "m1", To: "m2", Budgets: []string{"b1"}}
	budForecast      = BudgetForecast{Bucket: "tenant=t1", Spent: 10, Remaining: 5, RatePerDay: 2.5, Since: t0, RunsOutAt: &t1, RunsOutInWindow: true}
	budBounds        = BudgetBounds{InFlight: 3, OvershootEstimate: 0.2, EarlyRefusalMax: 1.5}
	budBucket        = BudgetBucket{Bucket: "tenant=t1", Spent: 10, Limit: 15, Used: 0.667, Remaining: 5, State: BudgetLevelAlert, Forecast: &budForecast}
	budCrossing      = BudgetCrossing{Fraction: 0.8, At: t0}
	budDay           = BudgetBurnDay{Day: "2026-11-01", Spent: 12.5}
	budPreviewBucket = BudgetPreviewBucket{Bucket: "tenant=t1", Spent: 20, Limit: 15, Crossed: []BudgetCrossing{budCrossing},
		Days: []BudgetBurnDay{budDay}, ExhaustedAt: &t1, CallsAfterLimit: 4}
	budWindow   = BudgetPreviewWindow{Start: t0, End: &t1, Buckets: []BudgetPreviewBucket{budPreviewBucket}}
	budCheckRow = BudgetCheckRow{Budget: "b1", Bucket: "tenant=t1", Metric: BudgetUSD, Spent: 10, Limit: 15, Remaining: 5, Hard: true,
		Mode: BudgetEnforce, WouldAdmit: true, ResetsAt: &t1}
	budPool   = PoolSpec{Initial: 4, Min: 1, QueueMS: 2000}
	budHold   = VendorHold{Project: "p", Vendor: "v1", KeyID: "k1", Reason: "billing", HeldUntil: t1, SetAt: t0}
	capMember = CapacityMember{Model: "m1", Vendor: "v1", VendorModel: "vm1", Concurrency: 4.5, Ceiling: 8, InFlight: 2, RPM: 60, TPM: 100000,
		LimitsSource: "vendor_header", LastRateLimitAt: &t1, ShareLastHour: 0.5, RateLimitsLastHour: 1, SavedAt: &t0}
)

// Values of the tenancy types the contract cases share.
var (
	need      = PrivacyNeed{ZDR: true, NoTraining: true, Regions: []string{"eu"}}
	vpriv     = VendorPrivacy{ZDR: PrivacyAccount, NoTraining: PrivacyRequest, Regions: []string{"eu"}, Evidence: "the vendor contract", Request: &sendExtra}
	sendExtra = SendExtra{Headers: map[string]string{"x-zdr": "1"}, Body: map[string]json.RawMessage{"store": raw}}
	picks     = PickPolicy{Models: []PickModel{{Model: "m2", OwnKey: true}}}
	drop      = RouteDrop{Vendor: "v1", Credential: "tk_1", Reason: "no zero data retention"}
)

// Values of the catalog's types the contract cases share.
var (
	catModel = CatalogModel{ID: "acme/swift-3", Lab: "acme", Name: "swift-3", Family: "acme/swift", ReleaseDate: "2026-11-20",
		KnowledgeCutoff: "2026-06", Status: "ga", OpenWeights: true, InputModalities: []string{"text"}, OutputModalities: []string{"text"},
		ContextWindow: 128000, MaxInput: 120000, MaxOutput: 8192, Facts: raw, Source: "file", FirstSeenRun: 1, LastSeenRun: 2, UpdatedRun: 2}
	offer = Offer{Provider: "demo-a", ProviderModel: "swift-3", ModelID: "acme/swift-3", LinkedBy: "file", Price: price,
		ContextWindow: 128000, MaxOutput: 8192, Capabilities: model.Capabilities, Quantization: "fp8", Status: "ga",
		DeprecatedAt: "2026-12-01", RetiresAt: "2027-01-01", Successor: "acme/swift-4", SourceURL: "https://example.com/acme/catalog",
		FetchedAt: t0, FirstSeenRun: 1, LastSeenRun: 2}
	catRun = CatalogRun{ID: 41, Source: "demo", Project: "p", StartedAt: t0, FinishedAt: t1, Status: "ok", PayloadSHA256: "ab",
		Counts: map[string]int{"models": 2}, Error: "x"}
	catChange = CatalogChange{RunID: 41, Subject: "offer:demo-a/swift-3", Field: "price.input", Before: json.RawMessage(`3`), After: json.RawMessage(`2.4`)}
	review    = ReviewItem{ID: 1, Project: "p", Kind: "unmatched", Subject: "vendor:v1/swift-x", Details: raw, Status: "accepted",
		OpenedAt: t0, ResolvedAt: t1, ResolvedBy: "ana@example.com", Reason: "r", Sentence: "s", Routed: new(true)}
	estimate = Estimate{From: "swift-2", To: "swift-3", DeltaMonthlyUSD: f(12.5), DeltaPercent: f(25), OldMonthlyUSD: 50, NewMonthlyUSD: 62.5,
		Calls: 20, Days: 1, Operations: 1, TenantCalls: 3, Basis: "20 calls over 1 day on 1 operation", Unknown: "u", Notes: []string{"n"}}
	compare = CompareResult{ID: "run-1", Operation: "support.reply", Cases: 10, CapUSD: 5, Done: true, Error: "e",
		From:     CompareSide{Model: "swift-2", Score: 0.8, ScoreLow: 0.7, ScoreHigh: 0.9, CostPerCallUSD: 0.01, P50LatencyMS: 900},
		To:       CompareSide{Model: "swift-3", Score: 0.85, ScoreLow: 0.75, ScoreHigh: 0.95, CostPerCallUSD: 0.012, P50LatencyMS: 800},
		SpendUSD: 0.3, Gate: "pass"}
	delivery  = NoticeDelivery{State: "failed", Attempts: 3, LastError: "x", SentAt: t1}
	since     = VendorSince{Vendor: "v1", Since: t0}
	priceLine = PriceLine{Vendor: "v1", Old: price, New: price, Unknown: true}

	vcat          = VendorCatalog{Provider: "demo-a", List: "off", Prices: "manual", Templates: []IDTemplate{tmpl}, Map: map[string]string{"Swift-2": "acme/swift-2"}}
	tmpl          = IDTemplate{Labs: []string{"acme"}, Template: "acme-{model}"}
	catSettings   = CatalogSettings{Probe: &yes, Notify: []string{"ops"}, EvalMonthlyCapUSD: 250, Upstream: upstreamRules}
	upstreamRules = UpstreamRules{PriceChange: UpstreamAuto, NewVersion: UpstreamAsk, NewModel: UpstreamIgnore, LimitsChange: UpstreamAsk}
)

func TestJSONContract(t *testing.T) {
	for _, tc := range contractCases {
		t.Run(tc.name, func(t *testing.T) {
			typ := reflect.TypeOf(tc.value)
			if typ.Name() != tc.name {
				t.Fatalf("case %s holds a %s", tc.name, typ.Name())
			}
			v := reflect.ValueOf(tc.value)
			for i := 0; i < typ.NumField(); i++ {
				if v.Field(i).IsZero() {
					t.Errorf("field %s is not set in the test value; set every field", typ.Field(i).Name)
				}
			}

			data, err := json.Marshal(tc.value)
			if err != nil {
				t.Fatal(err)
			}
			assertKeys(t, "filled", data, tc.keys)

			back := reflect.New(typ)
			if err := json.Unmarshal(data, back.Interface()); err != nil {
				t.Fatal(err)
			}
			want := reflect.New(typ).Elem()
			want.Set(v)
			for i := 0; i < typ.NumField(); i++ {
				if typ.Field(i).Tag.Get("json") == "-" { // internal: never written, so never read back
					want.Field(i).SetZero()
				}
			}
			if !reflect.DeepEqual(back.Elem().Interface(), want.Interface()) {
				t.Errorf("round trip changed the value:\n got  %+v\n want %+v", back.Elem().Interface(), want.Interface())
			}

			zero, err := json.Marshal(reflect.Zero(typ).Interface())
			if err != nil {
				t.Fatal(err)
			}
			assertKeys(t, "zero", zero, tc.always)
		})
	}
}

// TestJSONContractArmSentDraft: a draft prompt's version reaches the JSON as 0, which the experiment page reads as a
// draft, while a group that sent no prompt has no prompt_version at all: a call row holds 0 for both.
func TestJSONContractArmSentDraft(t *testing.T) {
	draft := int64(0)
	data, err := json.Marshal([]ArmSent{{Model: "small-1", Prompt: "support/reply-system", PromptVersion: &draft, Calls: 3},
		{Model: "small-1", Calls: 2}})
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"model":"small-1","prompt":"support/reply-system","prompt_version":0,"calls":3},{"model":"small-1","calls":2}]`
	if string(data) != want {
		t.Errorf("sent groups marshal to\n %s\nwant\n %s", data, want)
	}
}

// TestJSONContractCoversEveryTaggedType reads the package source and fails when
// a struct with JSON tags has no contract case.
func TestJSONContractCoversEveryTaggedType(t *testing.T) {
	covered := map[string]bool{}
	for _, tc := range contractCases {
		covered[tc.name] = true
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var tagged []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			spec, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			st, ok := spec.Type.(*ast.StructType)
			if !ok {
				return true
			}
			for _, field := range st.Fields.List {
				if field.Tag != nil && strings.Contains(field.Tag.Value, `json:"`) {
					tagged = append(tagged, spec.Name.Name)
					break
				}
			}
			return true
		})
	}
	if len(tagged) < len(contractCases) {
		t.Fatalf("found %d tagged structs, fewer than the %d contract cases", len(tagged), len(contractCases))
	}
	for _, name := range tagged {
		if !covered[name] {
			t.Errorf("no contract case for %s", name)
		}
	}
}

// TestSpecsHaveNoEmptyBlocks checks that a spec with its struct-typed fields
// unset marshals with no empty {} block inside, so stored specs and exports
// carry none: the zero spec of each kind, and a small valid spec of each kind
// after the DecodeSpec round trip the store makes.
func TestSpecsHaveNoEmptyBlocks(t *testing.T) {
	zero := map[Kind]any{
		KindVendor: VendorSpec{}, KindModel: ModelSpec{}, KindGroup: GroupSpec{},
		KindOperation: OperationSpec{}, KindOverride: OverrideSpec{}, KindSettings: SettingsSpec{},
		KindExperiment: ExperimentSpec{},

		// catalog: family, catalog_source
		KindFamily: FamilySpec{}, KindCatalogSource: CatalogSourceSpec{},

		// prompts: prompt, prompt_labels
		KindPrompt: PromptSpec{}, KindPromptLabels: PromptLabelsSpec{},

		// evals: rubric, judge, suite
		KindRubric: RubricSpec{}, KindJudge: JudgeSpec{}, KindSuite: SuiteSpec{},

		// budgets: budget
		KindBudget: BudgetSpec{},

		// observability: alert
		KindAlert: AlertSpec{},

		// rate limits: rate_limit
		KindRateLimit: RateLimitSpec{},
	}
	small := map[Kind]string{
		KindVendor:    `{"adapter":"openai","base_url":"https://api.example.com/v1"}`,
		KindModel:     `{"types":["chat"],"capabilities":{},"price":{},"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","limits":{}}]}]}`,
		KindGroup:     `{"settings":{}}`,
		KindOperation: `{"group":"g1","type":"chat","settings":{},"variants":[{"name":"a","weight":1,"settings":{}}]}`,
		KindOverride:  `{"tenant":"t1","group":"g1","settings":{"max_tokens":5}}`,
		KindSettings:  `{"defaults":{},"capture_days":7}`,

		KindExperiment: `{"operation":"op1","primary":{"metric":"cost_per_call"},"guardrails":[{"metric":"error_rate","max_worse":0.02}]}`,

		// catalog: family, catalog_source
		KindFamily:        `{"catalog_family":"acme/swift","current":"m1"}`,
		KindCatalogSource: `{"kind":"file","location":"demo.yaml"}`,

		// prompts: prompt, prompt_labels
		KindPrompt:       `{"type":"text","text":"Hi {{name}}"}`,
		KindPromptLabels: `{"labels":{"production":1}}`,

		// evals: rubric, judge, suite
		KindRubric: `{"criteria":[{"name":"c1","question":"q","choices":[{"key":"yes","score":1},{"key":"no","score":0}],"ordinal":false}],"calibration":{}}`,
		KindJudge:  `{"rubric":"r1","kind":"classify","model":"m1"}`,
		KindSuite:  `{"operation":"o1","dataset":"d1","scorers":[{"name":"s1","type":"regex","pattern":"x"}],"gate":{}}`,

		// budgets: budget
		KindBudget: `{"match":{"group":["g1"]},"exclude":{},"limit":1}`,

		// observability: alert
		KindAlert: `{"measure":"calls","window":"5m","condition":{"op":">","value":0}}`,

		// rate limits: rate_limit
		KindRateLimit: `{"match":{"group":["g1"]},"exclude":{},"rpm":60}`,
	}
	for _, kind := range AllKinds {
		z, ok := zero[kind]
		if !ok {
			t.Fatalf("no zero spec for kind %s", kind)
		}
		data, err := json.Marshal(z)
		if err != nil {
			t.Fatal(err)
		}
		assertNoEmptyBlock(t, string(kind)+" zero", data)

		spec, err := DecodeSpec(kind, json.RawMessage(small[kind]))
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if data, err = json.Marshal(spec); err != nil {
			t.Fatal(err)
		}
		assertNoEmptyBlock(t, string(kind)+" small", data)
	}
}

// assertNoEmptyBlock fails when any object below the top level of data is empty.
func assertNoEmptyBlock(t *testing.T, label string, data []byte) {
	t.Helper()
	var top map[string]any
	if err := json.Unmarshal(data, &top); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch v := v.(type) {
		case map[string]any:
			if len(v) == 0 {
				t.Errorf("%s: empty {} at %s in %s", label, path, data)
			}
			for k, e := range v {
				walk(path+"."+k, e)
			}
		case []any:
			for i, e := range v {
				walk(fmt.Sprintf("%s[%d]", path, i), e)
			}
		}
	}
	for k, v := range top {
		walk(k, v)
	}
}

func assertKeys(t *testing.T, label string, data []byte, want string) {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	got := make([]string, 0, len(m))
	for k := range m {
		got = append(got, k)
	}
	wantKeys := strings.Fields(want)
	slices.Sort(got)
	slices.Sort(wantKeys)
	if !slices.Equal(got, wantKeys) {
		t.Errorf("%s JSON keys:\n got  %v\n want %v", label, got, wantKeys)
	}
}
