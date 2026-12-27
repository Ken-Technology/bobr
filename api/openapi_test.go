// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package api holds the OpenAPI contract, api/openapi.yaml, and its tests.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"gopkg.in/yaml.v3"

	"github.com/Ken-Technology/bobr/internal/adapter/presets"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/verdict"
)

// routes is the route table of the foundation: method, path and the lowest role allowed.
var routes = []struct{ method, path, role string }{
	{"GET", "/healthz", "none"},
	{"GET", "/admin/v1/status", "read"},
	{"POST", "/admin/v1/projects", "bootstrap"},
	{"GET", "/admin/v1/objects/{kind}", "read"},
	{"GET", "/admin/v1/objects/{kind}/{name}", "read"},
	{"PUT", "/admin/v1/objects/{kind}/{name}", "change"},
	{"DELETE", "/admin/v1/objects/{kind}/{name}", "change"},
	{"PATCH", "/admin/v1/objects/{kind}/{name}", "change"},
	{"POST", "/admin/v1/objects/{kind}/{name}/revert", "change"},
	{"POST", "/admin/v1/objects/{kind}/{name}/rename", "change"},
	{"POST", "/admin/v1/models/{name}/duplicate", "change"},
	{"POST", "/admin/v1/models/replace", "change"},
	{"POST", "/admin/v1/renames", "change"},
	{"GET", "/admin/v1/objects/{kind}/{name}/references", "read"},
	{"GET", "/admin/v1/changes", "read"},
	{"POST", "/admin/v1/changes/{id}/revert", "change"},
	{"GET", "/admin/v1/change-sets", "read"},
	{"POST", "/admin/v1/change-sets/{id}/revert", "change"},
	{"PATCH", "/admin/v1/changes/{id}/origin", "admin"},
	{"GET", "/admin/v1/export", "read"},
	{"POST", "/admin/v1/apply", "change"},
	{"POST", "/admin/v1/change-sets", "change"},
	{"GET", "/admin/v1/change-sets/{id}", "read"},
	{"GET", "/admin/v1/keys", "admin"},
	{"POST", "/admin/v1/keys", "admin"},
	{"DELETE", "/admin/v1/keys/{id}", "admin"},
	{"POST", "/admin/v1/keys/{id}/rename", "admin"},
	{"POST", "/admin/v1/keys/revoke", "admin"},
	{"POST", "/admin/v1/keys/update", "admin"},
	{"PUT", "/admin/v1/secrets/{name}", "admin"},
	{"GET", "/admin/v1/secrets", "admin"},
	{"DELETE", "/admin/v1/secrets/{name}", "admin"},
	{"GET", "/admin/v1/calls", "read"},
	{"GET", "/admin/v1/calls/{id}", "read"},
	{"GET", "/admin/v1/calls/{id}/capture", "read"},
	{"GET", "/admin/v1/spend", "read"},
	{"GET", "/admin/v1/resolve", "call"},
	{"GET", "/admin/v1/me", "read"},
	{"GET", "/auth/login", "none"},
	{"GET", "/auth/callback", "none"},
	{"POST", "/auth/logout", "none"},
	{"POST", "/v1/chat/completions", "call"},
	{"POST", "/v1/embeddings", "call"},
	{"POST", "/v1/rerank", "call"},
	{"POST", "/v2/rerank", "call"},
	{"GET", "/v1/models", "call"},
	{"POST", "/v1/messages", "call"},
	{"POST", "/v1/calls", "call"},
	{"POST", "/v1/ledger/calls", "call"},
	{"POST", "/admin/v1/ledger/import", "admin"},
	{"POST", "/mcp", "call"},

	// Each workstream adds its routes under its own slot below, so two branches
	// that each add some merge cleanly.

	// cache:
	{"GET", "/admin/v1/cache/stats", "read"},
	{"POST", "/admin/v1/cache/purge", "change"},
	{"GET", "/admin/v1/cache/report", "read"},
	{"POST", "/admin/v1/cache/refresh", "change"},
	{"POST", "/admin/v1/cache/simulate", "read"},
	{"GET", "/admin/v1/cache/plans", "read"},
	{"GET", "/admin/v1/cache/plans/history", "read"},
	{"POST", "/admin/v1/cache/plans/compute", "change"},
	{"GET", "/admin/v1/cache/calibrations", "read"},
	{"POST", "/admin/v1/cache/calibrate", "change"},
	{"POST", "/admin/v1/cache/predict", "read"},
	{"GET", "/admin/v1/calls/{id}/cache", "read"},
	{"GET", "/admin/v1/cache/alerts", "read"},

	// budgets:
	{"GET", "/admin/v1/budgets", "read"},
	{"GET", "/admin/v1/budgets/{name}", "read"},
	{"GET", "/admin/v1/budgets/{name}/explain", "read"},
	{"POST", "/admin/v1/budgets/{name}/recount", "admin"},
	{"POST", "/admin/v1/budget-preview", "read"},
	{"GET", "/admin/v1/budget-check", "call"},
	{"GET", "/admin/v1/budget-alerts", "read"},
	{"GET", "/admin/v1/quotas", "read"},
	{"PUT", "/admin/v1/quotas", "admin"},
	{"GET", "/admin/v1/capacity", "read"},
	{"POST", "/admin/v1/capacity/reset", "admin"},
	{"POST", "/admin/v1/capacity/release", "admin"},
	{"PUT", "/admin/v1/bills", "admin"},
	{"GET", "/admin/v1/bills/reconcile", "read"},

	// batch:
	{"POST", "/v1/batch/jobs", "call"},
	{"GET", "/v1/batch/jobs", "call"},
	{"GET", "/v1/batch/jobs/{id}", "call"},
	{"POST", "/v1/batch/jobs/{id}/rows", "call"},
	{"POST", "/v1/batch/jobs/{id}/start", "call"},
	{"POST", "/v1/batch/jobs/{id}/close", "call"},
	{"POST", "/v1/batch/jobs/{id}/cancel", "call"},
	{"GET", "/v1/batch/jobs/{id}/results", "call"},
	{"POST", "/v1/batch/plan", "call"},
	{"GET", "/admin/v1/batch/jobs", "read"},
	{"GET", "/admin/v1/batch/jobs/{id}", "read"},
	{"GET", "/admin/v1/batch/jobs/{id}/explain", "read"},
	{"GET", "/admin/v1/batch/targets", "read"},
	{"POST", "/admin/v1/batch/chunks/{id}/repoll", "change"},
	{"POST", "/v1/files", "call"},
	{"GET", "/v1/files/{id}", "call"},
	{"GET", "/v1/files/{id}/content", "call"},
	{"DELETE", "/v1/files/{id}", "call"},
	{"POST", "/v1/batches", "call"},
	{"GET", "/v1/batches", "call"},
	{"GET", "/v1/batches/{id}", "call"},
	{"POST", "/v1/batches/{id}/cancel", "call"},

	// prompts:
	{"GET", "/admin/v1/prompts", "read"},
	{"GET", "/admin/v1/prompt-variables", "read"},
	{"GET", "/admin/v1/prompts/{name}", "read"},
	{"GET", "/admin/v1/prompts/{name}/versions", "read"},
	{"GET", "/admin/v1/prompts/{name}/diff", "read"},
	{"GET", "/admin/v1/prompts/{name}/stats", "read"},
	{"PUT", "/admin/v1/prompts/{name}/labels/{label}", "change"},
	{"DELETE", "/admin/v1/prompts/{name}/labels/{label}", "change"},
	{"POST", "/admin/v1/prompts/{name}/check", "read"},
	{"POST", "/admin/v1/prompts/render", "read"},
	{"POST", "/admin/v1/prompts/push", "change"},
	{"POST", "/admin/v1/prompts/archive/import", "admin"},
	{"GET", "/admin/v1/prompts/archive", "read"},
	{"GET", "/admin/v1/prompts/archive/{name}/versions", "read"},
	{"PUT", "/admin/v1/operations/{name}/prompt", "change"},
	{"POST", "/admin/v1/playground/runs", "change"},
	{"GET", "/v1/prompts/{name}", "call"},
	{"GET", "/v1/prompts", "call"},
	{"GET", "/api/public/v2/prompts/{name}", "call"},
	{"GET", "/api/public/v2/prompts", "call"},

	// evals:
	{"GET", "/admin/v1/eval/datasets", "read"},
	{"PUT", "/admin/v1/eval/datasets/{name}", "change"},
	{"GET", "/admin/v1/eval/datasets/{name}", "read"},
	{"DELETE", "/admin/v1/eval/datasets/{name}", "change"},
	{"GET", "/admin/v1/eval/datasets/{name}/cases", "read"},
	{"POST", "/admin/v1/eval/datasets/{name}/cases", "change"},
	{"DELETE", "/admin/v1/eval/datasets/{name}/cases/{case}", "change"},
	{"POST", "/admin/v1/eval/datasets/{name}/from-calls", "change"},
	{"POST", "/admin/v1/eval/datasets/{name}/revert", "change"},
	{"POST", "/admin/v1/eval/datasets/{name}/rename", "change"},
	{"POST", "/admin/v1/eval/datasets/delete", "change"},
	{"POST", "/admin/v1/eval/datasets/update", "change"},
	{"GET", "/admin/v1/eval/runs", "read"},
	{"POST", "/admin/v1/eval/runs", "change"},
	{"GET", "/admin/v1/eval/runs/{id}", "read"},
	{"POST", "/admin/v1/eval/runs/{id}/stop", "change"},
	{"GET", "/admin/v1/eval/runs/{id}/results", "read"},
	{"GET", "/admin/v1/eval/runs/{id}/results/{case}", "read"},
	{"GET", "/admin/v1/eval/runs/{id}/cases", "read"},
	{"GET", "/admin/v1/eval/runs/{id}/diff", "read"},
	{"GET", "/admin/v1/eval/runs/{id}/gate", "read"},
	{"GET", "/admin/v1/eval/runs/{id}/checks", "read"},
	{"POST", "/admin/v1/eval/runs/{id}/rescore", "change"},
	{"POST", "/admin/v1/eval/runs/{id}/results", "change"},
	{"POST", "/admin/v1/eval/runs/{id}/finish", "change"},
	{"GET", "/admin/v1/eval/runs/{id}/export", "read"},
	{"POST", "/admin/v1/eval/import", "change"},
	{"POST", "/admin/v1/eval/labels/import", "admin"},
	{"POST", "/admin/v1/eval/import/langfuse", "admin"},
	{"GET", "/admin/v1/eval/judges/{name}", "read"},
	{"GET", "/admin/v1/eval/judges/{name}/calibration", "read"},
	{"GET", "/admin/v1/eval/judges/{name}/verdicts", "read"},
	{"POST", "/admin/v1/eval/judges/{name}/calibrate", "change"},
	{"GET", "/admin/v1/eval/judges/{name}/disagreements", "read"},
	{"GET", "/admin/v1/eval/labels", "read"},
	{"POST", "/admin/v1/eval/labels/enqueue", "change"},
	{"POST", "/admin/v1/eval/labels/next", "change"},
	{"POST", "/admin/v1/eval/labels/{item}/submit", "change"},
	{"POST", "/admin/v1/eval/labels/{item}/skip", "change"},
	{"POST", "/v1/scores", "call"},
	{"DELETE", "/v1/scores", "call"},
	{"DELETE", "/v1/scores/{id}", "call"},
	{"GET", "/admin/v1/calls/{id}/scores", "read"},

	// ab:
	{"GET", "/admin/v1/experiments", "read"},
	{"GET", "/admin/v1/experiments/{name}", "read"},
	{"POST", "/admin/v1/experiments/{name}/start", "change"},
	{"POST", "/admin/v1/experiments/{name}/ramp", "change"},
	{"POST", "/admin/v1/experiments/{name}/stop", "change"},
	{"POST", "/admin/v1/experiments/{name}/conclude", "change"},
	{"GET", "/admin/v1/experiments/{name}/report", "read"},
	{"GET", "/admin/v1/experiments/{name}/history", "read"},
	{"POST", "/admin/v1/experiments/{name}/replay", "change"},
	{"GET", "/admin/v1/operations/{name}/plan", "read"},
	{"POST", "/admin/v1/operations/{name}/variants", "change"},
	{"PATCH", "/admin/v1/operations/{name}/variants/{variant}", "change"},
	{"DELETE", "/admin/v1/operations/{name}/variants/{variant}", "change"},
	{"POST", "/v1/outcomes", "call"},
	{"GET", "/admin/v1/outcomes", "read"},
	{"POST", "/admin/v1/ab/archive/import", "admin"},
	{"GET", "/admin/v1/ab/archive", "read"},
	{"GET", "/admin/v1/ab/archive/{name}", "read"},

	// catalog:
	{"POST", "/admin/v1/catalog/sync", "change"},
	{"GET", "/admin/v1/catalog/sources", "read"},
	{"PUT", "/admin/v1/catalog/sources/{name}", "admin"},
	{"GET", "/admin/v1/catalog/models", "read"},
	{"GET", "/admin/v1/catalog/models/{lab}/{model}", "read"},
	{"GET", "/admin/v1/catalog/families/{lab}/{line}", "read"},
	{"GET", "/admin/v1/catalog/listings", "read"},
	{"GET", "/admin/v1/families/{name}/status", "read"},
	{"GET", "/admin/v1/families/{name}/moves", "read"},
	{"GET", "/admin/v1/catalog/estimate", "read"},
	{"GET", "/admin/v1/notices", "read"},
	{"GET", "/admin/v1/notices/{id}", "read"},
	{"GET", "/admin/v1/catalog/review", "read"},
	{"POST", "/admin/v1/catalog/review/{id}/accept", "admin"},
	{"POST", "/admin/v1/catalog/review/{id}/reject", "change"},
	{"GET", "/admin/v1/catalog/runs", "read"},
	{"GET", "/admin/v1/catalog/status", "read"},
	{"GET", "/admin/v1/catalog/runs/{id}", "read"},
	{"GET", "/admin/v1/catalog/diff", "read"},
	{"POST", "/admin/v1/families/{name}/move", "change"},
	{"POST", "/admin/v1/families/{name}/revert", "change"},
	{"GET", "/admin/v1/catalog/retiring", "read"},
	{"GET", "/admin/v1/catalog/drift", "read"},
	{"POST", "/admin/v1/catalog/models/{lab}/{model}/import", "change"},

	// upstream:
	{"GET", "/admin/v1/upstream/vendors/{name}/models", "read"},
	{"POST", "/admin/v1/upstream/vendors/{name}/models", "change"},
	{"GET", "/admin/v1/upstream/models", "read"},
	{"GET", "/admin/v1/upstream/stats", "read"},
	{"GET", "/admin/v1/upstream/vendors", "read"},

	// inbox:
	{"GET", "/admin/v1/inbox", "read"},
	{"POST", "/admin/v1/inbox/dismiss", "change"},
	{"POST", "/admin/v1/inbox/act", "change"},
	{"POST", "/admin/v1/inbox/act-many", "change"},

	// thinking:
	{"GET", "/admin/v1/thinking/mismatches", "read"},

	// adapters:
	{"POST", "/v1/evaluations", "call"},
	{"POST", "/v1/audio/transcriptions", "call"},
	{"POST", "/v1/audio/speech", "call"},
	{"GET", "/v1/realtime/{kind}", "call"},
	{"POST", "/v1/ocr", "call"},
	{"POST", "/v1/images/generations", "call"},
	{"POST", "/v1/images/edits", "call"},
	{"GET", "/admin/v1/calls/{id}/verdicts", "read"},
	{"POST", "/admin/v1/vendors/{name}/test", "admin"},
	{"POST", "/admin/v1/vendors/{name}/key", "admin"},
	{"GET", "/admin/v1/adapters", "read"},
	{"GET", "/admin/v1/thinking/levels", "read"},
	{"GET", "/admin/v1/presets", "read"},
	{"GET", "/admin/v1/verdicts/drift", "read"},

	// observability:
	{"POST", "/otlp/v1/traces", "call"},
	{"POST", "/admin/v1/query", "read"},
	{"GET", "/admin/v1/views", "read"},
	{"GET", "/admin/v1/views/{name}", "read"},
	{"PUT", "/admin/v1/views/{name}", "read"},
	{"DELETE", "/admin/v1/views/{name}", "read"},
	{"GET", "/admin/v1/alerts", "read"},
	{"GET", "/admin/v1/alerts/{name}/events", "read"},
	{"POST", "/admin/v1/channels/{name}/test", "admin"},
	{"GET", "/admin/v1/otel/status", "read"},
	{"POST", "/admin/v1/otel/exporters/{name}/test", "admin"},
	{"POST", "/admin/v1/otel/replay", "admin"},
	{"POST", "/admin/v1/analytics/rebuild", "admin"},
	{"GET", "/metrics", "read"},
	{"GET", "/admin/v1/traces", "read"},
	{"GET", "/admin/v1/traces/{trace_id}", "read"},
	{"GET", "/admin/v1/traces/{trace_id}/spans/{span_id}", "read"},
	{"GET", "/admin/v1/traces/{trace_id}/otlp", "read"},
	{"GET", "/admin/v1/traces/{trace_id}/scores", "read"},
	{"POST", "/admin/v1/traces/send", "admin"},
	{"DELETE", "/admin/v1/traces/{trace_id}", "admin"},
	{"POST", "/admin/v1/traces/delete", "admin"},
	{"GET", "/admin/v1/sessions", "read"},
	{"GET", "/admin/v1/sessions/{session_id}", "read"},
	{"GET", "/admin/v1/sessions/{session_id}/scores", "read"},
	{"GET", "/admin/v1/users", "read"},
	{"GET", "/admin/v1/users/{user_id}", "read"},
	{"GET", "/admin/v1/comments", "read"},
	{"POST", "/admin/v1/comments", "change"},
	{"DELETE", "/admin/v1/comments/{id}", "change"},
	{"GET", "/admin/v1/media/{id}", "read"},
	{"POST", "/api/public/otel/v1/traces", "call"},
	{"GET", "/api/public/projects", "call"},
	{"POST", "/api/public/scores", "call"},
	{"POST", "/api/public/ingestion", "call"},
	{"POST", "/api/public/media", "call"},
	{"PUT", "/api/public/media/{id}/upload", "none"},
	{"PATCH", "/api/public/media/{id}", "call"},
	{"GET", "/admin/v1/traces/{trace_id}/graph", "read"},
	{"POST", "/admin/v1/eval/datasets/{name}/from-traces", "change"},
	{"GET", "/api/public/traces", "read"},
	{"GET", "/api/public/traces/{traceId}", "read"},
	{"GET", "/api/public/observations", "read"},
	{"GET", "/api/public/observations/{observationId}", "read"},
	{"GET", "/api/public/sessions", "read"},
	{"GET", "/api/public/sessions/{sessionId}", "read"},
	{"GET", "/api/public/scores", "read"},
	{"GET", "/api/public/v2/scores", "read"},
	{"GET", "/api/public/v2/observations", "read"},
	{"GET", "/api/public/v3/scores", "read"},

	// tenancy:
	{"PUT", "/admin/v1/tenants/{tenant}/keys/{vendor}", "call"},
	{"PATCH", "/admin/v1/tenants/{tenant}/keys/{vendor}", "call"},
	{"DELETE", "/admin/v1/tenants/{tenant}/keys/{vendor}", "call"},
	{"GET", "/admin/v1/tenants/{tenant}/keys", "call"},
	{"GET", "/admin/v1/tenant-keys", "read"},
	{"DELETE", "/admin/v1/tenants/{tenant}/data", "call"},
	{"DELETE", "/admin/v1/tenants/{tenant}/sessions/{session}/scores", "call"},
	{"PUT", "/admin/v1/picks", "call"},
	{"DELETE", "/admin/v1/picks", "call"},
	{"GET", "/admin/v1/picks", "call"},
	{"GET", "/admin/v1/privacy/check", "read"},

	// surfaces:

	{"GET", "/admin/v1/skills", "read"},

	{"GET", "/admin/v1/skills/{name}", "read"},
}

// coreSchemas maps each component schema named after a core struct to that struct.
var coreSchemas = map[string]any{
	"Object": core.Object{}, "Change": core.Change{}, "ChangeSet": core.ChangeSet{},
	"VendorSpec": core.VendorSpec{}, "Price": core.Price{}, "Capabilities": core.Capabilities{},
	"Limits": core.Limits{}, "RouteVendor": core.RouteVendor{}, "Tier": core.Tier{}, "ModelSpec": core.ModelSpec{},
	"CachePolicy": core.CachePolicy{}, "PromptRef": core.PromptRef{}, "Settings": core.Settings{},
	"GroupSpec": core.GroupSpec{}, "Variant": core.Variant{}, "OperationSpec": core.OperationSpec{},
	"OverrideSpec": core.OverrideSpec{}, "SettingsSpec": core.SettingsSpec{},
	"CacheHint": core.CacheHint{}, "ContentPart": core.ContentPart{}, "ToolCall": core.ToolCall{}, "ToolCallDelta": core.ToolCallDelta{},
	"Message": core.Message{}, "Tool": core.Tool{}, "ToolChoice": core.ToolChoice{},
	"ResponseFormat": core.ResponseFormat{}, "Request": core.Request{}, "Usage": core.Usage{},
	"Response": core.Response{}, "Chunk": core.Chunk{}, "EmbedRequest": core.EmbedRequest{},
	"EmbedResponse": core.EmbedResponse{}, "RerankRequest": core.RerankRequest{},
	"RerankResult": core.RerankResult{}, "RerankResponse": core.RerankResponse{},
	"CallRow": core.CallRow{}, "SpendRow": core.SpendRow{}, "Capture": core.Capture{}, "APIKey": core.APIKey{},
	"Resolved": core.Resolved{}, "VendorEndpoint": core.VendorEndpoint{}, "Principal": core.Principal{},
	"SecretInfo": core.SecretInfo{},

	// Each workstream adds its schemas under its own slot below, so two branches
	// that each add some merge cleanly.

	// cache:
	"PromptCacheRules": core.PromptCacheRules{}, "CachePlan": core.CachePlan{}, "CacheLeverResult": core.CacheLeverResult{},
	"CachePlanRecord": core.CachePlanRecord{}, "CacheCalibration": core.CacheCalibration{}, "LanePrediction": core.LanePrediction{},
	"CacheAlert": core.CacheAlert{}, "CacheAlertDelivery": core.CacheAlertDelivery{}, "CacheStats": core.CacheStats{},
	"CacheOperationStats": core.CacheOperationStats{}, "CachePurgeResult": core.CachePurgeResult{}, "CacheReport": core.CacheReport{},
	"CacheReportRow": core.CacheReportRow{}, "CacheRefreshResult": core.CacheRefreshResult{},
	"CacheSimulateResult": core.CacheSimulateResult{}, "CacheSimulatedRun": core.CacheSimulatedRun{},
	"CacheExplanation": core.CacheExplanation{}, "ResponseCacheExplanation": core.ResponseCacheExplanation{},
	"CacheNearestEntry": core.CacheNearestEntry{}, "PromptCacheExplanation": core.PromptCacheExplanation{},

	// budgets:
	"BudgetScope":         core.BudgetScope{},
	"BudgetSpec":          core.BudgetSpec{},
	"BudgetExemption":     core.BudgetExemption{},
	"BudgetSwitch":        core.BudgetSwitch{},
	"Quota":               core.Quota{},
	"QuotaRequest":        core.QuotaRequest{},
	"BudgetBucket":        core.BudgetBucket{},
	"BudgetStatus":        core.BudgetStatus{},
	"BudgetBounds":        core.BudgetBounds{},
	"BudgetForecast":      core.BudgetForecast{},
	"BudgetExplain":       core.BudgetExplain{},
	"BudgetPreview":       core.BudgetPreview{},
	"BudgetPreviewWindow": core.BudgetPreviewWindow{},
	"BudgetPreviewBucket": core.BudgetPreviewBucket{},
	"BudgetBurnDay":       core.BudgetBurnDay{},
	"BudgetCrossing":      core.BudgetCrossing{},
	"BudgetCheck":         core.BudgetCheck{},
	"BudgetCheckRow":      core.BudgetCheckRow{},
	"BudgetAlert":         core.BudgetAlert{},
	"PoolSpec":            core.PoolSpec{},
	"CapacityMember":      core.CapacityMember{},
	"CapacityList":        core.CapacityList{},
	"OpenCircuit":         core.OpenCircuit{},
	"CapacityReset":       core.CapacityReset{},
	"VendorHold":          core.VendorHold{},
	"HoldRelease":         core.HoldRelease{},
	"BillsImport":         core.BillsImport{},
	"BillReconcileRow":    core.BillReconcileRow{},

	// rate limits:
	"RateLimitScope": core.RateLimitScope{},
	"RateLimitSpec":  core.RateLimitSpec{},

	// batch:
	"VendorBatch": core.VendorBatch{}, "FlexPolicy": core.FlexPolicy{}, "BatchSettings": core.BatchSettings{},
	"BatchJobSpec": core.BatchJobSpec{}, "RowCounts": core.RowCounts{}, "LaneTotals": core.LaneTotals{},
	"BatchTotals": core.BatchTotals{}, "BatchJob": core.BatchJob{}, "BatchRowIn": core.BatchRowIn{},
	"BatchRowError": core.BatchRowError{}, "BatchRowResult": core.BatchRowResult{}, "BatchAttempt": core.BatchAttempt{},
	"TargetKey": core.TargetKey{}, "BatchChunk": core.BatchChunk{}, "BatchEvent": core.BatchEvent{},
	"BatchExplain": core.BatchExplain{}, "TargetStats": core.TargetStats{}, "TargetView": core.TargetView{},
	"Assignment": core.Assignment{}, "PlanTotal": core.PlanTotal{}, "PlanNote": core.PlanNote{}, "BatchPlan": core.BatchPlan{},
	"BatchJobCreate": core.BatchJobCreate{}, "BatchRowsIn": core.BatchRowsIn{}, "BatchRowsAdded": core.BatchRowsAdded{},
	"BatchCancel": core.BatchCancel{}, "BatchJobPage": core.BatchJobPage{}, "BatchResultPage": core.BatchResultPage{},
	"BatchFile": core.BatchFile{}, "OpenAIBatchCreate": core.OpenAIBatchCreate{},
	"OpenAIRequestCounts": core.OpenAIRequestCounts{}, "OpenAIBatchBobr": core.OpenAIBatchBobr{},
	"OpenAIBatch": core.OpenAIBatch{}, "OpenAIBatchList": core.OpenAIBatchList{},

	// prompts:
	"PromptSpec": core.PromptSpec{}, "PromptMessage": core.PromptMessage{}, "PromptVariable": core.PromptVariable{},
	"PromptExample": core.PromptExample{}, "PromptLabelsSpec": core.PromptLabelsSpec{}, "PromptSettings": core.PromptSettings{},
	"ResolvedPrompt": core.ResolvedPrompt{}, "PromptVersionRef": core.PromptVersionRef{}, "CheckResult": core.CheckResult{},
	"PromptVersionStats": core.PromptVersionStats{}, "PromptArchiveCount": core.PromptArchiveCount{},
	"ArchivedPromptSummary": core.ArchivedPromptSummary{}, "ArchivedPromptVersion": core.ArchivedPromptVersion{},

	// evals:
	"TestSettings": core.TestSettings{},
	"RubricSpec":   core.RubricSpec{}, "Criterion": core.Criterion{}, "Choice": core.Choice{}, "Code": core.Code{},
	"CalibrationBar": core.CalibrationBar{}, "JudgeSpec": core.JudgeSpec{}, "SuiteSpec": core.SuiteSpec{},
	"ScorerSpec": core.ScorerSpec{}, "GateSpec": core.GateSpec{}, "OnlineSpec": core.OnlineSpec{},
	"Dataset": core.Dataset{}, "Case": core.Case{}, "CaseMeta": core.CaseMeta{}, "CaseLabel": core.CaseLabel{},
	"CaseCounts": core.CaseCounts{}, "Candidate": core.Candidate{}, "StartRun": core.StartRun{}, "RunCalls": core.RunCalls{},
	"EvalRun": core.EvalRun{}, "RunSpecs": core.RunSpecs{}, "RunJudge": core.RunJudge{}, "EvalResult": core.EvalResult{},
	"Score": core.Score{}, "RunSummary": core.RunSummary{}, "CandidateSummary": core.CandidateSummary{},
	"CandidateRan": core.CandidateRan{}, "RunVerdict": core.RunVerdict{}, "VerdictReason": core.VerdictReason{},
	"RunTested": core.RunTested{}, "RunCheck": core.RunCheck{}, "RunSide": core.RunSide{}, "EvalRunPreview": core.EvalRunPreview{},
	"PairedDiff": core.PairedDiff{}, "Flip": core.Flip{}, "PairwiseSummary": core.PairwiseSummary{}, "Funnel": core.Funnel{},
	"RunCheckResults": core.RunCheckResults{}, "RunCheckRow": core.RunCheckRow{}, "RunCheckSide": core.RunCheckSide{},
	"RunCasePage": core.RunCasePage{}, "RunCaseCounts": core.RunCaseCounts{}, "RunCaseRow": core.RunCaseRow{},
	"CaseAnswer": core.CaseAnswer{}, "JudgeReason": core.JudgeReason{},
	"GateDecision": core.GateDecision{}, "LabelItem": core.LabelItem{}, "LabelQueue": core.LabelQueue{},
	"LabelQueueJudge": core.LabelQueueJudge{}, "LabelTask": core.LabelTask{}, "Calibration": core.Calibration{}, "CalibrationMetrics": core.CalibrationMetrics{},
	"CriterionMetrics": core.CriterionMetrics{}, "CalibrationBias": core.CalibrationBias{},
	"CalibrationDev": core.CalibrationDev{},
	"JudgeVerdicts":  core.JudgeVerdicts{}, "JudgeVerdict": core.JudgeVerdict{},

	// ab:
	"ExperimentSpec": core.ExperimentSpec{}, "MetricRef": core.MetricRef{}, "Guardrail": core.Guardrail{},
	"ABSettings": core.ABSettings{}, "Outcome": core.Outcome{}, "Phase": core.Phase{}, "PhaseEvent": core.PhaseEvent{},
	"SplitCheck": core.SplitCheck{}, "ArmSummary": core.ArmSummary{}, "ArmValue": core.ArmValue{},
	"Comparison": core.Comparison{}, "MetricResult": core.MetricResult{}, "GuardrailResult": core.GuardrailResult{},
	"ScoreDetail": core.ScoreDetail{}, "ScoreGroup": core.ScoreGroup{},
	"Verdict": core.Verdict{}, "AlertDelivery": core.AlertDelivery{}, "ReportAlert": core.ReportAlert{},
	"ReplaySummary": core.ReplaySummary{}, "Report": core.Report{}, "ReportPoint": core.ReportPoint{},
	"ExperimentResult": core.ExperimentResult{}, "ArmSent": core.ArmSent{},
	"ExperimentSummary": core.ExperimentSummary{}, "ExperimentDetail": core.ExperimentDetail{},
	"PlanCounts": core.PlanCounts{}, "Plan": core.Plan{},
	"ABArchiveImportResult": core.ABArchiveResult{}, "ABArchiveRowCounts": core.ABArchiveRowCounts{},
	"ABArchivePage": core.ABArchivePage{}, "ABArchiveSummary": core.ABArchiveSummary{}, "ABArchiveDetail": core.ABArchiveDetail{},

	// catalog:
	"FamilySpec":        core.FamilySpec{},
	"CatalogSourceSpec": core.CatalogSourceSpec{},
	"VendorCatalog":     core.VendorCatalog{},
	"IDTemplate":        core.IDTemplate{},
	"CatalogSettings":   core.CatalogSettings{},
	"UpstreamRules":     core.UpstreamRules{},
	"CatalogModel":      core.CatalogModel{},
	"Offer":             core.Offer{},
	"CatalogFamily":     core.CatalogFamily{},
	"SourceState":       core.SourceState{},
	"CatalogRun":        core.CatalogRun{},
	"CatalogChange":     core.CatalogChange{},
	"CatalogDiff":       core.CatalogDiff{},
	"Listing":           core.Listing{},
	"ReviewItem":        core.ReviewItem{},
	"Move":              core.Move{},
	"Notice":            core.Notice{},
	"NoticeDelivery":    core.NoticeDelivery{},
	"MoveMessage":       core.MoveMessage{},
	"VendorSince":       core.VendorSince{},
	"PriceLine":         core.PriceLine{},
	"Estimate":          core.Estimate{},
	"FamilyStatus":      core.FamilyStatus{},
	"FamilyWait":        core.FamilyWait{},
	"CompareResult":     core.CompareResult{},
	"CompareSide":       core.CompareSide{},

	// inbox:
	"InboxItem":          core.InboxItem{},
	"InboxRef":           core.InboxRef{},
	"InboxChange":        core.InboxChange{},
	"InboxImpact":        core.InboxImpact{},
	"UpstreamVendorSeen": core.UpstreamVendorSeen{},

	// adapters:
	"Dialect": core.Dialect{}, "UnitRule": core.UnitRule{}, "Mapping": core.Mapping{}, "Sample": core.Sample{},
	"VerdictRow": core.VerdictRow{},
	"DriftRow":   verdict.DriftRow{},
	"EvalItem":   core.EvalItem{}, "EvalQuestion": core.EvalQuestion{}, "EvalRequest": core.EvalRequest{},
	"EvalAnswer": core.EvalAnswer{}, "EvalVerdict": core.EvalVerdict{},
	"Preset": presets.Preset{},

	// observability:
	"ObservabilitySettings": core.ObservabilitySettings{}, "ExporterSpec": core.ExporterSpec{}, "ChannelSpec": core.ChannelSpec{},
	"IngestSettings": core.IngestSettings{}, "AlertSpec": core.AlertSpec{}, "Condition": core.Condition{},
	"AlertData": core.AlertData{}, "QuerySpec": core.QuerySpec{}, "QueryResult": core.QueryResult{},
	"QueryRow": core.QueryRow{}, "Column": core.Column{}, "Filter": core.Filter{}, "View": core.View{},
	"DashboardChart": core.DashboardChart{}, "AlertState": core.AlertState{}, "AlertEvent": core.AlertEvent{}, "ExportHealth": core.ExportHealth{},
	"ExportTest": core.ExportTest{}, "OtelStatus": core.OtelStatus{}, "IngestDay": core.IngestDay{},
	"ReplayInput": core.ReplayInput{}, "ReplayResult": core.ReplayResult{},
	"TraceSettings": core.TraceSettings{}, "SpanRecord": core.SpanRecord{}, "SpanEvent": core.SpanEvent{},
	"SpanText": core.SpanText{}, "SpanException": core.SpanException{}, "TraceSummary": core.TraceSummary{},
	"SessionSummary": core.SessionSummary{}, "UserSummary": core.UserSummary{}, "TraceComment": core.TraceComment{},
	"TraceMedia": core.TraceMedia{}, "TraceDeletion": core.TraceDeletion{},
	"TraceGraph": core.TraceGraph{}, "GraphNode": core.GraphNode{}, "GraphEdge": core.GraphEdge{},
	"TraceTranscript": core.TraceTranscript{}, "TranscriptStep": core.TranscriptStep{}, "TranscriptTurn": core.TranscriptTurn{},
	"TraceTextMatch": core.TraceTextMatch{}, "TraceLimits": core.TraceLimits{}, "TraceLabelSource": core.TraceLabelSource{},
	"TraceCaseSource": core.TraceCaseSource{}, "TraceCaseCounts": core.TraceCaseCounts{},

	// tenancy:
	"PrivacyNeed":   core.PrivacyNeed{},
	"VendorPrivacy": core.VendorPrivacy{},
	"SendExtra":     core.SendExtra{},
	"PickPolicy":    core.PickPolicy{},
	"PickModel":     core.PickModel{},
	"TenantKey":     core.TenantKey{},
	"KeyHealth":     core.KeyHealth{},
	"Pick":          core.Pick{},
	"RouteDrop":     core.RouteDrop{},
	// the tenant data delete; TenantDeleteResult is the API's, with its warnings
	"TenantDeletion": core.TenantDeletion{}, "SessionScoreDeleteResult": core.SessionScoreDeleteResult{},
	"TenantRemaining": core.TenantRemaining{},

	// surfaces:

	// where used:
	"Reference": core.Reference{},
}

// coreEnums maps each component schema named after a core string type to its values.
var coreEnums = map[string][]string{
	"Kind":       strs(append(slices.Clone(core.AllKinds), core.ChangeOnlyKinds...)),
	"ObjectKind": strs(core.AllKinds), // the kinds of registry objects, a subset of Kind
	"OperationType": strs([]core.OperationType{core.TypeChat, core.TypeEmbedding, core.TypeRerank,
		core.TypeTranscription, core.TypeSpeech, core.TypeImage, core.TypeVideo, core.TypeOCR,
		core.TypeEvaluation, core.TypeExternal, core.TypeRealtime}),
	"ThinkingLevel": strs(core.ThinkingLadder),
	"ErrorKind":     strs(mapKeys(core.DefaultActions)),
	"Action":        strs([]core.Action{core.ActionRetry, core.ActionNextVendor, core.ActionNextTier, core.ActionStop}),
	"Role":          strs([]core.Role{core.RoleSystem, core.RoleUser, core.RoleAssistant, core.RoleTool}),
	"PartType":      strs([]core.PartType{core.PartText, core.PartImage, core.PartToolResult, core.PartThinking, core.PartDocument}),
	"CostSource":    strs([]core.CostSource{core.CostVendorReported, core.CostPriceTable, core.CostEstimate, core.CostNone, core.CostSubscription}),
	"Role4Key":      strs([]core.Role4Key{core.RoleCall, core.RoleRead, core.RoleChange, core.RoleAdmin}),

	// Each workstream adds its enums under its own slot below, so two branches
	// that each add some merge cleanly.

	// cache:
	"CacheTier": strs([]core.CacheTier{core.TierHot, core.TierWarm, core.TierCold, core.TierNone, core.TierUnknown}),
	"CacheMissCause": strs([]core.CacheMissCause{core.CauseFirstCall, core.CauseExpired, core.CauseInFlight, core.CauseOtherVendor,
		core.CauseOtherReplica, core.CauseBelowMinimum, core.CausePrefixChanged, core.CauseNoCache, core.CauseHit}),
	"CacheAlertType": strs([]core.CacheAlertType{core.AlertBelowPrediction, core.AlertTierChanged, core.AlertPlanChanged,
		core.AlertPlanReverted}),

	// budgets:
	"BudgetDim":    strs(core.BudgetDims),
	"BudgetMetric": strs([]core.BudgetMetric{core.BudgetUSD, core.BudgetTokens, core.BudgetCalls}),
	"BudgetWindow": strs([]core.BudgetWindow{core.BudgetDay, core.BudgetWeek, core.BudgetMonth, core.BudgetTotal}),
	"BudgetMode":   strs([]core.BudgetMode{core.BudgetEnforce, core.BudgetObserve}),
	"BudgetFail":   strs([]core.BudgetFail{core.BudgetFailDefault, core.BudgetFailOpen, core.BudgetFailClosed}),
	"BudgetLevel": strs([]core.BudgetLevel{core.BudgetLevelOK, core.BudgetLevelAlert, core.BudgetLevelExhausted,
		core.BudgetLevelOver, core.BudgetLevelCounting}),
	"BudgetAlertKind": strs([]core.BudgetAlertKind{core.BudgetAlertThreshold, core.BudgetAlertExhausted, core.BudgetAlertOver,
		core.BudgetAlertBlocked, core.BudgetAlertSwitched, core.BudgetAlertForecast, core.BudgetAlertVendorBilling,
		core.BudgetAlertUnbucketed}),

	// rate limits:
	"RateLimitMode":     strs([]core.RateLimitMode{core.RateLimitEnforce, core.RateLimitObserve}),
	"RateLimitNoTenant": strs([]core.RateLimitNoTenant{core.RateLimitSkip, core.RateLimitCount}),
	"RateLimitAt":       strs([]core.RateLimitAt{core.RateLimitAtCall, core.RateLimitAtEntry}),

	// batch:
	"BatchJobState": strs([]core.BatchJobState{core.JobDraft, core.JobRunning, core.JobCanceling, core.JobCompleted, core.JobCanceled}),
	"RowState":      strs([]core.RowState{core.RowQueued, core.RowRunning, core.RowSucceeded, core.RowFailed, core.RowCanceled}),
	"ChunkState": strs([]core.ChunkState{core.ChunkPlanned, core.ChunkSubmitting, core.ChunkRunning, core.ChunkCanceling,
		core.ChunkEnded, core.ChunkFailed, core.ChunkAbandoned}),
	"Escalate": strs([]core.Escalate{core.EscalateNever, core.EscalateAuto}),

	// prompts:

	// evals:
	"DatasetKind":   {core.DatasetCases, core.DatasetLabels},
	"EvalSplit":     {core.SplitDev, core.SplitHoldout, core.SplitAll},
	"CandidateKind": {core.CandidateVariant, core.CandidateStable, core.CandidateSettings, core.CandidateFile, core.CandidateRunner, core.CandidateRecorded, core.CandidateRecordedRun},
	"ScorerType": {core.ScorerRegex, core.ScorerExact, core.ScorerContains, core.ScorerJSONValid, core.ScorerJSONSchema,
		core.ScorerJSONFields, core.ScorerNumeric, core.ScorerLength, core.ScorerJudge, core.ScorerPairwise,
		core.ScorerTraceTools, core.ScorerTraceLoops, core.ScorerTraceLimits},
	"JudgeKind":    {core.JudgeClassify, core.JudgePairwise},
	"RunKind":      {core.RunKindRun, core.RunKindCalibration, core.RunKindBackfill, core.RunKindOnline, core.RunKindRescore, core.RunKindImport, core.RunKindTraceBackfill, core.RunKindTraceOnline},
	"RunStatus":    {core.RunRunning, core.RunPaused, core.RunDone, core.RunStopped, core.RunFailed},
	"RunExecutor":  {core.ExecutorServer, core.ExecutorClient},
	"ResultStatus": {core.ResultOK, core.ResultError, core.ResultReused, core.ResultSkipped},
	"ScoreState":   {core.StateScored, core.StateUnscored, core.StateGraderError},
	"ScoreSource":  {core.ScoreSourceCode, core.ScoreSourceJudge, core.ScoreSourceHuman, core.ScoreSourceFeedback, core.ScoreSourceImported},
	"GateAnswer":   {core.GatePass, core.GateRegression, core.GateUndecided},
	"JudgeStatus":  {core.JudgeUncalibrated, core.JudgeAdvisory, core.JudgeGate},
	"LabelStatus":  {core.LabelPending, core.LabelDone, core.LabelSkipped, core.LabelExpired},

	// ab:
	"ExperimentState": strs([]core.ExperimentState{core.ExperimentDraft, core.ExperimentRunning, core.ExperimentStopped, core.ExperimentConcluded}),
	"UnitKind":        strs([]core.UnitKind{core.UnitUnit, core.UnitTenant, core.UnitEntity, core.UnitCall}),

	// catalog:

	// inbox:
	"InboxKind":  core.InboxKinds,
	"InboxState": core.InboxStates,

	// adapters:

	// observability:
	"GraphMode": core.GraphModes, "GraphEdgeKind": core.GraphEdgeKinds, "EvalSubject": core.EvalSubjects,
	"ToolMatch": core.ToolMatchModes, "TextSide": core.TextSides,

	// tenancy:
	"TenantKeyMode": strs([]core.TenantKeyMode{"", core.KeyModeFallback, core.KeyModeExclusive}),
	"TenantKeyUse":  strs([]core.TenantKeyUse{"", core.TenantKeysUse, core.TenantKeysRequired, core.TenantKeysOff}),
	"PrivacyLevel":  strs([]core.PrivacyLevel{core.PrivacyNone, core.PrivacyAccount, core.PrivacyRequest}),

	// surfaces:
}

func loadDoc(t *testing.T) *openapi3.T {
	t.Helper()
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromFile("openapi.yaml")
	if err != nil {
		t.Fatalf("load openapi.yaml: %v", err)
	}
	if err := doc.Validate(loader.Context); err != nil {
		t.Fatalf("validate openapi.yaml: %v", err)
	}
	return doc
}

func TestOpenAPIIsValid31(t *testing.T) {
	data, err := os.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// yaml.v3 rejects duplicate keys, which kin-openapi would silently merge.
	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		t.Fatalf("parse openapi.yaml: %v", err)
	}
	if v, _ := raw["openapi"].(string); !strings.HasPrefix(v, "3.1.") {
		t.Errorf("openapi version %q, want 3.1.x", v)
	}
	doc := loadDoc(t)
	if !doc.IsOpenAPI31OrLater() {
		t.Error("kin-openapi does not read the file as OpenAPI 3.1")
	}
	if err := doc.Validate(context.Background(), openapi3.EnableSchemaPatternValidation()); err != nil {
		t.Errorf("validate with patterns: %v", err)
	}
}

// TestOpenAPIExportNamesEveryKind: GET /admin/v1/export's description lists the kinds in the order the export writes
// them (core.AllKinds), so it does not fall behind when a kind is added.
func TestOpenAPIExportNamesEveryKind(t *testing.T) {
	doc := loadDoc(t)
	desc := strings.Join(strings.Fields(doc.Paths.Find("/admin/v1/export").Get.Description), " ")
	want := "the kinds " + strings.Join(strs(core.AllKinds), ", ") + ", then by name"
	if !strings.Contains(desc, want) {
		t.Errorf("the export description does not say %q:\n%s", want, desc)
	}
}

func TestOpenAPIRoutes(t *testing.T) {
	doc := loadDoc(t)
	want := map[string]string{}
	for _, r := range routes {
		want[r.method+" "+r.path] = r.role
	}
	got := map[string]string{}
	operationIDs := map[string]bool{}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			key := method + " " + path
			role, _ := op.Extensions["x-bobr-role"].(string)
			got[key] = role
			if op.OperationID == "" {
				t.Errorf("%s has no operationId", key)
			} else if operationIDs[op.OperationID] {
				t.Errorf("%s repeats operationId %s", key, op.OperationID)
			}
			operationIDs[op.OperationID] = true
		}
	}
	for key, role := range want {
		gotRole, ok := got[key]
		if !ok {
			t.Errorf("route %s is missing", key)
		} else if gotRole != role {
			t.Errorf("route %s has x-bobr-role %q, want %q", key, gotRole, role)
		}
	}
	for key := range got {
		if _, ok := want[key]; !ok {
			t.Errorf("route %s is not in the route table", key)
		}
	}
}

func TestOpenAPISchemasMatchCoreJSON(t *testing.T) {
	doc := loadDoc(t)
	for name, v := range coreSchemas {
		ref := doc.Components.Schemas[name]
		if ref == nil || ref.Value == nil {
			t.Errorf("components/schemas has no %s", name)
			continue
		}
		var got []string
		for prop := range ref.Value.Properties {
			got = append(got, prop)
		}
		want := jsonKeys(reflect.TypeOf(v))
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("schema %s properties:\n got  %v\n want %v (JSON tags of core.%s)", name, got, want, name)
		}
	}
}

func TestOpenAPIEnumsMatchCore(t *testing.T) {
	doc := loadDoc(t)
	for name, want := range coreEnums {
		ref := doc.Components.Schemas[name]
		if ref == nil || ref.Value == nil {
			t.Errorf("components/schemas has no %s", name)
			continue
		}
		var got []string
		for _, e := range ref.Value.Enum {
			got = append(got, fmt.Sprint(e))
		}
		slices.Sort(got)
		want = slices.Clone(want)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("enum %s:\n got  %v\n want %v", name, got, want)
		}
	}
}

// The contract's pages, chart types and most charts are the ones core checks.
func TestOpenAPIDashboardMatchesCore(t *testing.T) {
	doc := loadDoc(t)
	enum := func(schema, prop string) []string {
		var out []string
		for _, e := range doc.Components.Schemas[schema].Value.Properties[prop].Value.Enum {
			out = append(out, fmt.Sprint(e))
		}
		return out
	}
	for _, schema := range []string{"View", "ViewInput"} {
		if got := enum(schema, "page"); !slices.Equal(got, core.ViewPages) {
			t.Errorf("%s.page %v, want %v", schema, got, core.ViewPages)
		}
		charts := doc.Components.Schemas[schema].Value.Properties["charts"]
		if charts == nil || charts.Value.MaxItems == nil || *charts.Value.MaxItems != uint64(core.MaxDashboardCharts) {
			t.Errorf("%s.charts must have maxItems %d", schema, core.MaxDashboardCharts)
		}
	}
	if got := enum("DashboardChart", "type"); !slices.Equal(got, core.ChartTypes) {
		t.Errorf("DashboardChart.type %v, want %v", got, core.ChartTypes)
	}
	if got := enum("DashboardChart", "span"); !slices.Equal(got, []string{"1", "2"}) {
		t.Errorf("DashboardChart.span %v, want 1 and 2", got)
	}
	if req := doc.Components.Schemas["ViewInput"].Value.Required; !slices.Equal(req, []string{"page"}) {
		t.Errorf("ViewInput requires %v, want only page: a dashboard sends no query", req)
	}
}

func TestOpenAPIErrorCodes(t *testing.T) {
	doc := loadDoc(t)
	codes := doc.Components.Schemas["Error"].Value.Properties["error"].Value.Properties["code"].Value.Enum
	var got []string
	for _, c := range codes {
		got = append(got, fmt.Sprint(c))
	}
	for _, want := range []string{"unauthorized", "forbidden", "not_found", "invalid", "conflict", "no_change", "internal"} {
		if !slices.Contains(got, want) {
			t.Errorf("error code %s is missing from %v", want, got)
		}
	}
}

func TestOpenAPIHeadersMatchCore(t *testing.T) {
	doc := loadDoc(t)
	requestHeaders := map[string]bool{}
	for _, p := range doc.Components.Parameters {
		if p.Value.In == openapi3.ParameterInHeader {
			requestHeaders[p.Value.Name] = true
		}
	}
	responseHeaders := map[string]bool{}
	for _, item := range doc.Paths.Map() {
		for _, op := range item.Operations() {
			for _, resp := range op.Responses.Map() {
				for name := range resp.Value.Headers {
					responseHeaders[name] = true
				}
			}
		}
	}
	for _, h := range []string{core.HeaderOperation, core.HeaderTenant, core.HeaderEntity, core.HeaderUnit,
		core.HeaderSession, core.HeaderReason, core.HeaderOnBehalf} {
		if !requestHeaders[h] {
			t.Errorf("request header %s is not a parameter in openapi.yaml", h)
		}
	}
	for _, h := range []string{core.HeaderCallID, core.HeaderVendor, core.HeaderModel, core.HeaderVariant,
		core.HeaderCache, core.HeaderCost, core.HeaderFellBack, core.HeaderAttempts, core.HeaderAttemptsTotal,
		core.HeaderError, core.HeaderErrorKind, core.HeaderRateWait, core.HeaderRateLimit} {
		if !responseHeaders[h] {
			t.Errorf("response header %s is on no response in openapi.yaml", h)
		}
	}
}

// TestOpenAPIRouteHeaders checks the request headers each route must list:
// the session on the three chat routes, X-Bobr-Attempts on the call routes, and the audit headers on every write.
func TestOpenAPIRouteHeaders(t *testing.T) {
	doc := loadDoc(t)
	want := map[string][]string{
		"POST /v1/chat/completions":                   {core.HeaderSession},
		"POST /v1/messages":                           {core.HeaderSession},
		"POST /v1/calls":                              {core.HeaderSession},
		"PUT /admin/v1/objects/{kind}/{name}":         {core.HeaderReason, core.HeaderOnBehalf},
		"DELETE /admin/v1/objects/{kind}/{name}":      {core.HeaderReason, core.HeaderOnBehalf},
		"PATCH /admin/v1/objects/{kind}/{name}":       {core.HeaderReason, core.HeaderOnBehalf},
		"POST /admin/v1/objects/{kind}/{name}/revert": {core.HeaderReason, core.HeaderOnBehalf},
		"POST /admin/v1/objects/{kind}/{name}/rename": {core.HeaderReason, core.HeaderOnBehalf},
		"POST /admin/v1/models/{name}/duplicate":      {core.HeaderReason, core.HeaderOnBehalf},
		"POST /admin/v1/models/replace":               {core.HeaderReason, core.HeaderOnBehalf},
		"POST /admin/v1/renames":                      {core.HeaderReason, core.HeaderOnBehalf},
		"POST /admin/v1/changes/{id}/revert":          {core.HeaderReason, core.HeaderOnBehalf},
		"POST /admin/v1/change-sets/{id}/revert":      {core.HeaderReason, core.HeaderOnBehalf},
		"POST /admin/v1/apply":                        {core.HeaderReason, core.HeaderOnBehalf},
		"POST /admin/v1/change-sets":                  {core.HeaderReason, core.HeaderOnBehalf},
		"POST /admin/v1/keys":                         {core.HeaderReason, core.HeaderOnBehalf},
		"DELETE /admin/v1/keys/{id}":                  {core.HeaderReason, core.HeaderOnBehalf},
		"POST /admin/v1/keys/{id}/rename":             {core.HeaderReason, core.HeaderOnBehalf},
		"POST /admin/v1/keys/revoke":                  {core.HeaderReason, core.HeaderOnBehalf},
		"POST /admin/v1/keys/update":                  {core.HeaderReason, core.HeaderOnBehalf},
		"PUT /admin/v1/secrets/{name}":                {core.HeaderReason, core.HeaderOnBehalf},
		"POST /admin/v1/vendors/{name}/key":           {core.HeaderReason, core.HeaderOnBehalf},
	}
	// A call route is one whose success answer carries X-Bobr-Call-Id: it reads X-Bobr-Attempts, and each of its
	// answers that carries the call id lists both attempts headers, but a 499, which nobody reads. A call route
	// added later cannot leave them out.
	calls := 0
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			if !callRoute(op) {
				continue
			}
			calls++
			key := method + " " + path
			want[key] = append(want[key], core.HeaderAttempts)
			for code, resp := range op.Responses.Map() {
				for _, h := range []string{core.HeaderAttempts, core.HeaderAttemptsTotal} {
					if code != "499" && resp.Value.Headers[core.HeaderCallID] != nil && resp.Value.Headers[h] == nil {
						t.Errorf("route %s: answer %s does not list header %s", key, code, h)
					}
				}
			}
		}
	}
	if calls < 11 {
		t.Errorf("found %d call routes, want at least 11", calls)
	}
	for key, headers := range want {
		method, path, _ := strings.Cut(key, " ")
		item := doc.Paths.Value(path)
		if item == nil || item.GetOperation(method) == nil {
			t.Errorf("route %s is missing", key)
			continue
		}
		got := map[string]*openapi3.Parameter{}
		for _, p := range append(item.Parameters, item.GetOperation(method).Parameters...) {
			if p.Value.In == openapi3.ParameterInHeader {
				got[p.Value.Name] = p.Value
			}
		}
		for _, h := range headers {
			p, ok := got[h]
			switch {
			case !ok:
				t.Errorf("route %s does not list header %s", key, h)
			case h == core.HeaderReason && p.Required:
				t.Errorf("route %s requires %s; the note is optional", key, h)
			}
		}
	}
}

// callRoute reports whether op is a call route: a success answer that carries X-Bobr-Call-Id.
func callRoute(op *openapi3.Operation) bool {
	for code, resp := range op.Responses.Map() {
		if strings.HasPrefix(code, "2") && resp.Value.Headers[core.HeaderCallID] != nil {
			return true
		}
	}
	return false
}

// TestOpenAPIDryRun checks that every audited write (a route that takes
// X-Bobr-Reason) has a dry run, that no other route but the A/B and prompt
// archive imports, the eval run start and the rescore has one, and that the
// writes that are not config changes take neither.
func TestOpenAPIDryRun(t *testing.T) {
	doc := loadDoc(t)
	// Writes that take a reason but change no config, so they have no dry run.
	noDryRun := map[string]bool{
		// budgets: a recount counts the ledger again.
		"POST /admin/v1/budgets/{name}/recount": true,
	}
	// Writes that are not config changes, so they take no reason, but have a dry run.
	dryRunOnly := map[string]bool{
		// the A/B archive: history, not config; a client sending a file in batches checks each batch first.
		"POST /admin/v1/ab/archive/import": true,
		// the prompt archive: it appends to the archive, which is not the registry.
		"POST /admin/v1/prompts/archive/import": true,
		// an eval run: not config; a preview shows what the run would test and run before it spends anything.
		"POST /admin/v1/eval/runs": true,
		// a rescore: a run, not config; its preview shows what it would score before it spends anything.
		"POST /admin/v1/eval/runs/{id}/rescore": true,
	}
	audited := 0
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			var reason, dryRun bool
			for _, p := range append(item.Parameters, op.Parameters...) {
				reason = reason || (p.Value.In == openapi3.ParameterInHeader && p.Value.Name == core.HeaderReason)
				dryRun = dryRun || (p.Value.In == openapi3.ParameterInQuery && p.Value.Name == "dry_run")
			}
			if reason != dryRun && !(reason && noDryRun[method+" "+path]) && !(dryRun && dryRunOnly[method+" "+path]) {
				t.Errorf("%s %s: takes %s %v but dry_run %v", method, path, core.HeaderReason, reason, dryRun)
			}
			if reason {
				audited++
			}
		}
	}
	// Object put, patch, delete, revert and rename, the bulk rename, model duplicate and replace, change revert, change set undo, apply, the
	// change set write, key create, revoke and rename, the key batches (revoke many, set the role of many), secret put
	// and delete, and the vendor key rotate.
	// The catalog's: sync, the source write, import, review accept and reject, family move and revert.
	// The cache's: purge and calibrate.
	// The budgets': recount, capacity reset, hold release, bills import, the quotas put.
	// The A/B workstream's: experiment start, ramp, stop, conclude and replay, variant add, set and remove.
	// The prompts': label put and delete, push, and the operation prompt bind.
	// The tenancy's: the tenant key put, patch and delete, the pick put and delete, the tenant data delete and the
	// session scores delete.
	// The batch workstream's: chunk repoll.
	// The evals': dataset put and delete, cases put and delete, cases from calls, dataset revert and rename, and the
	// dataset batches (delete many, set the description of many).
	// The observability workstream's: the trace delete, cases from traces.
	// The upstream workstream's: models added from a vendor's list (its note is optional, but the header is listed).
	// The inbox's: act and act-many (their note is optional, but the header is listed).
	if audited != 68 {
		t.Errorf("%d routes take %s, want 68", audited, core.HeaderReason)
	}
	for _, key := range []string{"POST /admin/v1/projects", "POST /v1/ledger/calls", "POST /admin/v1/ledger/import",
		"POST /admin/v1/budgets/{name}/recount"} {
		method, path, _ := strings.Cut(key, " ")
		op := doc.Paths.Value(path).GetOperation(method)
		if !strings.Contains(op.Description, "no dry run") {
			t.Errorf("%s: the description does not say it has no dry run", key)
		}
	}
}

// TestOpenAPIResolveQueryMatchesResolveInput checks that GET /admin/v1/resolve
// takes every field of core.ResolveInput but the project, which the key gives.
func TestOpenAPIResolveQueryMatchesResolveInput(t *testing.T) {
	doc := loadDoc(t)
	byField := map[string]string{"Operation": "operation", "RequestedModel": "model", "Type": "type",
		"Tenant": "tenant", "Entity": "entity", "UnitKey": "unit", "Variant": "variant", "Fallback": "fallback",
		"Pick": "pick", "Privacy": "privacy"}
	var want []string
	typ := reflect.TypeOf(core.ResolveInput{})
	for i := 0; i < typ.NumField(); i++ {
		name := typ.Field(i).Name
		// The project and the caller come from the key that asks, never the query; a live call always resolves
		// the sync lane; settings come only in a native call's body.
		if name == "Project" || name == "Caller" || name == "Lane" || name == "Override" {
			continue
		}
		param, ok := byField[name]
		if !ok {
			t.Fatalf("core.ResolveInput.%s has no query parameter in this test; add it here and to openapi.yaml", name)
		}
		want = append(want, param)
	}
	var got []string
	for _, p := range doc.Paths.Value("/admin/v1/resolve").Get.Parameters {
		if p.Value.In == openapi3.ParameterInQuery {
			got = append(got, p.Value.Name)
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("resolve query parameters:\n got  %v\n want %v", got, want)
	}
}

// TestOpenAPIChangeWebhook checks the change webhook: a Change body and the signature header.
func TestOpenAPIChangeWebhook(t *testing.T) {
	doc := loadDoc(t)
	item := doc.Webhooks["change"]
	if item == nil || item.Post == nil {
		t.Fatal("webhooks has no change POST")
	}
	op := item.Post
	if op.RequestBody == nil || op.RequestBody.Value.Content["application/json"] == nil ||
		op.RequestBody.Value.Content["application/json"].Schema.Ref != "#/components/schemas/Change" {
		t.Error("the change webhook's body is not a Change")
	}
	var signed bool
	for _, p := range op.Parameters {
		signed = signed || (p.Value.In == openapi3.ParameterInHeader && p.Value.Name == core.HeaderSignature)
	}
	if !signed {
		t.Errorf("the change webhook does not list %s", core.HeaderSignature)
	}
}

// TestOpenAPIMembersPatternMatchesCore checks the members key pattern against
// the Go check, which is authoritative, on keys at each edge of the rules.
func TestOpenAPIMembersPatternMatchesCore(t *testing.T) {
	doc := loadDoc(t)
	pattern := doc.Components.Schemas["SettingsSpec"].Value.Properties["members"].Value.PropertyNames.Value.Pattern
	re, err := regexp.Compile(pattern)
	if err != nil {
		t.Fatal(err)
	}
	label63 := strings.Repeat("a", 63)
	for _, key := range []string{
		"ana@example.com", "@example.com", "bo.b+x@mail.example.org", "a!#$%&'*+/=?^_`{|}~-@example.com",
		"a@x-1.example.com", "a@1.2", "a@" + label63 + ".com", "[a]@example.com",
		"Ana@example.com", "a b@example.com", "a\t@example.com", "a\x7f@example.com", "é@example.com",
		"a@b@example.com", "example.com", "a@localhost", "a@-x.example.com", "a@x-.example.com",
		"a@example..com", "a@.example.com", "a@example.com.", "a@Example.com", "a@exa_mple.com",
		"a@" + label63 + "a.com", "a@é.com", "",
	} {
		spec, err := json.Marshal(map[string]any{"members": map[string]string{key: "read"}})
		if err != nil {
			t.Fatal(err)
		}
		_, decodeErr := core.DecodeSpec(core.KindSettings, spec)
		if goOK, schemaOK := decodeErr == nil, re.MatchString(key); goOK != schemaOK {
			t.Errorf("members key %q: Go accepts %v, the OpenAPI pattern %v", key, goOK, schemaOK)
		}
	}
}

// The contract's pattern for a key's client is the one core checks.
func TestOpenAPIKeyClientPatternMatchesCore(t *testing.T) {
	doc := loadDoc(t)
	for _, schema := range []string{"APIKey", "CreateKeyRequest"} {
		prop := doc.Components.Schemas[schema].Value.Properties["client"]
		if prop == nil || prop.Value == nil {
			t.Errorf("%s has no client", schema)
			continue
		}
		if prop.Value.Pattern != core.KeyClientPattern {
			t.Errorf("%s.client pattern %q, want %q", schema, prop.Value.Pattern, core.KeyClientPattern)
		}
	}
}

// TestOpenAPIVendorErrorRetryAfter checks that the vendor_error answer documents Retry-After.
func TestOpenAPIVendorErrorRetryAfter(t *testing.T) {
	doc := loadDoc(t)
	resp := doc.Components.Responses["VendorFailed"]
	if resp == nil || resp.Value == nil || resp.Value.Headers["Retry-After"] == nil {
		t.Fatal("components/responses/VendorFailed has no Retry-After header")
	}
}

// TestOpenAPIMessagesDoesNotStream: POST /v1/messages refuses "stream": true with 400 until the route streams
// (internal/api TestMessagesStreamRefusedEndToEnd), so the contract promises no stream: no text/event-stream
// answer and no streaming in its summary.
func TestOpenAPIMessagesDoesNotStream(t *testing.T) {
	doc := loadDoc(t)
	op := doc.Paths.Find("/v1/messages").Post
	if strings.Contains(strings.ToLower(op.Summary), "stream") {
		t.Errorf("POST /v1/messages summary %q promises streaming", op.Summary)
	}
	for status, resp := range op.Responses.Map() {
		if resp.Value != nil && resp.Value.Content["text/event-stream"] != nil {
			t.Errorf("POST /v1/messages answer %s documents text/event-stream", status)
		}
	}
}

func jsonKeys(typ reflect.Type) []string {
	var keys []string
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" { // internal: never in the JSON
			continue
		}
		if f.Anonymous && name == "" { // an embedded struct writes its own keys
			keys = append(keys, jsonKeys(f.Type)...)
			continue
		}
		keys = append(keys, name)
	}
	return keys
}

func strs[S ~string](values []S) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = string(v)
	}
	return out
}

func mapKeys[K comparable, V any](m map[K]V) []K {
	keys := make([]K, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}
