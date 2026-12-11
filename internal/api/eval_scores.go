// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"math"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Scores on calls: an app's own scores and feedback on its calls (POST /v1/scores), stored with source
// feedback, and every score on one call (GET /admin/v1/calls/{id}/scores). A comment is sealed at rest,
// never logged, and dropped when the call may be sensitive.

const (
	scoresMaxBody    = 1 << 20 // POST /v1/scores
	scoresMaxRows    = 100     // scores per POST /v1/scores
	scoreMaxComment  = 1000    // runes
	scoreMaxExternal = 256     // bytes
	// scoresFlushWait bounds how long POST /v1/scores waits for the ledger to write the calls its
	// comments are on.
	scoresFlushWait = 2 * time.Second
)

// scoreInput is one score of POST /v1/scores, as the OpenAPI file's ScoreInput. It names one target:
// a call, a trace (with or without a span of it) or a session.
type scoreInput struct {
	CallID     string   `json:"call_id"`
	TraceID    string   `json:"trace_id,omitempty"`
	SpanID     string   `json:"span_id,omitempty"`
	SessionID  string   `json:"session_id,omitempty"`
	Name       string   `json:"name"`
	Value      *float64 `json:"value"`
	Choice     *string  `json:"choice"`
	Comment    string   `json:"comment"`
	ExternalID string   `json:"external_id"`
}

// check answers the first problem of s as text that names the field and never its value, or "".
func (s scoreInput) check() string {
	switch {
	case s.CallID != "" && !core.ValidID(s.CallID):
		return "call_id must be a call id (a UUID)"
	case !core.ValidName(s.Name):
		return "name must be 1 to 128 of a-z, 0-9, '.', '_' and '-'"
	case s.Value != nil && s.Choice != nil:
		return "set value or choice, not both"
	case s.Value == nil && s.Choice == nil:
		return "set value or choice"
	case s.Value != nil && (math.IsNaN(*s.Value) || math.IsInf(*s.Value, 0)):
		return "value must be a finite number"
	case s.Choice != nil && !core.ValidName(*s.Choice):
		return "choice must be 1 to 128 of a-z, 0-9, '.', '_' and '-'"
	case utf8.RuneCountInString(s.Comment) > scoreMaxComment:
		return fmt.Sprintf("comment must be at most %d characters", scoreMaxComment)
	case !plainText(s.ExternalID, scoreMaxExternal):
		return fmt.Sprintf("external_id must be at most %d bytes of plain text", scoreMaxExternal)
	}
	return ""
}

// postScores answers POST /v1/scores: stores an app's scores on its calls, traces, spans and sessions in
// the key's project, each with source feedback and state scored. Every score is checked before any is
// stored. A score whose external id the project already holds replaces it. The answer is each score as
// stored, in request order.
func (a *API) postScores(w http.ResponseWriter, r *http.Request) {
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	var body struct {
		Scores []scoreInput `json:"scores"`
	}
	if err := readJSON(w, r, scoresMaxBody, &body); err != nil {
		bad(err.Error())
		return
	}
	switch {
	case len(body.Scores) == 0:
		bad("scores is empty")
		return
	case len(body.Scores) > scoresMaxRows:
		bad(fmt.Sprintf("at most %d scores per request", scoresMaxRows))
		return
	}
	for i, in := range body.Scores {
		if err := checkScore(in); err != nil {
			bad(fmt.Sprintf("scores[%d]: %s", i, err))
			return
		}
	}
	scores, err := a.storeScores(r.Context(), principal(r).Project, body.Scores, core.ScoreSourceFeedback)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Scores []core.Score `json:"scores"`
	}{scores})
}

// listCallScores answers GET /admin/v1/calls/{id}/scores: every score on the call in the key's project,
// whatever its source, oldest first, with reasons and comments opened.
func (a *API) listCallScores(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !core.ValidID(id) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "the call id must be a UUID")
		return
	}
	scores, err := a.p.Store.ListCallScores(r.Context(), a.p.EvalKeys, principal(r).Project, id)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	if scores == nil {
		scores = []core.Score{}
	}
	writeJSON(w, http.StatusOK, struct {
		Scores []core.Score `json:"scores"`
	}{scores})
}

// deleteScore answers DELETE /v1/scores/{id}: withdraws an app's own score in the key's project.
func (a *API) deleteScore(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !core.ValidID(id) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "the score id must be a UUID")
		return
	}
	a.withdrawScore(w, r, id, "")
}

// deleteScoreByExternalID answers DELETE /v1/scores?external_id=: withdraws the score an app posted with that
// external id, so an app that never kept bobr's id can still take its score back.
func (a *API) deleteScoreByExternalID(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ext := q.Get("external_id")
	if ext == "" || len(q["external_id"]) > 1 || !plainText(ext, scoreMaxExternal) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid",
			fmt.Sprintf("external_id must be given once, 1 to %d bytes of plain text", scoreMaxExternal))
		return
	}
	a.withdrawScore(w, r, "", ext)
}

// withdrawScore deletes the score and answers 204: 404 when the key's project holds none, 409 when it is not a
// score an app posted. Before it answers, the stored report of each ended experiment phase that counted the
// score is computed again without it. It writes no change row, as posting one writes none.
func (a *API) withdrawScore(w http.ResponseWriter, r *http.Request, id, externalID string) {
	project := principal(r).Project
	gone, err := a.p.Store.DeleteScore(r.Context(), project, id, externalID)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	a.recomputeWithdrawn(r.Context(), project, gone)
	w.WriteHeader(http.StatusNoContent)
}
