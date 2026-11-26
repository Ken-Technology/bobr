// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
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

// scoreInput is one score of POST /v1/scores, as the OpenAPI file's ScoreInput.
type scoreInput struct {
	CallID     string   `json:"call_id"`
	Name       string   `json:"name"`
	Value      *float64 `json:"value"`
	Choice     *string  `json:"choice"`
	Comment    string   `json:"comment"`
	ExternalID string   `json:"external_id"`
}

// check answers the first problem of s as text that names the field and never its value, or "".
func (s scoreInput) check() string {
	switch {
	case !core.ValidID(s.CallID):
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

// postScores answers POST /v1/scores: stores an app's scores on its calls in the key's project, each with
// source feedback and state scored. Every score is checked before any is stored. A score whose external
// id the project already holds replaces it. The answer is each score as stored, in request order.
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
		if msg := in.check(); msg != "" {
			bad(fmt.Sprintf("scores[%d]: %s", i, msg))
			return
		}
	}
	project := principal(r).Project
	keep, err := a.commentCalls(r.Context(), project, body.Scores)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	scores := make([]core.Score, len(body.Scores))
	for i, in := range body.Scores {
		sc := core.Score{Project: project, CallID: in.CallID, Name: in.Name, Value: in.Value, ExternalID: in.ExternalID,
			Source: core.ScoreSourceFeedback, State: core.StateScored}
		if in.Choice != nil {
			sc.Choice = *in.Choice
		}
		if keep[in.CallID] {
			sc.Comment = in.Comment
		}
		scores[i] = sc
	}
	if _, err := a.p.Store.UpsertCallScores(r.Context(), a.p.EvalKeys, scores); err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Scores []core.Score `json:"scores"`
	}{scores})
}

// commentCalls answers, for each distinct call that a score with a comment is on, whether the comment may
// be stored: the call has rows in project, none sensitive or zero retention, and its operation is not
// sensitive in the live snapshot. A call with no rows yet may have been sensitive, so it keeps no comment.
func (a *API) commentCalls(ctx context.Context, project string, scores []scoreInput) (map[string]bool, error) {
	keep := map[string]bool{}
	var calls []string
	for _, in := range scores {
		if _, seen := keep[in.CallID]; in.Comment != "" && !seen {
			keep[in.CallID] = false
			calls = append(calls, in.CallID)
		}
	}
	if len(calls) == 0 {
		return keep, nil
	}
	// A call's ledger rows are written just after it answers. Flush first, so a score posted right after
	// its call finds them. Best effort: a slower ledger only costs the comment.
	if f, ok := a.p.Ledger.(interface{ Flush(context.Context) error }); ok {
		fctx, cancel := context.WithTimeout(ctx, scoresFlushWait)
		_ = f.Flush(fctx)
		cancel()
	}
	snap := a.ingestSnapshot(project)
	for _, id := range calls {
		rows, _, err := a.p.Store.ListCalls(ctx, project, core.CallFilter{CallID: id, Limit: 10})
		if err != nil {
			return nil, err
		}
		ok := len(rows) > 0
		for _, row := range rows {
			privacy, err := core.ParsePrivacy(row.Privacy)
			if row.Sensitive || err != nil || privacy != nil && privacy.ZDR || snap.Operations[row.Operation].Sensitive {
				ok = false
			}
		}
		keep[id] = ok
	}
	return keep, nil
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
