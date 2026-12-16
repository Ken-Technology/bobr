// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The label queue. People take the next item, see its input and output but never a judge's choice,
// and submit a choice per criterion; only then the judge's choice is answered. Taking, submitting and
// skipping are for people only: a signed-in user, or an admin key when the server has no sign-in
// provider. The eval service opens the text; the handlers check the caller and the body.

// maxLabelBody is the most a label request's body may hold.
const maxLabelBody = 64 << 10

// errNotPerson is what a caller that is not a person gets from next, submit and skip.
const errNotPerson = "labels come only from signed-in people"

// EnqueueLabelsRequest puts outputs into a rubric's queue: a run's, a sample of production calls, or traces
// (or their sessions). Exactly one of Run, Calls and Traces is set; Cases narrows Run to some cases.
type EnqueueLabelsRequest struct {
	Rubric string                 `json:"rubric"`
	Run    string                 `json:"run,omitempty"`
	Cases  []string               `json:"cases,omitempty"`
	Calls  *EnqueueCalls          `json:"calls,omitempty"`
	Traces *core.TraceLabelSource `json:"traces,omitempty"`
}

// EnqueueCalls picks the production calls of an operation to sample.
type EnqueueCalls struct {
	Operation string    `json:"operation"`
	Since     time.Time `json:"since"`
	Until     time.Time `json:"until,omitzero"`
	N         int       `json:"n,omitempty"` // 0 means 50, at most 1000
}

// EnqueueLabelsResult counts what an enqueue did: items added, outputs already queued, and outputs
// that cannot be labelled (no stored output, no capture, sensitive or zero retention).
type EnqueueLabelsResult struct {
	Added      int `json:"added"`
	Duplicates int `json:"duplicates"`
	Skipped    int `json:"skipped"`
}

// SubmitLabelRequest is a person's label: a choice key per criterion, and codes.
type SubmitLabelRequest struct {
	Choices map[string]string `json:"choices"`
	Codes   []string          `json:"codes,omitempty"`
}

// JudgeChoice is what the newest judge verdict chose on the same output, answered after a submit.
type JudgeChoice struct {
	Judge   string            `json:"judge"`
	Version int64             `json:"version"`
	Choices map[string]string `json:"choices"`
}

// labelService is the eval service's label side.
type labelService interface {
	EnqueueLabels(ctx context.Context, p core.Principal, in EnqueueLabelsRequest) (EnqueueLabelsResult, error)
	NextLabel(ctx context.Context, p core.Principal, rubric string) (*core.LabelTask, error)
	SubmitLabel(ctx context.Context, p core.Principal, itemID string, in SubmitLabelRequest) (*JudgeChoice, error)
}

// labels answers the eval service's label side; ok is false, with not built answered, when there is none.
func (a *API) labels(w http.ResponseWriter, r *http.Request) (labelService, bool) {
	ls, ok := a.p.Evals.(labelService)
	if !ok {
		a.notBuilt(w, r)
	}
	return ls, ok
}

// isPerson reports whether p may label: a signed-in user of role change or above, or, when the
// server has no sign-in provider, an admin key.
func isPerson(p core.Principal, signIn bool) bool {
	switch p.Kind {
	case "user":
		return RoleAtLeast(p.Role, core.RoleChange)
	case "key":
		return !signIn && p.Role == core.RoleAdmin
	}
	return false
}

// person answers the caller when it may label; else it answers 403 and ok is false.
func (a *API) person(w http.ResponseWriter, r *http.Request) (core.Principal, bool) {
	p := principal(r)
	if !isPerson(p, a.p.OIDC != nil) {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", errNotPerson)
		return p, false
	}
	return p, true
}

func (a *API) listLabelQueues(w http.ResponseWriter, r *http.Request) {
	if a.p.Evals == nil {
		a.notBuilt(w, r)
		return
	}
	queues, err := a.p.Store.LabelQueues(r.Context(), principal(r).Project)
	if err == nil {
		err = a.queueJudges(r.Context(), principal(r), queues)
	}
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Queues []core.LabelQueue `json:"queues"`
	}{queues})
}

// queueJudges fills each queue's Judges: the classify judges of its rubric with no runner whose overview still has
// held-out labels to go, by name, each with that overview's to_go, so the Labels screen, the judge's page and the
// CLI give one number. A judge that vanishes while it is read is left out. With no overview service, none.
func (a *API) queueJudges(ctx context.Context, p core.Principal, queues []core.LabelQueue) error {
	at := make(map[string]int, len(queues))
	for i := range queues {
		queues[i].Judges = []core.LabelQueueJudge{}
		at[queues[i].Rubric] = i
	}
	js, ok := a.p.Evals.(judgeOverviewService)
	if !ok || len(queues) == 0 {
		return nil
	}
	judges, err := a.p.Store.ListObjects(ctx, p.Project, core.KindJudge)
	if err != nil {
		return err
	}
	for _, o := range judges {
		var spec core.JudgeSpec
		if json.Unmarshal(o.Spec, &spec) != nil || spec.Kind != core.JudgeClassify || spec.Runner != "" {
			continue
		}
		i, ok := at[spec.Rubric]
		if !ok {
			continue
		}
		ov, err := js.JudgeOverview(ctx, p, o.Name)
		if errors.Is(err, core.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if ov.Trust.ToGo > 0 {
			queues[i].Judges = append(queues[i].Judges, core.LabelQueueJudge{Judge: o.Name, ToGo: ov.Trust.ToGo})
		}
	}
	return nil
}

func (a *API) enqueueLabels(w http.ResponseWriter, r *http.Request) {
	ls, ok := a.labels(w, r)
	if !ok {
		return
	}
	var in EnqueueLabelsRequest
	if err := readJSON(w, r, maxLabelBody, &in); err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	res, err := ls.EnqueueLabels(r.Context(), principal(r), in)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (a *API) nextLabel(w http.ResponseWriter, r *http.Request) {
	ls, ok := a.labels(w, r)
	if !ok {
		return
	}
	p, ok := a.person(w, r)
	if !ok {
		return
	}
	var in struct {
		Rubric string `json:"rubric"`
	}
	if err := readJSON(w, r, maxLabelBody, &in); err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	if in.Rubric == "" {
		adminBadRequest(w, "rubric is required")
		return
	}
	task, err := ls.NextLabel(r.Context(), p, in.Rubric)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Item *core.LabelTask `json:"item"`
	}{task})
}

func (a *API) submitLabel(w http.ResponseWriter, r *http.Request) {
	ls, ok := a.labels(w, r)
	if !ok {
		return
	}
	p, ok := a.person(w, r)
	if !ok {
		return
	}
	var in SubmitLabelRequest
	if err := readJSON(w, r, maxLabelBody, &in); err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	jc, err := ls.SubmitLabel(r.Context(), p, r.PathValue("item"), in)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Judge *JudgeChoice `json:"judge"`
	}{jc})
}

func (a *API) skipLabel(w http.ResponseWriter, r *http.Request) {
	if a.p.Evals == nil {
		a.notBuilt(w, r)
		return
	}
	p, ok := a.person(w, r)
	if !ok {
		return
	}
	if err := a.p.Store.SkipLabel(r.Context(), p.Project, r.PathValue("item"), p.Name); err != nil {
		a.writeEvalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
