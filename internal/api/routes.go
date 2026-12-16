// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// RoleNone marks a route that needs no key.
const RoleNone core.Role4Key = ""

// Route is one route of the API.
type Route struct {
	Pattern string        // a net/http ServeMux pattern: "METHOD /path/{param}"
	Role    core.Role4Key // the lowest role allowed; RoleNone needs no key
	Format  ErrorFormat   // how errors on this route are written, the key check's included
	Handler http.HandlerFunc
}

// Routes is every route in api/openapi.yaml. A blank line parts the routes, so two changes to neighboring routes merge cleanly.
func (a *API) Routes() []Route {
	return []Route{
		{"GET /healthz", RoleNone, FormatAdmin, a.healthz},

		{"GET /admin/v1/status", core.RoleRead, FormatAdmin, a.status},

		{"POST /admin/v1/projects", RoleNone, FormatAdmin, a.createProject},

		{"GET /admin/v1/objects/{kind}", core.RoleRead, FormatAdmin, a.listObjects},

		{"GET /admin/v1/objects/{kind}/{name}", core.RoleRead, FormatAdmin, a.getObject},

		{"PUT /admin/v1/objects/{kind}/{name}", core.RoleChange, FormatAdmin, a.putObject},

		{"DELETE /admin/v1/objects/{kind}/{name}", core.RoleChange, FormatAdmin, a.deleteObject},

		{"PATCH /admin/v1/objects/{kind}/{name}", core.RoleChange, FormatAdmin, a.patchObject},

		{"POST /admin/v1/objects/{kind}/{name}/revert", core.RoleChange, FormatAdmin, a.revertObject},

		{"POST /admin/v1/objects/{kind}/{name}/rename", core.RoleChange, FormatAdmin, a.renameObject},

		{"POST /admin/v1/renames", core.RoleChange, FormatAdmin, a.renameObjects},

		{"POST /admin/v1/models/{name}/duplicate", core.RoleChange, FormatAdmin, a.duplicateModel},

		{"POST /admin/v1/models/replace", core.RoleChange, FormatAdmin, a.replaceModel},

		{"GET /admin/v1/objects/{kind}/{name}/references", core.RoleRead, FormatAdmin, a.objectReferences},

		{"GET /admin/v1/changes", core.RoleRead, FormatAdmin, a.listChanges},

		{"POST /admin/v1/changes/{id}/revert", core.RoleChange, FormatAdmin, a.revertChange},

		{"GET /admin/v1/change-sets", core.RoleRead, FormatAdmin, a.listChangeSets},

		{"POST /admin/v1/change-sets/{id}/revert", core.RoleChange, FormatAdmin, a.revertChangeSet},

		{"PATCH /admin/v1/changes/{id}/origin", core.RoleAdmin, FormatAdmin, a.setChangeOrigin},

		{"GET /admin/v1/export", core.RoleRead, FormatAdmin, a.exportRegistry},

		{"POST /admin/v1/apply", core.RoleChange, FormatAdmin, a.applyRegistry},

		{"POST /admin/v1/change-sets", core.RoleChange, FormatAdmin, a.writeChangeSet},

		{"GET /admin/v1/change-sets/{id}", core.RoleRead, FormatAdmin, a.getChangeSet},

		{"GET /admin/v1/keys", core.RoleAdmin, FormatAdmin, a.listKeys},

		{"POST /admin/v1/keys", core.RoleAdmin, FormatAdmin, a.createKey},

		{"DELETE /admin/v1/keys/{id}", core.RoleAdmin, FormatAdmin, a.revokeKey},

		{"POST /admin/v1/keys/{id}/rename", core.RoleAdmin, FormatAdmin, a.renameKey},

		{"POST /admin/v1/keys/revoke", core.RoleAdmin, FormatAdmin, a.revokeKeys},

		{"POST /admin/v1/keys/update", core.RoleAdmin, FormatAdmin, a.updateKeys},

		{"PUT /admin/v1/secrets/{name}", core.RoleAdmin, FormatAdmin, a.putSecret},

		{"GET /admin/v1/secrets", core.RoleAdmin, FormatAdmin, a.listSecrets},

		{"DELETE /admin/v1/secrets/{name}", core.RoleAdmin, FormatAdmin, a.deleteSecret},

		{"GET /admin/v1/calls", core.RoleRead, FormatAdmin, a.listCalls},

		{"GET /admin/v1/calls/{id}", core.RoleRead, FormatAdmin, a.getCall},

		{"GET /admin/v1/calls/{id}/capture", core.RoleRead, FormatAdmin, a.getCapture},

		{"GET /admin/v1/spend", core.RoleRead, FormatAdmin, a.getSpend},

		{"GET /admin/v1/resolve", core.RoleCall, FormatAdmin, a.resolve},

		{"GET /admin/v1/me", core.RoleRead, FormatAdmin, a.me},

		{"POST /admin/v1/ledger/import", core.RoleAdmin, FormatAdmin, a.importCalls},

		// prompts: the prompt routes, each on a stub until the task that builds it.

		{"GET /admin/v1/prompts", core.RoleRead, FormatAdmin, a.listPrompts},

		{"GET /admin/v1/prompt-variables", core.RoleRead, FormatAdmin, a.listPromptVariables},

		{"GET /admin/v1/prompts/{name}", core.RoleRead, FormatAdmin, a.getPrompt},

		{"GET /admin/v1/prompts/{name}/versions", core.RoleRead, FormatAdmin, a.listPromptVersions},

		{"GET /admin/v1/prompts/{name}/diff", core.RoleRead, FormatAdmin, a.diffPrompt},

		{"GET /admin/v1/prompts/{name}/stats", core.RoleRead, FormatAdmin, a.getPromptStats},

		{"PUT /admin/v1/prompts/{name}/labels/{label}", core.RoleChange, FormatAdmin, a.setPromptLabel},

		{"DELETE /admin/v1/prompts/{name}/labels/{label}", core.RoleChange, FormatAdmin, a.deletePromptLabel},

		{"POST /admin/v1/prompts/{name}/check", core.RoleRead, FormatAdmin, a.checkPrompt},

		{"POST /admin/v1/prompts/render", core.RoleRead, FormatAdmin, a.renderPrompt},

		{"POST /admin/v1/prompts/push", core.RoleChange, FormatAdmin, a.pushPrompts},

		{"POST /admin/v1/prompts/archive/import", core.RoleAdmin, FormatAdmin, a.importPromptArchive},

		{"GET /admin/v1/prompts/archive", core.RoleRead, FormatAdmin, a.listPromptArchive},

		{"GET /admin/v1/prompts/archive/{name}/versions", core.RoleRead, FormatAdmin, a.listArchivedPromptVersions},

		{"PUT /admin/v1/operations/{name}/prompt", core.RoleChange, FormatAdmin, a.bindPrompt},

		{"POST /admin/v1/playground/runs", core.RoleChange, FormatAdmin, a.createPlaygroundRun},

		{"GET /v1/prompts/{name}", core.RoleCall, FormatAdmin, a.fetchPrompt},

		{"GET /v1/prompts", core.RoleCall, FormatAdmin, a.fetchPrompts},

		{"GET /api/public/v2/prompts/{name}", core.RoleCall, FormatLangfuse, a.langfuseGetPrompt},

		{"GET /api/public/v2/prompts", core.RoleCall, FormatLangfuse, a.langfuseListPrompts},

		{"GET /auth/login", RoleNone, FormatAdmin, a.authLogin},

		{"GET /auth/callback", RoleNone, FormatAdmin, a.authCallback},

		{"POST /auth/logout", RoleNone, FormatAdmin, a.authLogout},

		{"POST /v1/chat/completions", core.RoleCall, FormatOpenAI, a.chatCompletions},

		{"POST /v1/embeddings", core.RoleCall, FormatOpenAI, a.embeddings},

		{"POST /v1/rerank", core.RoleCall, FormatAdmin, a.rerank},

		{"POST /v2/rerank", core.RoleCall, FormatAdmin, a.cohereRerank},

		{"GET /v1/models", core.RoleCall, FormatOpenAI, a.listModels},

		{"POST /v1/messages", core.RoleCall, FormatAnthropic, a.messages},

		{"POST /v1/calls", core.RoleCall, FormatAdmin, a.nativeCall},

		{"POST /v1/ledger/calls", core.RoleCall, FormatAdmin, a.ingestCalls},

		// adapters: each route's task replaces its stub in its own file.
		{"POST /v1/evaluations", core.RoleCall, FormatAdmin, a.evaluations},

		{"POST /v1/audio/transcriptions", core.RoleCall, FormatOpenAI, a.audioTranscriptions},

		{"POST /v1/audio/speech", core.RoleCall, FormatOpenAI, a.audioSpeech},

		{realtimePattern, core.RoleCall, FormatAdmin, a.realtime},

		{"POST /v1/ocr", core.RoleCall, FormatOpenAI, a.ocr},

		{"POST /v1/images/generations", core.RoleCall, FormatOpenAI, a.imageGenerations},

		{"POST /v1/images/edits", core.RoleCall, FormatOpenAI, a.imageEdits},

		{"GET /admin/v1/calls/{id}/verdicts", core.RoleRead, FormatAdmin, a.callVerdicts},

		{"POST /admin/v1/vendors/{name}/test", core.RoleAdmin, FormatAdmin, a.vendorTest},
		{"POST /admin/v1/vendors/{name}/key", core.RoleAdmin, FormatAdmin, a.rotateVendorKey},

		{"GET /admin/v1/adapters", core.RoleRead, FormatAdmin, a.listAdapters},
		{"GET /admin/v1/thinking/levels", core.RoleRead, FormatAdmin, a.listThinkingLevels},

		{"GET /admin/v1/presets", core.RoleRead, FormatAdmin, a.listPresets},

		{"GET /admin/v1/verdicts/drift", core.RoleRead, FormatAdmin, a.verdictDrift},

		// ab: the experiment routes.

		{"GET /admin/v1/experiments", core.RoleRead, FormatAdmin, a.listExperiments},

		{"GET /admin/v1/experiments/{name}", core.RoleRead, FormatAdmin, a.getExperiment},

		{"POST /admin/v1/experiments/{name}/start", core.RoleChange, FormatAdmin, a.startExperiment},

		{"POST /admin/v1/experiments/{name}/ramp", core.RoleChange, FormatAdmin, a.rampExperiment},

		{"POST /admin/v1/experiments/{name}/stop", core.RoleChange, FormatAdmin, a.stopExperiment},

		{"POST /admin/v1/experiments/{name}/conclude", core.RoleChange, FormatAdmin, a.concludeExperiment},

		{"GET /admin/v1/experiments/{name}/report", core.RoleRead, FormatAdmin, a.getExperimentReport},

		{"GET /admin/v1/experiments/{name}/history", core.RoleRead, FormatAdmin, a.getExperimentHistory},

		{"POST /admin/v1/experiments/{name}/replay", core.RoleChange, FormatAdmin, a.replayExperiment},

		{"GET /admin/v1/operations/{name}/plan", core.RoleRead, FormatAdmin, a.planExperiment},

		{"POST /admin/v1/operations/{name}/variants", core.RoleChange, FormatAdmin, a.addVariant},

		{"PATCH /admin/v1/operations/{name}/variants/{variant}", core.RoleChange, FormatAdmin, a.setVariant},

		{"DELETE /admin/v1/operations/{name}/variants/{variant}", core.RoleChange, FormatAdmin, a.removeVariant},

		{"POST /v1/outcomes", core.RoleCall, FormatAdmin, a.postOutcomes},

		{"GET /admin/v1/outcomes", core.RoleRead, FormatAdmin, a.listOutcomes},

		{"POST /admin/v1/ab/archive/import", core.RoleAdmin, FormatAdmin, a.importABArchive},

		{"GET /admin/v1/ab/archive", core.RoleRead, FormatAdmin, a.listABArchive},

		{"GET /admin/v1/ab/archive/{name}", core.RoleRead, FormatAdmin, a.getABArchive},

		// tenancy: the tenancy workstream's routes; each handler checks the rest of who may use it.
		{"PUT /admin/v1/tenants/{tenant}/keys/{vendor}", core.RoleCall, FormatAdmin, a.putTenantKey},

		{"PATCH /admin/v1/tenants/{tenant}/keys/{vendor}", core.RoleCall, FormatAdmin, a.patchTenantKey},

		{"DELETE /admin/v1/tenants/{tenant}/keys/{vendor}", core.RoleCall, FormatAdmin, a.deleteTenantKey},

		{"GET /admin/v1/tenants/{tenant}/keys", core.RoleCall, FormatAdmin, a.listTenantKeys},

		{"DELETE /admin/v1/tenants/{tenant}/data", core.RoleAdmin, FormatAdmin, a.deleteTenantData},

		{"DELETE /admin/v1/tenants/{tenant}/sessions/{session}/scores", core.RoleAdmin, FormatAdmin, a.deleteSessionScores},

		{"GET /admin/v1/tenant-keys", core.RoleRead, FormatAdmin, a.listProjectTenantKeys},

		{"PUT /admin/v1/picks", core.RoleCall, FormatAdmin, a.putPick},

		{"DELETE /admin/v1/picks", core.RoleCall, FormatAdmin, a.deletePick},

		{"GET /admin/v1/picks", core.RoleCall, FormatAdmin, a.listPicks},

		{"GET /admin/v1/privacy/check", core.RoleRead, FormatAdmin, a.privacyCheck},

		// observability: spans, analytics, alerts and metrics.
		{"POST /otlp/v1/traces", core.RoleCall, FormatAdmin, a.otlpTraces},

		{"POST /admin/v1/query", core.RoleRead, FormatAdmin, a.postQuery},

		{"GET /admin/v1/views", core.RoleRead, FormatAdmin, a.listViews},

		{"GET /admin/v1/views/{name}", core.RoleRead, FormatAdmin, a.getView},

		{"PUT /admin/v1/views/{name}", core.RoleRead, FormatAdmin, a.putView},

		{"DELETE /admin/v1/views/{name}", core.RoleRead, FormatAdmin, a.deleteView},

		{"GET /admin/v1/alerts", core.RoleRead, FormatAdmin, a.listAlerts},

		{"GET /admin/v1/alerts/{name}/events", core.RoleRead, FormatAdmin, a.listAlertEvents},

		{"POST /admin/v1/channels/{name}/test", core.RoleAdmin, FormatAdmin, a.testChannel},

		{"GET /admin/v1/otel/status", core.RoleRead, FormatAdmin, a.otelStatus},

		{"POST /admin/v1/otel/exporters/{name}/test", core.RoleAdmin, FormatAdmin, a.testExporter},

		{"POST /admin/v1/otel/replay", core.RoleAdmin, FormatAdmin, a.otelReplay},

		{"POST /admin/v1/analytics/rebuild", core.RoleAdmin, FormatAdmin, a.rebuildAnalytics},

		{"GET /metrics", core.RoleRead, FormatAdmin, a.serveMetrics},

		// evals: the eval routes.
		{"GET /admin/v1/eval/datasets", core.RoleRead, FormatAdmin, a.listDatasets},
		{"PUT /admin/v1/eval/datasets/{name}", core.RoleChange, FormatAdmin, a.putDataset},
		{"GET /admin/v1/eval/datasets/{name}", core.RoleRead, FormatAdmin, a.getDataset},
		{"DELETE /admin/v1/eval/datasets/{name}", core.RoleChange, FormatAdmin, a.deleteDataset},
		{"GET /admin/v1/eval/datasets/{name}/cases", core.RoleRead, FormatAdmin, a.listCases},
		{"POST /admin/v1/eval/datasets/{name}/cases", core.RoleChange, FormatAdmin, a.putCases},
		{"DELETE /admin/v1/eval/datasets/{name}/cases/{case}", core.RoleChange, FormatAdmin, a.deleteCase},
		{"POST /admin/v1/eval/datasets/{name}/from-calls", core.RoleChange, FormatAdmin, a.addCasesFromCalls},
		{"POST /admin/v1/eval/datasets/{name}/revert", core.RoleChange, FormatAdmin, a.revertDataset},
		{"POST /admin/v1/eval/datasets/{name}/rename", core.RoleChange, FormatAdmin, a.renameDataset},
		{"POST /admin/v1/eval/datasets/delete", core.RoleChange, FormatAdmin, a.deleteDatasets},
		{"POST /admin/v1/eval/datasets/update", core.RoleChange, FormatAdmin, a.updateDatasets},
		{"GET /admin/v1/eval/runs", core.RoleRead, FormatAdmin, a.listRuns},
		{"POST /admin/v1/eval/runs", core.RoleChange, FormatAdmin, a.startRun},
		{"GET /admin/v1/eval/runs/{id}", core.RoleRead, FormatAdmin, a.getRun},
		{"POST /admin/v1/eval/runs/{id}/stop", core.RoleChange, FormatAdmin, a.stopRun},
		{"GET /admin/v1/eval/runs/{id}/results", core.RoleRead, FormatAdmin, a.listResults},
		{"GET /admin/v1/eval/runs/{id}/results/{case}", core.RoleRead, FormatAdmin, a.explainResult},
		{"GET /admin/v1/eval/runs/{id}/cases", core.RoleRead, FormatAdmin, a.listRunCases},
		{"GET /admin/v1/eval/runs/{id}/diff", core.RoleRead, FormatAdmin, a.diffRun},
		{"GET /admin/v1/eval/runs/{id}/gate", core.RoleRead, FormatAdmin, a.gateRun},
		{"GET /admin/v1/eval/runs/{id}/checks", core.RoleRead, FormatAdmin, a.runChecks},
		{"POST /admin/v1/eval/runs/{id}/rescore", core.RoleChange, FormatAdmin, a.rescoreRun},
		{"POST /admin/v1/eval/runs/{id}/results", core.RoleChange, FormatAdmin, a.postResults},
		{"POST /admin/v1/eval/runs/{id}/finish", core.RoleChange, FormatAdmin, a.finishRun},
		{"GET /admin/v1/eval/runs/{id}/export", core.RoleRead, FormatAdmin, a.exportRun},
		{"POST /admin/v1/eval/import", core.RoleChange, FormatAdmin, a.importResults},
		{"POST /admin/v1/eval/labels/import", core.RoleAdmin, FormatAdmin, a.importLabels},
		{"POST /admin/v1/eval/import/langfuse", core.RoleAdmin, FormatAdmin, a.importLangfuse},
		{"GET /admin/v1/eval/judges/{name}", core.RoleRead, FormatAdmin, a.getJudge},
		{"GET /admin/v1/eval/judges/{name}/calibration", core.RoleRead, FormatAdmin, a.getCalibration},
		{"GET /admin/v1/eval/judges/{name}/verdicts", core.RoleRead, FormatAdmin, a.listJudgeVerdicts},
		{"POST /admin/v1/eval/judges/{name}/calibrate", core.RoleChange, FormatAdmin, a.calibrateJudge},
		{"GET /admin/v1/eval/judges/{name}/disagreements", core.RoleRead, FormatAdmin, a.listJudgeDisagreements},
		{"GET /admin/v1/eval/labels", core.RoleRead, FormatAdmin, a.listLabelQueues},
		{"POST /admin/v1/eval/labels/enqueue", core.RoleChange, FormatAdmin, a.enqueueLabels},
		{"POST /admin/v1/eval/labels/next", core.RoleChange, FormatAdmin, a.nextLabel},
		{"POST /admin/v1/eval/labels/{item}/submit", core.RoleChange, FormatAdmin, a.submitLabel},
		{"POST /admin/v1/eval/labels/{item}/skip", core.RoleChange, FormatAdmin, a.skipLabel},
		{"POST /v1/scores", core.RoleCall, FormatAdmin, a.postScores},
		{"DELETE /v1/scores/{id}", core.RoleCall, FormatAdmin, a.deleteScore},
		{"DELETE /v1/scores", core.RoleCall, FormatAdmin, a.deleteScoreByExternalID},
		{"GET /admin/v1/calls/{id}/scores", core.RoleRead, FormatAdmin, a.listCallScores},

		// observability: agent traces.
		{"GET /admin/v1/traces", core.RoleRead, FormatAdmin, a.listTraces},

		{"GET /admin/v1/traces/{trace_id}", core.RoleRead, FormatAdmin, a.getTrace},

		{"GET /admin/v1/traces/{trace_id}/spans/{span_id}", core.RoleRead, FormatAdmin, a.getSpan},

		{"GET /admin/v1/traces/{trace_id}/otlp", core.RoleRead, FormatAdmin, a.getTraceOTLP},

		{"GET /admin/v1/traces/{trace_id}/scores", core.RoleRead, FormatAdmin, a.listTraceScores},

		{"POST /admin/v1/traces/send", core.RoleAdmin, FormatAdmin, a.sendTraces},

		{"DELETE /admin/v1/traces/{trace_id}", core.RoleAdmin, FormatAdmin, a.deleteTrace},

		{"POST /admin/v1/traces/delete", core.RoleAdmin, FormatAdmin, a.deleteTraces},

		{"GET /admin/v1/sessions", core.RoleRead, FormatAdmin, a.listSessions},

		{"GET /admin/v1/sessions/{session_id}", core.RoleRead, FormatAdmin, a.getSession},

		{"GET /admin/v1/sessions/{session_id}/scores", core.RoleRead, FormatAdmin, a.listSessionScores},

		{"GET /admin/v1/users", core.RoleRead, FormatAdmin, a.listUsers},

		{"GET /admin/v1/users/{user_id}", core.RoleRead, FormatAdmin, a.getUser},

		{"GET /admin/v1/comments", core.RoleRead, FormatAdmin, a.listComments},

		{"POST /admin/v1/comments", core.RoleChange, FormatAdmin, a.postComment},

		{"DELETE /admin/v1/comments/{id}", core.RoleChange, FormatAdmin, a.deleteComment}, // own comments; admin deletes any (task 51)

		{"GET /admin/v1/media/{id}", core.RoleRead, FormatAdmin, a.getMedia},

		{"POST /api/public/otel/v1/traces", core.RoleCall, FormatLangfuse, a.langfuseOTLP},

		{"GET /api/public/projects", core.RoleCall, FormatLangfuse, a.langfuseProjects},

		{"POST /api/public/scores", core.RoleCall, FormatLangfuse, a.langfuseScores},

		{"POST /api/public/ingestion", core.RoleCall, FormatLangfuse, a.langfuseIngestion},

		{"POST /api/public/media", core.RoleCall, FormatLangfuse, a.langfuseMediaStart},

		{"PUT /api/public/media/{id}/upload", RoleNone, FormatLangfuse, a.langfuseMediaUpload}, // no key: a signed token (task 53)

		{"PATCH /api/public/media/{id}", core.RoleCall, FormatLangfuse, a.langfuseMediaPatch},

		// observability: agent traces, part 2 (graph, trace datasets, Langfuse reads).
		{"GET /admin/v1/traces/{trace_id}/graph", core.RoleRead, FormatAdmin, a.getTraceGraph},

		{"POST /admin/v1/eval/datasets/{name}/from-traces", core.RoleChange, FormatAdmin, a.addCasesFromTraces},

		{"GET /api/public/traces", core.RoleRead, FormatLangfuse, a.langfuseListTraces},

		{"GET /api/public/traces/{traceId}", core.RoleRead, FormatLangfuse, a.langfuseGetTrace},

		{"GET /api/public/observations", core.RoleRead, FormatLangfuse, a.langfuseListObservations},

		{"GET /api/public/observations/{observationId}", core.RoleRead, FormatLangfuse, a.langfuseGetObservation},

		{"GET /api/public/sessions", core.RoleRead, FormatLangfuse, a.langfuseListSessions},

		{"GET /api/public/sessions/{sessionId}", core.RoleRead, FormatLangfuse, a.langfuseGetSession},

		{"GET /api/public/scores", core.RoleRead, FormatLangfuse, a.langfuseListScores},

		{"GET /api/public/v2/scores", core.RoleRead, FormatLangfuse, a.langfuseListScores},

		{"GET /api/public/v2/observations", core.RoleRead, FormatLangfuse, a.langfuseListObservationsV2},

		{"GET /api/public/v3/scores", core.RoleRead, FormatLangfuse, a.langfuseListScoresV3},

		{"POST /mcp", core.RoleCall, FormatAdmin, a.mcpPost}, // each tool's route checks its own role

		// budgets: the budgets workstream's routes; each handler is in its owner's file in internal/api.
		{"GET /admin/v1/budgets", core.RoleRead, FormatAdmin, a.listBudgets},

		{"GET /admin/v1/budgets/{name}", core.RoleRead, FormatAdmin, a.getBudget},

		{"GET /admin/v1/budgets/{name}/explain", core.RoleRead, FormatAdmin, a.explainBudget},

		{"POST /admin/v1/budgets/{name}/recount", core.RoleAdmin, FormatAdmin, a.recountBudget},

		{"POST /admin/v1/budget-preview", core.RoleRead, FormatAdmin, a.previewBudget},

		{"GET /admin/v1/budget-check", core.RoleCall, FormatAdmin, a.checkBudgets},

		{"GET /admin/v1/budget-alerts", core.RoleRead, FormatAdmin, a.listBudgetAlerts},

		{"GET /admin/v1/quotas", core.RoleRead, FormatAdmin, a.listQuotas},

		{"PUT /admin/v1/quotas", core.RoleAdmin, FormatAdmin, a.putQuotas},

		{"GET /admin/v1/capacity", core.RoleRead, FormatAdmin, a.listCapacity},

		{"POST /admin/v1/capacity/reset", core.RoleAdmin, FormatAdmin, a.resetCapacity},

		{"POST /admin/v1/capacity/release", core.RoleAdmin, FormatAdmin, a.releaseHold},

		{"PUT /admin/v1/bills", core.RoleAdmin, FormatAdmin, a.putBills},

		{"GET /admin/v1/bills/reconcile", core.RoleRead, FormatAdmin, a.reconcileBills},

		// catalog: the catalog workstream's routes; each handler is in internal/api/catalog_<part>.go.
		{"POST /admin/v1/catalog/sync", core.RoleChange, FormatAdmin, a.catalogSync},

		{"GET /admin/v1/catalog/sources", core.RoleRead, FormatAdmin, a.catalogSources},

		{"PUT /admin/v1/catalog/sources/{name}", core.RoleAdmin, FormatAdmin, a.putCatalogSource},

		{"GET /admin/v1/catalog/models", core.RoleRead, FormatAdmin, a.catalogModels},

		{"GET /admin/v1/catalog/models/{lab}/{model}", core.RoleRead, FormatAdmin, a.catalogModel},

		{"GET /admin/v1/catalog/families/{lab}/{line}", core.RoleRead, FormatAdmin, a.catalogFamily},

		{"GET /admin/v1/catalog/listings", core.RoleRead, FormatAdmin, a.catalogListings},

		{"GET /admin/v1/families/{name}/status", core.RoleRead, FormatAdmin, a.familyStatus},

		{"GET /admin/v1/families/{name}/moves", core.RoleRead, FormatAdmin, a.familyMoves},

		{"GET /admin/v1/catalog/estimate", core.RoleRead, FormatAdmin, a.catalogEstimate},

		{"GET /admin/v1/notices", core.RoleRead, FormatAdmin, a.listNotices},

		{"GET /admin/v1/notices/{id}", core.RoleRead, FormatAdmin, a.getNotice},

		{"GET /admin/v1/catalog/review", core.RoleRead, FormatAdmin, a.catalogReview},

		{"POST /admin/v1/catalog/review/{id}/accept", core.RoleAdmin, FormatAdmin, a.acceptReview},

		{"POST /admin/v1/catalog/review/{id}/reject", core.RoleChange, FormatAdmin, a.rejectReview},

		{"GET /admin/v1/catalog/runs", core.RoleRead, FormatAdmin, a.catalogRuns},

		{"GET /admin/v1/catalog/status", core.RoleRead, FormatAdmin, a.catalogStatus},

		{"GET /admin/v1/catalog/runs/{id}", core.RoleRead, FormatAdmin, a.catalogRun},

		{"GET /admin/v1/catalog/diff", core.RoleRead, FormatAdmin, a.catalogDiff},

		{"POST /admin/v1/families/{name}/move", core.RoleChange, FormatAdmin, a.moveFamily},

		{"POST /admin/v1/families/{name}/revert", core.RoleChange, FormatAdmin, a.revertFamily},

		{"GET /admin/v1/catalog/retiring", core.RoleRead, FormatAdmin, a.catalogRetiring},

		{"GET /admin/v1/catalog/drift", core.RoleRead, FormatAdmin, a.catalogDrift},

		{"POST /admin/v1/catalog/models/{lab}/{model}/import", core.RoleChange, FormatAdmin, a.importCatalogModel},

		// upstream: what a vendor lists, models added from it, each model's upstream state, the stats and each vendor's
		// last change seen; handlers in internal/api/upstream.go and upstream_state.go.
		{"GET /admin/v1/upstream/vendors/{name}/models", core.RoleRead, FormatAdmin, a.upstreamVendorModels},

		{"POST /admin/v1/upstream/vendors/{name}/models", core.RoleChange, FormatAdmin, a.addVendorModels},

		{"GET /admin/v1/upstream/models", core.RoleRead, FormatAdmin, a.upstreamModels},

		{"GET /admin/v1/upstream/stats", core.RoleRead, FormatAdmin, a.upstreamStats},

		{"GET /admin/v1/upstream/vendors", core.RoleRead, FormatAdmin, a.upstreamVendors},

		// inbox: what needs a person's decision; the handlers are in internal/api/inbox.go and inbox_act.go.
		{"GET /admin/v1/inbox", core.RoleRead, FormatAdmin, a.listInbox},

		{"POST /admin/v1/inbox/dismiss", core.RoleChange, FormatAdmin, a.dismissInbox},

		{"POST /admin/v1/inbox/act", core.RoleChange, FormatAdmin, a.actInbox},

		{"POST /admin/v1/inbox/act-many", core.RoleChange, FormatAdmin, a.actInboxMany},

		// thinking: the settings whose model lacks their thinking level; the handler is in
		// internal/api/thinking_mismatches.go.
		{"GET /admin/v1/thinking/mismatches", core.RoleRead, FormatAdmin, a.listThinkingMismatches},

		// cache: the response cache and cache prediction.
		{"GET /admin/v1/cache/stats", core.RoleRead, FormatAdmin, a.cacheStats},

		{"POST /admin/v1/cache/purge", core.RoleChange, FormatAdmin, a.cachePurge},

		{"GET /admin/v1/cache/report", core.RoleRead, FormatAdmin, a.cacheReport},

		{"POST /admin/v1/cache/refresh", core.RoleChange, FormatAdmin, a.cacheRefresh},

		{"POST /admin/v1/cache/simulate", core.RoleRead, FormatAdmin, a.cacheSimulate},

		{"GET /admin/v1/cache/plans", core.RoleRead, FormatAdmin, a.cachePlans},

		{"GET /admin/v1/cache/plans/history", core.RoleRead, FormatAdmin, a.cachePlanHistory},

		{"POST /admin/v1/cache/plans/compute", core.RoleChange, FormatAdmin, a.cachePlansCompute},

		{"GET /admin/v1/cache/calibrations", core.RoleRead, FormatAdmin, a.cacheCalibrations},

		{"POST /admin/v1/cache/calibrate", core.RoleChange, FormatAdmin, a.cacheCalibrate},

		{"POST /admin/v1/cache/predict", core.RoleRead, FormatAdmin, a.cachePredict},

		{"GET /admin/v1/calls/{id}/cache", core.RoleRead, FormatAdmin, a.callCache},

		{"GET /admin/v1/cache/alerts", core.RoleRead, FormatAdmin, a.cacheAlerts},

		// batch: the batch workstream's routes; each handler is in internal/api/batch_<part>.go.
		{"POST /v1/batch/jobs", core.RoleCall, FormatAdmin, a.createBatchJob},

		{"GET /v1/batch/jobs", core.RoleCall, FormatAdmin, a.listBatchJobs},

		{"GET /v1/batch/jobs/{id}", core.RoleCall, FormatAdmin, a.getBatchJob},

		{"POST /v1/batch/jobs/{id}/rows", core.RoleCall, FormatAdmin, a.addBatchRows},

		{"POST /v1/batch/jobs/{id}/start", core.RoleCall, FormatAdmin, a.startBatchJob},

		{"POST /v1/batch/jobs/{id}/close", core.RoleCall, FormatAdmin, a.closeBatchJob},

		{"POST /v1/batch/jobs/{id}/cancel", core.RoleCall, FormatAdmin, a.cancelBatchJob},

		{"GET /v1/batch/jobs/{id}/results", core.RoleCall, FormatAdmin, a.batchJobResults},

		{"POST /v1/batch/plan", core.RoleCall, FormatAdmin, a.planBatch},

		{"GET /admin/v1/batch/jobs", core.RoleRead, FormatAdmin, a.listBatchJobsAdmin},

		{"GET /admin/v1/batch/jobs/{id}", core.RoleRead, FormatAdmin, a.getBatchJob},

		{"GET /admin/v1/batch/jobs/{id}/explain", core.RoleRead, FormatAdmin, a.explainBatchJob},

		{"GET /admin/v1/batch/targets", core.RoleRead, FormatAdmin, a.batchTargets},

		{"POST /admin/v1/batch/chunks/{id}/repoll", core.RoleChange, FormatAdmin, a.repollBatchChunk},

		{"POST /v1/files", core.RoleCall, FormatOpenAI, a.uploadFile},

		{"GET /v1/files/{id}", core.RoleCall, FormatOpenAI, a.getFile},

		{"GET /v1/files/{id}/content", core.RoleCall, FormatOpenAI, a.getFileContent},

		{"DELETE /v1/files/{id}", core.RoleCall, FormatOpenAI, a.deleteFile},

		{"POST /v1/batches", core.RoleCall, FormatOpenAI, a.createBatch},

		{"GET /v1/batches", core.RoleCall, FormatOpenAI, a.listBatches},

		{"GET /v1/batches/{id}", core.RoleCall, FormatOpenAI, a.getBatch},

		{"POST /v1/batches/{id}/cancel", core.RoleCall, FormatOpenAI, a.cancelBatch},

		// surfaces: the skills routes; the handlers are in internal/api/skills.go.
		{"GET /admin/v1/skills", core.RoleRead, FormatAdmin, a.listSkills},

		{"GET /admin/v1/skills/{name}", core.RoleRead, FormatAdmin, a.getSkill},
	}
}
