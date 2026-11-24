// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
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
	t0          = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	t1          = time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	f           = func(v float64) *float64 { return &v }
	yes         = true
	id42        = int64(42)
	raw         = json.RawMessage(`{"a":1}`)
	price       = Price{Input: 1, CacheRead: 0.1, CacheWrite: 1.25, CacheWriteLong: 2, Reasoning: 4, Output: 4, PerUnit: 0.5, UnitKind: "second", SourceURL: "https://example.com/p", AsOf: "2026-11-01", Source: "catalog"}
	usage       = Usage{InputTokens: 1, CacheReadTokens: 2, CacheWriteTokens: 3, CacheWriteLongTokens: 7, ReasoningTokens: 4, OutputTokens: 5, Units: 6, UnitKind: "second", VendorCostUSD: f(0.01), Raw: raw}
	part        = ContentPart{Type: PartText, Text: "hi", ImageURL: "https://example.com/a.png", ToolCallID: "tc1", Signature: "sig", Cache: &CacheHint{TTLSeconds: 300}, Raw: raw}
	call        = ToolCall{ID: "tc1", Name: "lookup", Arguments: raw}
	delta       = ToolCallDelta{Index: 1, ID: "tc1", Name: "lookup", Arguments: `{"lo`}
	endpoint    = VendorEndpoint{Adapter: "openai", BaseURL: "https://example.com/v1", KeyHeader: "api-key", MaxTokensField: "max_completion_tokens"}
	sett        = Settings{Model: "m1", Vendors: []string{"v1"}, Thinking: ThinkingLow, MaxTokens: 100, Temperature: f(0.5), Prompt: &PromptRef{Name: "p", Label: "prod"}, Cache: &CachePolicy{Response: true, TTLSeconds: 60}, Capture: &yes}
	rv          = RouteVendor{Vendor: "v1", VendorModel: "vm1", Weight: 2, Limits: Limits{Concurrency: 1, RPM: 2, TPM: 3}, On: map[ErrorKind]Action{ErrTimeout: ActionRetry}, ServiceTier: "flex", Lane: LaneBatch, Price: &price, Capabilities: &Capabilities{ThinkingLevels: []ThinkingLevel{ThinkingHigh}}, TimeoutMS: 30000}
	model       = ModelSpec{Family: "fam", Catalog: "lab/m1", Types: []OperationType{TypeChat}, Capabilities: Capabilities{ThinkingLevels: []ThinkingLevel{ThinkingLow}, Tools: true, JSONSchema: true, Streaming: true, PromptCache: true, MaxOutputTokens: 8192, ContextWindow: 128000}, Price: price, Route: []Tier{{Vendors: []RouteVendor{rv}}}}
	vcat        = VendorCatalog{Provider: "demo-a", List: "off", Prices: "manual", Templates: []IDTemplate{tmpl}, Map: map[string]string{"Swift-2": "acme/swift-2"}}
	tmpl        = IDTemplate{Labs: []string{"acme"}, Template: "acme-{model}"}
	catSettings = CatalogSettings{Probe: &yes, Notify: []string{"ops"}, EvalMonthlyCapUSD: 250}
	reqVal      = Request{System: []ContentPart{part}, Messages: []Message{{Role: RoleUser, Content: []ContentPart{part}}}, Tools: []Tool{{Name: "lookup"}}, ToolChoice: &ToolChoice{Mode: "auto"}, ResponseFormat: &ResponseFormat{Type: "text"}, MaxTokens: 10, Temperature: f(0.2), TopP: f(0.9), Stop: []string{"\n"}, Thinking: ThinkingHigh, Stream: true, PromptCacheKey: "k", SessionID: "s", Format: "native", Extra: map[string]json.RawMessage{"x": raw}}
)

type contractCase struct {
	name   string
	value  any    // every top-level field set
	keys   string // every JSON key, space separated
	always string // the keys a zero value still writes (no omitempty)
}

var contractCases = []contractCase{
	{name: "Object",
		value:  Object{Project: "p", Kind: KindModel, Name: "m1", Version: 3, Spec: raw, Deleted: true, UpdatedAt: t0, UpdatedBy: "k"},
		keys:   "project kind name version spec deleted updated_at updated_by",
		always: "project kind name version spec updated_at updated_by"},
	{name: "Change",
		value:  Change{ID: 1, Project: "p", Kind: KindModel, Name: "m1", Version: 3, Before: raw, After: raw, Reason: "r", Actor: "a", ActorKind: "key", OnBehalfOf: "o", RevertOf: &id42, CreatedAt: t0},
		keys:   "id project kind name version before after reason actor actor_kind on_behalf_of revert_of created_at",
		always: "id project kind name version reason actor actor_kind created_at"},
	{name: "VendorSpec",
		value:  VendorSpec{Adapter: "openai", BaseURL: "https://example.com/v1", KeyRef: "k", KeyHeader: "api-key", Headers: map[string]string{"h": "v"}, MaxTokensField: "max_completion_tokens", Catalog: &vcat},
		keys:   "adapter base_url key_ref key_header headers max_tokens_field catalog",
		always: "adapter base_url"},
	{name: "Price", value: price,
		keys:   "input cache_read cache_write cache_write_long reasoning output per_unit unit_kind source_url as_of source",
		always: ""},
	{name: "Capabilities", value: model.Capabilities,
		keys:   "thinking_levels tools json_schema streaming prompt_cache max_output_tokens context_window",
		always: ""},
	{name: "Limits", value: rv.Limits, keys: "concurrency rpm tpm", always: ""},
	{name: "RouteVendor", value: rv,
		keys:   "vendor vendor_model weight limits on service_tier lane price capabilities timeout_ms",
		always: "vendor vendor_model"},
	{name: "Tier", value: Tier{Vendors: []RouteVendor{rv}, Pool: &budPool}, keys: "vendors pool", always: "vendors"},
	{name: "ModelSpec", value: model,
		keys:   "family catalog types capabilities price route",
		always: "types route"},
	{name: "CachePolicy", value: *sett.Cache, keys: "response ttl_seconds", always: ""},
	{name: "PromptRef", value: *sett.Prompt, keys: "name label", always: "name"},
	{name: "Settings", value: sett,
		keys:   "model vendors thinking max_tokens temperature prompt cache capture",
		always: ""},
	{name: "GroupSpec", value: GroupSpec{Settings: sett, Owners: []string{"o"}}, keys: "settings owners", always: ""},
	{name: "Variant", value: Variant{Name: "a", Weight: 50, Settings: sett}, keys: "name weight settings", always: "name weight"},
	{name: "OperationSpec",
		value:  OperationSpec{Group: "g", Type: TypeChat, Sensitive: true, Settings: sett, Variants: []Variant{{Name: "a", Weight: 1}}, BudgetModel: "m2"},
		keys:   "group type sensitive settings variants budget_model",
		always: "group type"},
	{name: "OverrideSpec",
		value:  OverrideSpec{Tenant: "t", Entity: "e", Operation: "o", Group: "g", Settings: sett},
		keys:   "tenant entity operation group settings",
		always: ""},
	{name: "SettingsSpec",
		value: SettingsSpec{Defaults: sett, ChangeWebhookURL: "https://example.com/hook", WebhookSecretRef: "hook.key",
			CaptureDays: 7, Members: map[string]Role4Key{"@example.com": RoleRead}, Catalog: catSettings},
		keys:   "defaults change_webhook_url webhook_secret_ref capture_days members catalog",
		always: ""},
	{name: "CacheHint", value: CacheHint{TTLSeconds: 300}, keys: "ttl_seconds", always: ""},
	{name: "ContentPart", value: part,
		keys:   "type text image_url tool_call_id signature cache raw",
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
		keys:   "system messages tools tool_choice response_format max_tokens temperature top_p stop thinking stream prompt_cache_key session_id format extra",
		always: "messages"},
	{name: "Usage", value: usage,
		keys:   "input_tokens cache_read_tokens cache_write_tokens cache_write_long_tokens reasoning_tokens output_tokens units unit_kind vendor_cost_usd raw",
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
			ThinkingCaller: ThinkingNone},
		keys: "id call_id attempt project started_at operation group variant type model model_version vendor vendor_model status " +
			"error_kind error_message http_status finish_reason tier fell_back stream usage cost_usd cost_source latency_ms ttft_ms cache_status thinking_asked thinking_sent " +
			"prompt_name prompt_version tenant entity unit_key config_hash trusted source external_id sensitive has_capture " +
			"cache_reason cache_hit_of saved_usd cache_plan_id budget_action budget_name lane job_id run variant_forced experiment family catalog_model " +
			"trace_id parent_span_id session_id caller payer tenant_key_id privacy privacy_met picked dimensions schema_mode thinking_caller",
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
		value:  Capture{CallID: "c", Project: "p", CreatedAt: t0, ExpiresAt: t1, Request: []byte("req"), Response: []byte("resp")},
		keys:   "call_id project created_at expires_at request response",
		always: "call_id project created_at expires_at request response"},
	{name: "APIKey",
		value:  APIKey{ID: "k1", Project: "p", Name: "ci", Role: RoleChange, Prefix: "bobr_abcdefg", CreatedAt: t0, RevokedAt: &t1},
		keys:   "id project name role prefix created_at revoked_at",
		always: "id project name role prefix created_at"},
	{name: "Resolved",
		value: Resolved{Operation: "o", Group: "g", Variant: "v", Type: TypeChat, Sensitive: true, Settings: sett,
			ModelName: "m1", ModelVersion: 3, Model: model, ConfigHash: "h", Vendors: map[string]VendorEndpoint{"v1": endpoint},
			Experiment: "x1", NoDirectFallback: true, BudgetSwitch: &budSwitch},
		keys:   "operation group variant type sensitive settings model_name model_version model config_hash vendors experiment no_direct_fallback budget_switch",
		always: "operation group variant type sensitive settings model_name model_version model config_hash"},
	{name: "VendorEndpoint", value: endpoint, keys: "adapter base_url key_header max_tokens_field", always: "adapter base_url"},
	{name: "Principal",
		value:  Principal{Project: "p", Name: "ci", Kind: "key", Role: RoleRead},
		keys:   "project name kind role",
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
	{name: "BudgetScope", value: budScope, keys: "vendor model group operation tenant payer", always: ""},
	{name: "BudgetSpec", value: budSpec,
		keys:   "match exclude split_by metric limit bucket_limits window timezone starts_at alert_at notify hard mode fail switch_to note",
		always: "limit"},
	{name: "BudgetSwitch", value: budSwitch, keys: "from to budgets", always: "from to budgets"},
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
		keys:   "bucket spent limit crossed exhausted_at calls_after_limit",
		always: "bucket spent limit crossed calls_after_limit"},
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
	{name: "CapacityList", value: CapacityList{Members: []CapacityMember{capMember}, Holds: []VendorHold{budHold}},
		keys: "members holds", always: "members holds"},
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
	{name: "CatalogSettings", value: catSettings, keys: "probe notify eval_monthly_cap_usd", always: ""},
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
		value:  CatalogDiff{Changes: []CatalogChange{catChange}, Missing: []string{"offer:demo-a/swift-1"}, Conflicts: []ReviewItem{review}},
		keys:   "changes missing conflicts",
		always: "changes"},
	{name: "Listing",
		value: Listing{Project: "p", Vendor: "v1", VendorModel: "swift-2-0601", BaseID: "swift-2", ModelID: "acme/swift-2", MatchedBy: "offer",
			Facts: raw, FirstSeen: t0, LastSeen: t1, Missed: 1, GoneSince: t1, GoneReason: "listing"},
		keys:   "project vendor vendor_model base_id model_id matched_by facts first_seen last_seen missed gone_since gone_reason",
		always: "project vendor vendor_model model_id first_seen last_seen missed"},
	{name: "ReviewItem", value: review,
		keys:   "id project kind subject details status opened_at resolved_at resolved_by reason",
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
}

// Values of the budgets' types the contract cases share.
var (
	budScope = BudgetScope{Vendor: []string{"v1"}, Model: []string{"m1"}, Group: []string{"g"}, Operation: []string{"o"},
		Tenant: []string{"t1"}, Payer: []string{PayerTenant}}
	budSpec = BudgetSpec{Match: budScope, Exclude: BudgetScope{Vendor: []string{"v2"}}, SplitBy: []BudgetDim{BudgetDimTenant},
		Metric: BudgetTokens, Limit: 300, BucketLimits: map[string]float64{"t-big": 2000}, Window: BudgetTotal, Timezone: "Europe/Paris",
		StartsAt: &t0, AlertAt: []float64{0.5, 0.8}, Notify: []string{"ops"}, Hard: true, Mode: BudgetObserve, Fail: BudgetFailClosed,
		SwitchTo: "m2", Note: "n"}
	budSwitch        = BudgetSwitch{From: "m1", To: "m2", Budgets: []string{"b1"}}
	budForecast      = BudgetForecast{Bucket: "tenant=t1", Spent: 10, Remaining: 5, RatePerDay: 2.5, Since: t0, RunsOutAt: &t1, RunsOutInWindow: true}
	budBounds        = BudgetBounds{InFlight: 3, OvershootEstimate: 0.2, EarlyRefusalMax: 1.5}
	budBucket        = BudgetBucket{Bucket: "tenant=t1", Spent: 10, Limit: 15, Used: 0.667, Remaining: 5, State: BudgetLevelAlert, Forecast: &budForecast}
	budCrossing      = BudgetCrossing{Fraction: 0.8, At: t0}
	budPreviewBucket = BudgetPreviewBucket{Bucket: "tenant=t1", Spent: 20, Limit: 15, Crossed: []BudgetCrossing{budCrossing},
		ExhaustedAt: &t1, CallsAfterLimit: 4}
	budWindow   = BudgetPreviewWindow{Start: t0, End: &t1, Buckets: []BudgetPreviewBucket{budPreviewBucket}}
	budCheckRow = BudgetCheckRow{Budget: "b1", Bucket: "tenant=t1", Metric: BudgetUSD, Spent: 10, Limit: 15, Remaining: 5, Hard: true,
		Mode: BudgetEnforce, WouldAdmit: true, ResetsAt: &t1}
	budPool   = PoolSpec{Initial: 4, Min: 1, QueueMS: 2000}
	budHold   = VendorHold{Project: "p", Vendor: "v1", KeyID: "k1", Reason: "billing", HeldUntil: t1, SetAt: t0}
	capMember = CapacityMember{Model: "m1", Vendor: "v1", VendorModel: "vm1", Concurrency: 4.5, Ceiling: 8, InFlight: 2, RPM: 60, TPM: 100000,
		LimitsSource: "vendor_header", LastRateLimitAt: &t1, ShareLastHour: 0.5, RateLimitsLastHour: 1, SavedAt: &t0}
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
		OpenedAt: t0, ResolvedAt: t1, ResolvedBy: "ana@example.com", Reason: "r"}
	estimate = Estimate{From: "swift-2", To: "swift-3", DeltaMonthlyUSD: f(12.5), DeltaPercent: f(25), OldMonthlyUSD: 50, NewMonthlyUSD: 62.5,
		Calls: 20, Days: 1, Operations: 1, TenantCalls: 3, Basis: "20 calls over 1 day on 1 operation", Unknown: "u", Notes: []string{"n"}}
	compare = CompareResult{ID: "run-1", Operation: "support.reply", Cases: 10, CapUSD: 5, Done: true, Error: "e",
		From:     CompareSide{Model: "swift-2", Score: 0.8, ScoreLow: 0.7, ScoreHigh: 0.9, CostPerCallUSD: 0.01, P50LatencyMS: 900},
		To:       CompareSide{Model: "swift-3", Score: 0.85, ScoreLow: 0.75, ScoreHigh: 0.95, CostPerCallUSD: 0.012, P50LatencyMS: 800},
		SpendUSD: 0.3, Gate: "pass"}
	delivery  = NoticeDelivery{State: "failed", Attempts: 3, LastError: "x", SentAt: t1}
	since     = VendorSince{Vendor: "v1", Since: t0}
	priceLine = PriceLine{Vendor: "v1", Old: price, New: price, Unknown: true}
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

		// catalog: family, catalog_source
		KindFamily: FamilySpec{}, KindCatalogSource: CatalogSourceSpec{},

		// budgets: budget
		KindBudget: BudgetSpec{},
	}
	small := map[Kind]string{
		KindVendor:    `{"adapter":"openai","base_url":"https://api.example.com/v1"}`,
		KindModel:     `{"types":["chat"],"capabilities":{},"price":{},"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","limits":{}}]}]}`,
		KindGroup:     `{"settings":{}}`,
		KindOperation: `{"group":"g1","type":"chat","settings":{},"variants":[{"name":"a","weight":1,"settings":{}}]}`,
		KindOverride:  `{"tenant":"t1","group":"g1","settings":{"max_tokens":5}}`,
		KindSettings:  `{"defaults":{},"capture_days":7}`,

		// catalog: family, catalog_source
		KindFamily:        `{"catalog_family":"acme/swift","current":"m1"}`,
		KindCatalogSource: `{"kind":"file","location":"demo.yaml"}`,

		// budgets: budget
		KindBudget: `{"match":{"group":["g1"]},"exclude":{},"limit":1}`,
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
