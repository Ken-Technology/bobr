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

		{"GET /admin/v1/changes", core.RoleRead, FormatAdmin, a.listChanges},

		{"POST /admin/v1/changes/{id}/revert", core.RoleChange, FormatAdmin, a.revertChange},

		{"GET /admin/v1/export", core.RoleRead, FormatAdmin, a.exportRegistry},

		{"POST /admin/v1/apply", core.RoleChange, FormatAdmin, a.applyRegistry},

		{"GET /admin/v1/keys", core.RoleAdmin, FormatAdmin, a.listKeys},

		{"POST /admin/v1/keys", core.RoleAdmin, FormatAdmin, a.createKey},

		{"DELETE /admin/v1/keys/{id}", core.RoleAdmin, FormatAdmin, a.revokeKey},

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

		{"POST /mcp", core.RoleCall, FormatAdmin, a.mcpPost}, // each tool's route checks its own role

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
	}
}
