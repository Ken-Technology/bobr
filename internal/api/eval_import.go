// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/importers"
	"github.com/Ken-Technology/bobr/internal/eval/stats"
)

// The export of a run, and the imports of results and of people's labels. An imported run is a run of kind
// import: done from its creation and executed by the client, so no executor takes it up, no promotion check
// counts it and the gate answers undecided for it. It keeps outputs and scores, never a copy of the inputs.

const (
	maxImportBody     = 32 << 20 // the largest import body
	maxImportRuns     = 100      // the most runs one file makes
	maxImportResults  = 100_000  // the most results one file holds
	maxImportRepeat   = 9_999    // the highest repeat an imported result has
	maxImportCodes    = 128      // the most codes an imported score has
	maxImportText     = 256      // the longest imported score name, criterion, choice, code or judge, error kind or decided_by
	importResamples   = 2_000    // the resamples of an imported score's bootstrap interval, as a server run's
	maxLabelerLen     = 128      // in characters
	labelExampleBatch = 5_000    // the most examples one PutCases takes
	labelImportReason = "bobr label import"
)

// importRequest is ImportRequest: the file's text, or its bytes in base64, the json format's mapping, and
// where the runs came from and whose they are.
type importRequest struct {
	File       string     `json:"file"`
	Encoding   string     `json:"encoding,omitempty"`
	Map        string     `json:"map,omitempty"`
	At         *time.Time `json:"at,omitempty"`          // when the runs were made; admin keys only
	By         string     `json:"by,omitempty"`          // who made them; admin keys only
	ExternalID string     `json:"external_id,omitempty"` // their id in the tool they come from
	Tenant     string     `json:"tenant,omitempty"`      // the tenant the runs belong to; admin keys only
}

// importResult is ImportResult: the runs made, how many results, scores, labels and examples were stored
// (labels: read), and the external ids of runs imported before.
type importResult struct {
	Runs     []core.EvalRun `json:"runs"`
	Results  int            `json:"results"`
	Scores   int            `json:"scores"`
	Labels   int            `json:"labels"`
	Examples int            `json:"examples"`
	Skipped  []string       `json:"skipped"` // external ids of runs imported before, not written again
}

// importFloor is the earliest time an imported run or score may carry: a time must be after it.
var importFloor = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// maxImportBy is the most bytes an imported run's author and external id may have.
const maxImportBy = 256

// importDatesNeedAdmin is the 403 message of a dated import below admin.
const importDatesNeedAdmin = "at and by need an admin key"

// importTenantNeedsAdmin is the 403 message of an import below admin that names a tenant.
const importTenantNeedsAdmin = "tenant needs an admin key"

// importTime reports whether t may date an imported run or score: after 2000-01-01T00:00:00Z and not after now.
func importTime(t time.Time) bool { return t.After(importFloor) && !t.After(time.Now()) }

// importOrigins gives each run its at, by, tenant and external id: the file's, else the request's, the request's
// external id suffixed /<run name> when the file holds several runs. Its error answers 400.
func importOrigins(in importRequest, runs []importers.Run) error {
	seen := map[string]bool{}
	for i := range runs {
		run := &runs[i]
		if run.At == nil && in.At != nil {
			at := *in.At
			run.At = &at
		}
		run.By = cmp.Or(run.By, in.By)
		run.Tenant = cmp.Or(run.Tenant, in.Tenant)
		if run.ExternalID == "" && in.ExternalID != "" {
			run.ExternalID = in.ExternalID
			if len(runs) > 1 {
				run.ExternalID += "/" + run.Name
			}
		}
		switch {
		case run.At != nil && !importTime(*run.At):
			return fmt.Errorf("run %d: at must be after 2000-01-01T00:00:00Z and not after now", i)
		case !plainText(run.By, maxImportBy):
			return fmt.Errorf("run %d: by must be at most %d bytes of valid UTF-8, with no control characters", i, maxImportBy)
		case !plainText(run.ExternalID, maxImportBy):
			return fmt.Errorf("run %d: external_id must be at most %d bytes of valid UTF-8, with no control characters", i, maxImportBy)
		case !core.ValidTenant(run.Tenant):
			return fmt.Errorf("run %d: tenant must be at most 256 bytes of plain text, with no space at either end", i)
		case run.ExternalID != "" && seen[run.ExternalID]:
			return fmt.Errorf("run %d: another run of the file has the same external id", i)
		}
		seen[run.ExternalID] = run.ExternalID != ""
		if run.At != nil {
			*run.At = run.At.UTC().Truncate(time.Microsecond)
		}
	}
	return nil
}

// readImport reads an import's body and the bytes of its file. ok is false, with the answer written, when
// the body is not one.
func readImport(w http.ResponseWriter, r *http.Request) (in importRequest, file []byte, ok bool) {
	if err := readJSON(w, r, maxImportBody, &in); err != nil {
		adminBadRequest(w, err.Error())
		return in, nil, false
	}
	switch in.Encoding {
	case "":
		return in, []byte(in.File), true
	case "base64":
		b, err := base64.StdEncoding.DecodeString(in.File)
		if err != nil {
			adminBadRequest(w, "file is not base64")
			return in, nil, false
		}
		return in, b, true
	}
	adminBadRequest(w, `encoding must be "" or base64`)
	return in, nil, false
}

// exportLine is one line of a run's export, which the bobr importer reads.
type exportLine struct {
	Type   string           `json:"type"`
	Run    *core.EvalRun    `json:"run,omitempty"`
	Case   *core.Case       `json:"case,omitempty"`
	Result *core.EvalResult `json:"result,omitempty"`
}

// exportRun streams a run: its run line, the cases its results name (from its dataset as of the run), and
// its results with their outputs and scores, one JSON object per line, or one JSON array with Accept:
// application/json. A caller that does not see held-out detail gets no held-out case and no held-out result.
func (a *API) exportRun(w http.ResponseWriter, r *http.Request) {
	if a.p.Evals == nil {
		a.notBuilt(w, r)
		return
	}
	ctx, p := r.Context(), principal(r)
	run, err := a.p.Store.GetEvalRun(ctx, p.Project, r.PathValue("id"))
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	results, _, err := a.p.Store.ListResults(ctx, p.Project, core.EvalResultFilter{RunID: run.ID})
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	cases, err := a.exportCases(ctx, p.Project, run, results)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	if !core.SeesHoldout(p) {
		results = slices.DeleteFunc(results, func(res core.EvalResult) bool { return res.Split == core.SplitHoldout })
		cases = slices.DeleteFunc(cases, func(c core.Case) bool { return c.Split == core.SplitHoldout })
	}

	asArray := strings.Contains(r.Header.Get("Accept"), "application/json")
	w.Header().Set("Content-Type", "application/x-ndjson")
	if asArray {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(http.StatusOK)
	lines := 0
	emit := func(l exportLine, what string) bool {
		b, err := json.Marshal(l)
		if err != nil {
			a.p.Log.Warn("eval export ended early: a line does not encode", "run", run.ID, "line", what)
			return false
		}
		switch {
		case !asArray:
			b = append(b, '\n')
		case lines == 0:
			b = append([]byte("["), b...)
		default:
			b = append([]byte(","), b...)
		}
		lines++
		_, err = w.Write(b)
		return err == nil // the client went away
	}
	if !emit(exportLine{Type: "run", Run: redactRun(run, p)}, "run") {
		return
	}
	for i := range cases {
		if !emit(exportLine{Type: "case", Case: &cases[i]}, "case "+cases[i].ID) {
			return
		}
	}
	for _, res := range results {
		full, err := a.p.Store.GetResult(ctx, a.p.EvalKeys, p.Project, res.ID)
		if err != nil {
			a.p.Log.Warn("eval export ended early", "run", run.ID, "err", err)
			return
		}
		if !emit(exportLine{Type: "result", Result: full}, "result "+res.ID) {
			return
		}
	}
	if asArray {
		_, _ = w.Write([]byte("]\n"))
	}
}

// exportCases answers the cases the results name, sorted by id, from the run's dataset as it was at the
// run's dataset_as_of. A run with no dataset, or whose dataset is gone, has none.
func (a *API) exportCases(ctx context.Context, project string, run *core.EvalRun, results []core.EvalResult) ([]core.Case, error) {
	if run.Dataset == "" || len(results) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(results))
	for _, res := range results {
		ids = append(ids, res.CaseID)
	}
	slices.Sort(ids)
	f := core.CaseFilter{IDs: slices.Compact(ids)}
	if run.DatasetAsOf != nil {
		f.AsOf = *run.DatasetAsOf
	}
	cases, _, err := a.p.Store.ListCases(ctx, a.p.EvalKeys, project, run.Dataset, f)
	if errors.Is(err, core.ErrNotFound) {
		return nil, nil
	}
	return cases, err
}

// importResults reads a results file with the importer of its format and stores each run it holds.
func (a *API) importResults(w http.ResponseWriter, r *http.Request) {
	if a.p.Evals == nil {
		a.notBuilt(w, r)
		return
	}
	format := r.URL.Query().Get("format")
	im, ok := importers.Get(format)
	if !ok {
		adminBadRequest(w, fmt.Sprintf("unknown format %q; this server reads: %s", format, strings.Join(importers.Formats(), ", ")))
		return
	}
	in, file, ok := readImport(w, r)
	if !ok {
		return
	}
	switch {
	case format == "json" && in.Map == "":
		adminBadRequest(w, "the json format needs a mapping: send map, the mapping YAML (bobr eval import --map)")
		return
	case format != "json" && in.Map != "":
		adminBadRequest(w, "map is for the json format only")
		return
	}
	var mapping []byte
	if in.Map != "" {
		mapping = []byte(in.Map)
	}
	batch, err := im.Read(r.Context(), importers.Input{File: file, Map: mapping})
	if err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	if len(batch.Labels) > 0 {
		adminBadRequest(w, "this file holds labels: import it with bobr label import")
		return
	}
	total := 0
	for _, run := range batch.Runs {
		total += len(run.Results)
	}
	switch {
	case len(batch.Runs) > maxImportRuns:
		adminBadRequest(w, fmt.Sprintf("the file holds %d runs; an import takes at most %d", len(batch.Runs), maxImportRuns))
		return
	case total > maxImportResults:
		adminBadRequest(w, fmt.Sprintf("the file holds %d results; an import takes at most %d", total, maxImportResults))
		return
	}
	// Every run is checked before the first is written, so a bad run writes nothing.
	for _, run := range batch.Runs {
		if err := checkImportedRun(run); err != nil {
			a.writeEvalError(w, err)
			return
		}
	}
	p := principal(r)
	// Who may date a run is the rule, wherever the date comes from: the request or the file.
	dated := in.At != nil || in.By != "" || slices.ContainsFunc(batch.Runs, func(run importers.Run) bool { return run.At != nil || run.By != "" })
	if dated && !RoleAtLeast(p.Role, core.RoleAdmin) {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", importDatesNeedAdmin)
		return
	}
	// Whose history a run is follows the same rule: an admin key names the tenant, from the request or the file.
	tenanted := in.Tenant != "" || slices.ContainsFunc(batch.Runs, func(run importers.Run) bool { return run.Tenant != "" })
	if tenanted && !RoleAtLeast(p.Role, core.RoleAdmin) {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", importTenantNeedsAdmin)
		return
	}
	if err := importOrigins(in, batch.Runs); err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	var externalIDs []string
	for _, run := range batch.Runs {
		if run.ExternalID != "" {
			externalIDs = append(externalIDs, run.ExternalID)
		}
	}
	have, err := a.p.Store.ImportedRunIDs(r.Context(), p.Project, externalIDs)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	// An external id is the project's, whatever the tenant, and a run's tenant never changes. So when the run holding
	// an imported run's external id has another tenant, or one of the two has none, the import is refused before
	// anything is written, never skipped as imported before. An import of the same id that stores its run after this
	// check meets the unique index instead: that run answers 409 and writes nothing, and the runs before it in the
	// file, each written in its own transaction, stay written.
	for i, ir := range batch.Runs {
		if held, ok := have[ir.ExternalID]; ok && ir.ExternalID != "" && held.Tenant != ir.Tenant {
			a.writeEvalError(w, core.Errorf(core.ErrConflict, "run %d: external id %s is held by a run of another tenant", i, ir.ExternalID))
			return
		}
	}
	ans := importResult{Runs: []core.EvalRun{}, Skipped: []string{}}
	for _, ir := range batch.Runs {
		if _, imported := have[ir.ExternalID]; imported && ir.ExternalID != "" {
			ans.Skipped = append(ans.Skipped, ir.ExternalID)
			continue
		}
		run, results, scores, err := a.writeImportedRun(r.Context(), p, format, ir)
		if err != nil {
			a.writeEvalError(w, err)
			return
		}
		ans.Runs = append(ans.Runs, *run)
		ans.Results += results
		ans.Scores += scores
	}
	writeJSON(w, http.StatusOK, ans)
}

// scoreStates are the states of a score.
var scoreStates = []string{core.StateScored, core.StateUnscored, core.StateGraderError}

// badImportID says what an imported case id or candidate must be.
const badImportID = "must be 1 to 128 bytes of text with no control characters"

// importID reports whether s may be an imported case id or candidate.
func importID(s string) bool {
	return s != "" && len(s) <= 128 && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

// badImportText says what the other imported text of a result and its scores must be.
var badImportText = fmt.Sprintf("must be at most %d bytes of text with no control characters", maxImportText)

// importText reports whether s may be an imported score's name, criterion, choice, code or judge, or a
// result's error kind or decided_by: "" or at most maxImportText bytes of valid UTF-8 with no control characters.
func importText(s string) bool {
	return len(s) <= maxImportText && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

// checkImportedRun checks what an importer read. Its errors wrap core.ErrInvalid and name a result by its
// place in the run, never a value from the file.
func checkImportedRun(r importers.Run) error {
	for _, c := range r.Candidates {
		if !importID(c) {
			return core.Errorf(core.ErrInvalid, "a candidate name %s", badImportID)
		}
	}
	for i, res := range r.Results {
		bad := func(problem string) error { return core.Errorf(core.ErrInvalid, "result %d: %s", i, problem) }
		switch {
		case !importID(res.CaseID):
			return bad("its case id " + badImportID)
		case !importID(res.Candidate):
			return bad("its candidate " + badImportID)
		case !plainText(res.SessionID, maxCallField):
			return bad("its " + msgSessionID)
		case res.Repeat < 0 || res.Repeat > maxImportRepeat:
			return bad(fmt.Sprintf("repeat must be 0 to %d", maxImportRepeat))
		case res.Status != "" && !slices.Contains(resultStatuses, res.Status):
			return bad("status must be " + evalJoinOr(resultStatuses))
		case res.State != "" && !slices.Contains(scoreStates, res.State):
			return bad("state must be " + evalJoinOr(scoreStates))
		case res.CostUSD < 0 || res.CostUSD >= 1e9:
			return bad("cost_usd must be 0 or more and below 1e9")
		case !importText(res.ErrorKind):
			return bad("its error_kind " + badImportText)
		case !importText(res.DecidedBy):
			return bad("its decided_by " + badImportText)
		}
		for j, sc := range res.Scores {
			if len(sc.Codes) > maxImportCodes {
				return bad(fmt.Sprintf("score %d: at most %d codes", j, maxImportCodes))
			}
			for _, f := range []struct{ name, v string }{{"name", sc.Name}, {"criterion", sc.Criterion}, {"choice", sc.Choice}, {"judge", sc.Judge}} {
				if !importText(f.v) {
					return bad(fmt.Sprintf("score %d: its %s %s", j, f.name, badImportText))
				}
			}
			if slices.ContainsFunc(sc.Codes, func(c string) bool { return !importText(c) }) {
				return bad(fmt.Sprintf("score %d: a code %s", j, badImportText))
			}
			if !sc.CreatedAt.IsZero() && !importTime(sc.CreatedAt) {
				return bad(fmt.Sprintf("score %d: at must be after 2000-01-01T00:00:00Z and not after now", j))
			}
			if sc.Comment != "" && !commentText(sc.Comment) {
				return bad(fmt.Sprintf("score %d: its comment must be 1 to 4000 characters, with no control characters but newline and tab", j))
			}
		}
	}
	return nil
}

// writeImportedRun stores one imported run in the caller's project: the run (kind import, status done,
// executor client, split all, no suite and no dataset, each candidate recorded), its results with their
// outputs and scores (source imported), and its summary. A result the run holds twice is stored once. It
// answers the run and how many results and scores it stored. Each adjust func changes the run before it is
// created: the Langfuse import names the run's dataset.
func (a *API) writeImportedRun(ctx context.Context, p core.Principal, format string, r importers.Run, adjust ...func(*core.EvalRun)) (run *core.EvalRun, results, scores int, err error) {
	if err := checkImportedRun(r); err != nil {
		return nil, 0, 0, err
	}
	tests, err := a.testSettings(ctx, p.Project)
	if err != nil {
		return nil, 0, 0, err
	}
	now := time.Now().UTC()
	// Counted from the import, whatever the run's own date: tests.imported_output_days after it (0 keeps them), else
	// tests.output_days when the project set it, so an admin's retention binds imports too, else never: an import is
	// the only copy of that history.
	expires := tests.ImportedOutputExpiry(now)
	finished := now
	if r.At != nil {
		finished = *r.At
	}
	run = &core.EvalRun{
		ID: core.NewID(), Project: p.Project, Kind: core.RunKindImport, Split: core.SplitAll, Repeats: 1,
		Executor: core.ExecutorClient, Status: core.RunDone, CreatedBy: cmp.Or(r.By, p.Name), CreatedByKind: p.Kind,
		FinishedAt: &finished, ExternalID: r.ExternalID, Tenant: r.Tenant,
	}
	if r.At != nil {
		run.CreatedAt = *r.At
	}
	if run.Context, err = json.Marshal(struct {
		Format     string    `json:"format"`
		Source     string    `json:"source"`
		Cases      int       `json:"cases"`
		ImportedBy string    `json:"imported_by"`
		ImportedAt time.Time `json:"imported_at"`
	}{format, r.Name, len(r.Cases), p.Name, now}); err != nil {
		return nil, 0, 0, err
	}
	named := map[string]bool{}
	candidate := func(name string) {
		if !named[name] {
			named[name] = true
			run.Candidates = append(run.Candidates, core.Candidate{Kind: core.CandidateRecorded, Raw: name})
		}
	}
	for _, c := range r.Candidates {
		candidate(c)
	}
	stored := make([]core.EvalResult, 0, len(r.Results))
	ids := map[string]bool{}
	for _, in := range r.Results {
		id := core.ResultID(run.ID, in.CaseID, in.Candidate, in.Repeat)
		if ids[id] {
			continue // the first of the two is kept, as PutResults keeps a result that exists
		}
		ids[id] = true
		candidate(in.Candidate)
		run.Repeats = max(run.Repeats, in.Repeat+1)
		res := core.EvalResult{
			ID: id, RunID: run.ID, Project: p.Project, CaseID: in.CaseID, SessionID: in.SessionID, Candidate: in.Candidate, Repeat: in.Repeat,
			Split: core.CaseSplit(in.CaseID), Status: cmp.Or(in.Status, core.ResultOK), ErrorKind: in.ErrorKind, Score: in.Score,
			State: in.State, DecidedBy: cmp.Or(in.DecidedBy, "imported"), CostUSD: in.CostUSD, LatencyMS: in.LatencyMS, Output: in.Output,
		}
		if res.State == "" && (res.Status == core.ResultOK || res.Status == core.ResultReused) {
			res.State = core.StateUnscored
			if res.Score != nil {
				res.State = core.StateScored
			}
		}
		if res.Output != nil {
			res.OutputExpiresAt = expires
		}
		for _, sc := range in.Scores {
			state := sc.State
			if !slices.Contains(scoreStates, state) {
				state = core.StateUnscored
				if sc.Value != nil || sc.Choice != "" {
					state = core.StateScored
				}
			}
			scoredAt := sc.CreatedAt // zero: the database's clock dates it
			if scoredAt.IsZero() && r.At != nil {
				scoredAt = *r.At
			}
			res.Scores = append(res.Scores, core.Score{
				Name: sc.Name, Criterion: sc.Criterion, Source: core.ScoreSourceImported, Judge: cmp.Or(sc.Judge, "imported:"+format+":"+sc.Name),
				State: state, Choice: sc.Choice, Codes: sc.Codes, Value: sc.Value, Reason: sc.Reason, Comment: sc.Comment,
				CreatedAt: scoredAt.UTC().Truncate(time.Microsecond),
			})
		}
		scores += len(res.Scores)
		stored = append(stored, res)
	}
	run.Summary = importSummary(run.ID, run.Candidates, stored)
	for _, f := range adjust {
		f(run)
	}
	// The run, its results and its external id are written in one transaction, so a server that stops part way, or
	// a failure, leaves no run and an import that can run again. Another import of the same run may have stored it
	// first; that one keeps the id, and this one answers 409 and stores nothing.
	if results, err = a.p.Store.CreateImportedRun(ctx, a.p.EvalKeys, run, stored); err != nil {
		return nil, 0, 0, err
	}
	return run, results, scores, nil
}

// testSettings is the project's settings tests, nil when it has none.
func (a *API) testSettings(ctx context.Context, project string) (*core.TestSettings, error) {
	obj, err := a.p.Store.GetObject(ctx, project, core.KindSettings, "project")
	switch {
	case errors.Is(err, core.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, err
	}
	var spec core.SettingsSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return nil, fmt.Errorf("the settings of project %s do not decode: %w", project, err)
	}
	return spec.Tests, nil
}

// importSummary is an imported run's summary, by the rules of a server run's (summarize in internal/eval): a
// scored result passes at a score of 0.5 or more; score is the mean over scored results, with its 95% interval:
// Wilson's when every score is 0 or 1, else a bootstrap seeded by the run id; the latencies are the
// nearest-rank p50 and p95 of the ok results.
func importSummary(runID string, candidates []core.Candidate, results []core.EvalResult) *core.RunSummary {
	sum := &core.RunSummary{Candidates: make([]core.CandidateSummary, 0, len(candidates))}
	seed := sha256.Sum256([]byte(runID)) // a server run's seed: the first 8 bytes, big-endian
	for _, c := range candidates {
		cs := core.CandidateSummary{Candidate: c.Raw}
		var values []float64
		var latencies []int64
		for _, r := range results {
			if r.Candidate != c.Raw {
				continue
			}
			cs.N++
			cs.CostUSD += r.CostUSD
			switch r.Status {
			case core.ResultSkipped:
				cs.Skipped++
				continue
			case core.ResultError:
				cs.Errors++
				continue
			case core.ResultReused:
				cs.Reused++
			case core.ResultOK:
				latencies = append(latencies, r.LatencyMS)
			}
			switch r.State {
			case core.StateScored:
				cs.Scored++
				if r.Score != nil {
					values = append(values, *r.Score)
					if *r.Score >= 0.5 {
						cs.Passed++
					}
				}
			case core.StateGraderError:
				cs.GraderErrors++
			case core.StateUnscored:
				cs.Unscored++
			}
		}
		if len(values) > 0 {
			var total float64
			ones := 0
			for _, v := range values {
				total += v
				if v == 1 {
					ones++
				}
			}
			mean := total / float64(len(values))
			lo, hi := stats.Wilson(ones, len(values))
			cs.Score, cs.Low, cs.High, cs.Interval = &mean, &lo, &hi, "wilson"
			if slices.ContainsFunc(values, func(v float64) bool { return v != 0 && v != 1 }) {
				lo, hi = stats.Bootstrap(values, importResamples, binary.BigEndian.Uint64(seed[:8]))
				cs.Interval = "bootstrap"
			}
		}
		if len(latencies) > 0 {
			slices.Sort(latencies)
			cs.LatencyP50MS, cs.LatencyP95MS = nearestRank(latencies, 0.5), nearestRank(latencies, 0.95)
		}
		sum.Candidates = append(sum.Candidates, cs)
	}
	return sum
}

// nearestRank answers the p quantile of sorted by the nearest rank: the value at rank ceil(p*n).
func nearestRank(sorted []int64, p float64) int64 {
	rank := int(math.Ceil(p * float64(len(sorted))))
	rank = min(max(rank, 1), len(sorted))
	return sorted[rank-1]
}

// placedLabel is a label whose subject is placed: the source its output answered (a case id or a call id),
// its call, the input and output an example of it holds, and whether its text may be kept.
type placedLabel struct {
	importers.Label
	rubric   *labelRubric
	source   string
	callID   string
	input    *core.Request
	output   *core.Response
	keepText bool
}

// labelRubric is a rubric a label names, as stored now.
type labelRubric struct {
	name    string
	version int64
	spec    core.RubricSpec
}

// importLabels reads people's labels from a CSV or NDJSON file, checks every one, then stores each label on
// a call as human scores on that call and each label with an input and an output as a labelled example of
// its rubric. Running the same import again adds nothing.
func (a *API) importLabels(w http.ResponseWriter, r *http.Request) {
	if a.p.Evals == nil {
		a.notBuilt(w, r)
		return
	}
	format := cmp.Or(r.URL.Query().Get("format"), "csv")
	if format != "csv" && format != "ndjson" {
		adminBadRequest(w, "format must be csv or ndjson")
		return
	}
	in, file, ok := readImport(w, r)
	if !ok {
		return
	}
	switch {
	case in.Map != "":
		adminBadRequest(w, "map is for bobr eval import --format json only")
		return
	case in.At != nil || in.By != "" || in.ExternalID != "" || in.Tenant != "":
		adminBadRequest(w, "at, by, external_id and tenant are for bobr eval import only")
		return
	}
	labels, err := importers.ReadLabels(format, file)
	if err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	ctx, p := r.Context(), principal(r)
	placed, err := a.placeLabels(ctx, p.Project, labels)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	scores, err := a.writeLabelScores(ctx, p.Project, format, placed)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	examples, err := a.writeLabelExamples(ctx, p, placed)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, importResult{Runs: []core.EvalRun{}, Scores: scores, Labels: len(labels), Examples: examples, Skipped: []string{}})
}

// shown is a value from the file as an error shows it: cut to 64 bytes.
func shown(s string) string {
	if len(s) > 64 {
		return strings.ToValidUTF8(s[:64], "") + "..."
	}
	return s
}

// placeLabels checks every label and places its subject, before anything is written. Its errors wrap
// core.ErrInvalid and read label <n>: <problem>, n 1-based in file order.
func (a *API) placeLabels(ctx context.Context, project string, labels []importers.Label) ([]placedLabel, error) {
	cases, err := a.labelCases(ctx, project, labels)
	if err != nil {
		return nil, err
	}
	rubrics := map[string]*labelRubric{}
	calls := map[string]*labelCall{}
	out := make([]placedLabel, 0, len(labels))
	for i, l := range labels {
		bad := func(format string, args ...any) error {
			return core.Errorf(core.ErrInvalid, "label %d: "+format, append([]any{i + 1}, args...)...)
		}
		rb, seen := rubrics[l.Rubric]
		if !seen {
			if rb, err = a.labelRubric(ctx, project, l.Rubric); err != nil {
				return nil, err
			}
			rubrics[l.Rubric] = rb
		}
		if rb == nil {
			return nil, bad("unknown rubric %s", shown(l.Rubric))
		}
		if problem := checkLabel(rb, l); problem != "" {
			return nil, bad("%s", problem)
		}
		pl := placedLabel{Label: l, rubric: rb}
		if l.Dataset != "" {
			c, found := cases[l.Dataset][l.Subject]
			if !found {
				return nil, bad("dataset %s has no case %s", shown(l.Dataset), shown(l.Subject))
			}
			pl.source, pl.input, pl.output, pl.keepText = c.ID, &c.Input, cmp.Or(l.Output, c.Recorded), true
			if pl.output == nil {
				return nil, bad("case %s has no output to label: add an output column", c.ID)
			}
			out = append(out, pl)
			continue
		}
		call, seen := calls[l.Subject]
		if !seen {
			if call, err = a.findLabelCall(ctx, project, l.Subject); err != nil {
				return nil, err
			}
			calls[l.Subject] = call
		}
		if call == nil {
			return nil, bad("subject %s is not a call id or an external id; name the dataset of a case in the dataset column", shown(l.Subject))
		}
		pl.source, pl.callID, pl.input, pl.output, pl.keepText = call.id, call.id, l.Input, l.Output, !call.noText
		out = append(out, pl)
	}
	return out, nil
}

// checkLabel answers what is wrong with a label's choices, codes and labeler against its rubric; "" when
// nothing is.
func checkLabel(rb *labelRubric, l importers.Label) string {
	if len(l.Choices) == 0 {
		return "no choice: a label answers at least one criterion of rubric " + rb.name
	}
	for _, name := range slices.Sorted(maps.Keys(l.Choices)) {
		i := slices.IndexFunc(rb.spec.Criteria, func(c core.Criterion) bool { return c.Name == name })
		if i < 0 {
			return fmt.Sprintf("rubric %s has no criterion %s", rb.name, shown(name))
		}
		if !slices.ContainsFunc(rb.spec.Criteria[i].Choices, func(c core.Choice) bool { return c.Key == l.Choices[name] }) {
			return fmt.Sprintf("criterion %s of rubric %s has no choice %s", name, rb.name, shown(l.Choices[name]))
		}
	}
	for _, code := range l.Codes {
		if !slices.ContainsFunc(rb.spec.Codes, func(c core.Code) bool { return c.Key == code }) {
			return fmt.Sprintf("rubric %s has no code %s", rb.name, shown(code))
		}
	}
	switch {
	case l.Labeler == "":
		return "labeler is empty"
	case utf8.RuneCountInString(l.Labeler) > maxLabelerLen:
		return fmt.Sprintf("labeler is over %d characters", maxLabelerLen)
	case !utf8.ValidString(l.Labeler) || strings.ContainsFunc(l.Labeler, unicode.IsControl):
		return "labeler has control characters"
	}
	return ""
}

// labelRubric answers the rubric a label names; nil when the project has none of that name.
func (a *API) labelRubric(ctx context.Context, project, name string) (*labelRubric, error) {
	if !core.ValidName(name) {
		return nil, nil
	}
	obj, err := a.p.Store.GetObject(ctx, project, core.KindRubric, name)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, err
	}
	rb := &labelRubric{name: name, version: obj.Version}
	if err := json.Unmarshal(obj.Spec, &rb.spec); err != nil {
		return nil, fmt.Errorf("rubric %s does not decode: %w", name, err)
	}
	return rb, nil
}

// labelCases reads the cases the labels name, by dataset, then case id. A dataset that does not exist has
// none.
func (a *API) labelCases(ctx context.Context, project string, labels []importers.Label) (map[string]map[string]core.Case, error) {
	wanted := map[string][]string{}
	for _, l := range labels {
		if core.ValidName(l.Dataset) && core.ValidName(l.Subject) {
			wanted[l.Dataset] = append(wanted[l.Dataset], l.Subject)
		}
	}
	out := map[string]map[string]core.Case{}
	for dataset, ids := range wanted {
		cases, _, err := a.p.Store.ListCases(ctx, a.p.EvalKeys, project, dataset, core.CaseFilter{IDs: ids})
		switch {
		case errors.Is(err, core.ErrNotFound):
			continue
		case err != nil:
			return nil, err
		}
		out[dataset] = map[string]core.Case{}
		for _, c := range cases {
			out[dataset][c.ID] = c
		}
	}
	return out, nil
}

// labelCall is the call a subject names. noText is set when a row of it is sensitive or zero-retention:
// its text is never stored, so a label on it gives no example.
type labelCall struct {
	id     string
	noText bool
}

// findLabelCall answers the call a subject names: a call id of the project, else the external id of one of
// its rows; nil when it names none.
func (a *API) findLabelCall(ctx context.Context, project, subject string) (*labelCall, error) {
	var rows []core.CallRow
	var err error
	if core.ValidID(subject) {
		if rows, _, err = a.p.Store.ListCalls(ctx, project, core.CallFilter{CallID: subject, Limit: 500}); err != nil {
			return nil, err
		}
	}
	if len(rows) == 0 && subject != "" && utf8.ValidString(subject) && !strings.ContainsRune(subject, 0) {
		byExternal, _, err := a.p.Store.ListCalls(ctx, project, core.CallFilter{ExternalID: subject, Limit: 1})
		if err != nil {
			return nil, err
		}
		byExternal = slices.DeleteFunc(byExternal, func(row core.CallRow) bool { return row.ExternalID != subject })
		if len(byExternal) == 0 {
			return nil, nil
		}
		if rows, _, err = a.p.Store.ListCalls(ctx, project, core.CallFilter{CallID: byExternal[0].CallID, Limit: 500}); err != nil {
			return nil, err
		}
	}
	if len(rows) == 0 {
		return nil, nil
	}
	call := &labelCall{id: rows[0].CallID}
	for _, row := range rows {
		need, err := core.ParsePrivacy(row.Privacy)
		if row.Sensitive || err != nil || (need != nil && need.ZDR) {
			call.noText = true
		}
	}
	return call, nil
}

// writeLabelScores stores each call label's choices as scores on its call, one per criterion, and answers
// how many it stored. A score the call already holds with the same name, criterion, labeler, choice and time
// is skipped, so the same file imported again adds none.
func (a *API) writeLabelScores(ctx context.Context, project, format string, placed []placedLabel) (int, error) {
	held := map[string][]core.Score{}
	var add []core.Score
	for _, pl := range placed {
		if pl.callID == "" {
			continue
		}
		have, seen := held[pl.callID]
		if !seen {
			var err error
			if have, err = a.p.Store.ListScores(ctx, a.p.EvalKeys, project, core.ScoreFilter{CallID: pl.callID}); err != nil {
				return 0, err
			}
		}
		at := pl.At.UTC().Truncate(time.Microsecond) // what the database keeps of a time
		for _, criterion := range slices.Sorted(maps.Keys(pl.Choices)) {
			key := pl.Choices[criterion]
			crit := pl.rubric.spec.Criteria[slices.IndexFunc(pl.rubric.spec.Criteria, func(c core.Criterion) bool { return c.Name == criterion })]
			value := crit.Choices[slices.IndexFunc(crit.Choices, func(c core.Choice) bool { return c.Key == key })].Score
			sc := core.Score{
				Project: project, CallID: pl.callID, Name: pl.rubric.name, Criterion: criterion, Source: core.ScoreSourceImported,
				Rubric: pl.rubric.name, RubricVersion: pl.rubric.version, Judge: "imported:labels:" + format, Labeler: pl.Labeler,
				State: core.StateScored, Choice: key, Codes: pl.Codes, Value: &value, CreatedAt: at,
			}
			if slices.ContainsFunc(have, func(h core.Score) bool {
				return h.Name == sc.Name && h.Criterion == sc.Criterion && h.Labeler == sc.Labeler && h.Choice == sc.Choice && h.CreatedAt.Equal(at)
			}) {
				continue
			}
			have = append(have, sc)
			add = append(add, sc)
		}
		held[pl.callID] = have
	}
	if len(add) == 0 {
		return 0, nil
	}
	return len(add), a.p.Store.PutScores(ctx, a.p.EvalKeys, add)
}

// labelExample is one labelled example the import writes, with its labels in the order they came.
type labelExample struct {
	c      core.Case
	labels []core.CaseLabel
}

// writeLabelExamples merges the labels with an input and an output into their rubrics' labelled examples
// (labels.<rubric>, created when missing) and answers how many examples it added or changed. Labels with
// the same rubric, source and output form one example, which holds one label per labeler: an imported
// label replaces the same labeler's stored one.
func (a *API) writeLabelExamples(ctx context.Context, p core.Principal, placed []placedLabel) (int, error) {
	var rubrics []string
	byRubric := map[string][]*labelExample{}
	index := map[[2]string]*labelExample{}
	for _, pl := range placed {
		if !pl.keepText || pl.input == nil || pl.output == nil {
			continue
		}
		mac := a.p.EvalKeys.OutputMAC(p.Project, pl.output)
		if mac == "" {
			continue // an output with no fingerprint has no example id
		}
		id := labelSubjectKey(pl.source, mac)
		ex := index[[2]string{pl.rubric.name, id}]
		if ex == nil {
			ex = &labelExample{c: core.Case{ID: id, Input: *pl.input, Recorded: pl.output,
				Meta: core.CaseMeta{SourceCase: pl.source, CallID: pl.callID}}}
			index[[2]string{pl.rubric.name, id}] = ex
			if _, seen := byRubric[pl.rubric.name]; !seen {
				rubrics = append(rubrics, pl.rubric.name)
			}
			byRubric[pl.rubric.name] = append(byRubric[pl.rubric.name], ex)
		}
		ex.labels = mergeCaseLabel(ex.labels, core.CaseLabel{Labeler: pl.Labeler, Choices: pl.Choices, Codes: pl.Codes, At: pl.At.UTC()})
	}
	audit := core.Audit{Reason: labelImportReason, Actor: p.Name, ActorKind: p.Kind}
	examples := 0
	for _, rubric := range rubrics {
		dataset := core.LabelsDataset(rubric)
		if _, err := a.p.Store.GetDataset(ctx, p.Project, dataset); errors.Is(err, core.ErrNotFound) {
			_, _, err = a.p.Store.CreateDataset(ctx, p.Project, core.Dataset{Name: dataset, Kind: core.DatasetLabels, Rubric: rubric}, audit, false)
			if err != nil {
				return examples, err
			}
		} else if err != nil {
			return examples, err
		}
		for batch := range slices.Chunk(byRubric[rubric], labelExampleBatch) {
			n, err := a.putLabelExamples(ctx, p.Project, dataset, batch, audit)
			examples += n
			if err != nil {
				return examples, err
			}
		}
	}
	return examples, nil
}

// putLabelExamples writes a batch of examples with their labels. PutCases merges each one's labels into
// the ones stored under its id, in its own transaction, so two imports at once both keep theirs.
func (a *API) putLabelExamples(ctx context.Context, project, dataset string, batch []*labelExample, audit core.Audit) (int, error) {
	cases := make([]core.Case, len(batch))
	for i, ex := range batch {
		cases[i] = ex.c
		var err error
		if cases[i].Expected, err = json.Marshal(ex.labels); err != nil {
			return 0, err
		}
	}
	counts, _, err := a.p.Store.PutCases(ctx, a.p.EvalKeys, project, dataset, cases, audit, false)
	if err != nil {
		return 0, err
	}
	return counts.Added + counts.Changed, nil
}

// mergeCaseLabel puts l in labels: in place of the same labeler's label, else at the end.
func mergeCaseLabel(labels []core.CaseLabel, l core.CaseLabel) []core.CaseLabel {
	if i := slices.IndexFunc(labels, func(have core.CaseLabel) bool { return have.Labeler == l.Labeler }); i >= 0 {
		labels[i] = l
		return labels
	}
	return append(labels, l)
}

// labelSubjectKey is the label queue's subject key of an output, the id of its labelled example: the source
// cut to 111 bytes, a dot, and the first 16 hex characters of the output's fingerprint. A label from the queue
// and one imported for the same output land on the same example.
func labelSubjectKey(source, outputMAC string) string {
	if len(source) > 111 {
		source = source[:111]
	}
	return source + "." + outputMAC[:16]
}
