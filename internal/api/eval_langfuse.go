// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/importers"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// The Langfuse import: bobr eval import langfuse. It reads a Langfuse project through Langfuse's public API,
// with the project's keys stored as bobr secrets, then writes each Langfuse dataset as a dataset of the
// operation asked for, each dataset run as an imported run on that dataset, and each score on the call whose
// external_id is its trace id, else its observation id. Every check runs before the first call to Langfuse,
// and a reader error writes nothing. Running the same import again adds no case and no call score.

const (
	maxLangfuseDatasets  = 50    // the most dataset names one import takes
	langfuseCaseBatch    = 5_000 // the most cases one PutCases takes
	langfuseScoreBatch   = 1_000 // the most call scores one PutScores writes
	langfuseImportReason = "bobr eval import langfuse"
	badLangfuseURL       = "url must be the Langfuse base URL, like https://langfuse.example.com"
)

// langfuseImportRequest is LangfuseImportRequest.
type langfuseImportRequest struct {
	URL             string   `json:"url"`
	PublicKeySecret string   `json:"public_key_secret"`
	SecretKeySecret string   `json:"secret_key_secret"`
	Datasets        []string `json:"datasets,omitempty"`
	Since           string   `json:"since,omitempty"`
	Operation       string   `json:"operation"`
}

// langfuseImportResult is LangfuseImportResult.
type langfuseImportResult struct {
	Runs          []core.EvalRun `json:"runs"`
	Results       int            `json:"results"`
	Scores        int            `json:"scores"` // on results and on calls
	Datasets      int            `json:"datasets"`
	Cases         int            `json:"cases"` // added or changed
	SkippedNoCall int            `json:"skipped_no_call"`
	Capped        []string       `json:"capped"`
}

// importLangfuse checks the request, reads the Langfuse project and writes what it read.
func (a *API) importLangfuse(w http.ResponseWriter, r *http.Request) {
	if a.p.Evals == nil {
		a.notBuilt(w, r)
		return
	}
	var in langfuseImportRequest
	if err := readJSON(w, r, 64<<10, &in); err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	p := principal(r)
	o, refusal, err := a.langfuseOptions(r.Context(), p.Project, in)
	switch {
	case err != nil:
		a.writeEvalError(w, err)
		return
	case refusal != "":
		adminBadRequest(w, refusal)
		return
	}
	batch, err := importers.ReadLangfuse(r.Context(), o)
	switch {
	case errors.Is(err, core.ErrInvalid): // the keys refused, or a dataset Langfuse lacks
		adminBadRequest(w, err.Error())
		return
	case err != nil:
		writeError(w, FormatAdmin, http.StatusServiceUnavailable, "unavailable", err.Error())
		return
	}
	ans, err := a.writeLangfuse(r.Context(), p, in.Operation, batch)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ans)
}

// langfuseOptions checks the request and opens its two keys. A refusal is the message of a 400; err is a
// store error. Neither ever holds a key's value.
func (a *API) langfuseOptions(ctx context.Context, project string, in langfuseImportRequest) (o importers.LangfuseOptions, refusal string, err error) {
	u, perr := url.Parse(in.URL)
	if perr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Opaque != "" ||
		strings.ContainsAny(in.URL, "?#") {
		return o, badLangfuseURL, nil
	}
	o.URL = strings.TrimSuffix(in.URL, "/")
	keys := [2]*string{&o.PublicKey, &o.SecretKey}
	for i, field := range [2]struct{ name, secret string }{{"public_key_secret", in.PublicKeySecret}, {"secret_key_secret", in.SecretKeySecret}} {
		if !core.ValidName(field.secret) {
			return o, field.name + " must be a secret name: 1-128 characters of a-z, 0-9, '.', '_' and '-'", nil
		}
		sealed, err := a.p.Store.GetSecret(ctx, project, field.secret)
		switch {
		case errors.Is(err, core.ErrNotFound):
			return o, err.Error(), nil
		case err != nil:
			return o, "", err
		}
		plain, err := a.p.Box.Open(sealed, secretbox.SecretAAD(project, field.secret))
		if err != nil {
			return o, fmt.Sprintf("secret %s does not open: set it again with bobr secret set %s", field.secret, field.secret), nil
		}
		*keys[i] = string(plain)
	}
	if in.Operation == "" {
		return o, "operation is required: the operation the imported datasets belong to", nil
	}
	switch _, err := a.p.Store.GetObject(ctx, project, core.KindOperation, in.Operation); {
	case errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrInvalid):
		return o, fmt.Sprintf("operation %s does not exist", in.Operation), nil
	case err != nil:
		return o, "", err
	}
	if len(in.Datasets) > maxLangfuseDatasets {
		return o, fmt.Sprintf("an import takes at most %d datasets; datasets names %d", maxLangfuseDatasets, len(in.Datasets)), nil
	}
	if slices.Contains(in.Datasets, "") {
		return o, "a dataset name must not be empty", nil
	}
	if len(in.Datasets) > 0 {
		o.Datasets = in.Datasets
	}
	if in.Since != "" {
		if o.Since, err = time.Parse(time.RFC3339, in.Since); err != nil {
			return o, "since must be an RFC 3339 time, like 2026-10-01T00:00:00Z", nil
		}
	}
	o.HTTP = a.p.EvalHTTP
	if o.HTTP == nil {
		o.HTTP = outbound.NewClient(true)
	}
	return o, "", nil
}

// writeLangfuse writes what the reader read: the datasets with their cases, then the runs, then the scores on
// calls. It stops at the first error; what it wrote before stays, and the import may run again.
func (a *API) writeLangfuse(ctx context.Context, p core.Principal, op string, b *importers.LangfuseBatch) (*langfuseImportResult, error) {
	// Every run is checked before the first write, so a run the import cannot store writes nothing. A run's
	// scores are dated when they are written, not at their Langfuse time: a Langfuse run carries no origin.
	for _, lr := range b.Runs {
		for i := range lr.Run.Results {
			for j := range lr.Run.Results[i].Scores {
				lr.Run.Results[i].Scores[j].CreatedAt = time.Time{}
			}
		}
		if err := checkImportedRun(lr.Run); err != nil {
			return nil, err
		}
	}
	ans := &langfuseImportResult{Runs: []core.EvalRun{}, Capped: b.Capped}
	if ans.Capped == nil {
		ans.Capped = []string{}
	}
	audit := core.Audit{Reason: langfuseImportReason, Actor: p.Name, ActorKind: p.Kind}
	asOf := map[string]time.Time{} // by Langfuse name: just after its cases were written
	for _, ds := range b.Datasets {
		name := importers.LangfuseDatasetName(ds.Name)
		d := core.Dataset{Name: name, Kind: core.DatasetCases, Operation: op, Description: "imported from Langfuse"}
		if _, _, err := a.p.Store.CreateDataset(ctx, p.Project, d, audit, false); err != nil {
			return nil, err
		}
		for batch := range slices.Chunk(ds.Cases, langfuseCaseBatch) {
			counts, _, err := a.p.Store.PutCases(ctx, a.p.EvalKeys, p.Project, name, batch, audit, false)
			if err != nil {
				return nil, err
			}
			ans.Cases += counts.Added + counts.Changed
		}
		ans.Datasets++
		asOf[ds.Name] = time.Now().UTC()
	}
	for _, lr := range b.Runs {
		if len(lr.Run.Results) == 0 {
			continue
		}
		dataset, at := importers.LangfuseDatasetName(lr.Dataset), asOf[lr.Dataset]
		run, results, scores, err := a.writeImportedRun(ctx, p, "langfuse", lr.Run, func(run *core.EvalRun) {
			run.Dataset, run.DatasetAsOf = dataset, &at // so a result's page shows its case
		})
		if err != nil {
			return nil, err
		}
		ans.Runs = append(ans.Runs, *run)
		ans.Results += results
		ans.Scores += scores
	}
	written, skipped, err := a.writeLangfuseCallScores(ctx, p.Project, b.Scores)
	if err != nil {
		return nil, err
	}
	ans.Scores += written
	ans.SkippedNoCall = skipped
	return ans, nil
}

// writeLangfuseCallScores puts each score on the call whose external_id is its trace id, else its observation
// id, and answers how many it wrote and how many found no call. A score the call already holds (by its
// external id) is skipped. On a call that is sensitive or zero-retention, the score keeps no reason.
func (a *API) writeLangfuseCallScores(ctx context.Context, project string, scores []importers.LangfuseScore) (written, skipped int, err error) {
	calls := map[string]*labelCall{} // by external id; nil when no call carries it
	held := map[string]map[string]bool{}
	var add []core.Score
	for _, ls := range scores {
		var call *labelCall
		for _, id := range []string{ls.TraceID, ls.ObservationID} {
			if id == "" {
				continue // an empty external id filters nothing, so it is never looked up
			}
			c, seen := calls[id]
			if !seen {
				if c, err = a.langfuseCall(ctx, project, id); err != nil {
					return 0, 0, err
				}
				calls[id] = c
			}
			if c != nil {
				call = c
				break
			}
		}
		if call == nil {
			skipped++
			continue
		}
		have, seen := held[call.id]
		if !seen {
			stored, err := a.p.Store.ListScores(ctx, a.p.EvalKeys, project, core.ScoreFilter{CallID: call.id})
			if err != nil {
				return 0, 0, err
			}
			have = map[string]bool{}
			for _, sc := range stored {
				have[sc.ExternalID] = sc.ExternalID != ""
			}
			held[call.id] = have
		}
		sc := ls.Score
		if sc.ExternalID == "" || have[sc.ExternalID] {
			continue
		}
		have[sc.ExternalID] = true
		sc.Project, sc.CallID, sc.ResultID, sc.RunID, sc.Comment = project, call.id, "", "", ""
		if call.noText {
			sc.Reason = ""
		}
		add = append(add, sc)
	}
	for batch := range slices.Chunk(add, langfuseScoreBatch) {
		n, err := a.putLangfuseScores(ctx, batch)
		written += n
		if err != nil {
			return written, skipped, err
		}
	}
	return written, skipped, nil
}

// putLangfuseScores writes a batch of call scores in one transaction and answers how many it wrote. A score
// external id is unique in the project, and another call may already hold one: an earlier import put it on
// the call of its observation id before a call with its trace id came in, or another import wrote it
// meanwhile. Then the batch is written one score at a time, and each score already held is skipped as
// imported. Score ids are new, so ErrExists can only come from the external id.
func (a *API) putLangfuseScores(ctx context.Context, batch []core.Score) (int, error) {
	err := a.p.Store.PutScores(ctx, a.p.EvalKeys, batch)
	switch {
	case err == nil:
		return len(batch), nil
	case !errors.Is(err, core.ErrExists):
		return 0, err
	}
	written := 0
	for _, sc := range batch {
		switch err := a.p.Store.PutScores(ctx, a.p.EvalKeys, []core.Score{sc}); {
		case errors.Is(err, core.ErrExists): // already imported, on another call
		case err != nil:
			return written, err
		default:
			written++
		}
	}
	return written, nil
}

// langfuseCall answers the call whose row carries the external id, nil when none does. noText is set when a
// row of the call is sensitive or zero-retention, or its operation is sensitive now, or the registry snapshot
// cannot be read to tell.
func (a *API) langfuseCall(ctx context.Context, project, externalID string) (*labelCall, error) {
	if !utf8.ValidString(externalID) || strings.ContainsRune(externalID, 0) {
		return nil, nil // no row carries it, and the database refuses it as text
	}
	rows, _, err := a.p.Store.ListCalls(ctx, project, core.CallFilter{ExternalID: externalID, Limit: 1})
	if err != nil {
		return nil, err
	}
	rows = slices.DeleteFunc(rows, func(row core.CallRow) bool { return row.ExternalID != externalID })
	if len(rows) == 0 {
		return nil, nil
	}
	call := &labelCall{id: rows[0].CallID}
	attempts, _, err := a.p.Store.ListCalls(ctx, project, core.CallFilter{CallID: call.id, Limit: 500})
	if err != nil {
		return nil, err
	}
	snap, ok := a.readSnapshot(project)
	if !ok { // an empty snapshot would mark no operation sensitive
		call.noText = true
		return call, nil
	}
	for _, row := range append(attempts, rows[0]) {
		need, err := core.ParsePrivacy(row.Privacy)
		if row.Sensitive || err != nil || (need != nil && need.ZDR) || snap.Operations[row.Operation].Sensitive {
			call.noText = true
		}
	}
	return call, nil
}
