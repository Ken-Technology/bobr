// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package importers

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The Langfuse reader reads a Langfuse project through Langfuse's public API: its datasets with their items,
// its dataset runs (experiments, in the API) with their items, and its scores. It follows the API reference
// Langfuse publishes for its public API and ports no code. It is a function, not a registered format: it
// reads an API, not a file. Its errors name a path and a status only, never a key, a body or a value read.

// LangfuseOptions says where and what ReadLangfuse reads.
type LangfuseOptions struct {
	URL, PublicKey, SecretKey string
	Datasets                  []string  // Langfuse names; nil means all
	Since                     time.Time // zero means everything
	HTTP                      *http.Client
}

// LangfuseDataset is one dataset read, with its active items as cases. Name is Langfuse's.
type LangfuseDataset struct {
	Name  string
	Cases []core.Case
}

// LangfuseRun is one dataset run read. Dataset is Langfuse's name; Run.Cases are the dataset's cases.
type LangfuseRun struct {
	Dataset string
	Run     Run
}

// LangfuseScore is one score read, with the trace and observation it is on. Score.ExternalID is
// "langfuse:<score id>".
type LangfuseScore struct {
	TraceID, ObservationID string
	Score                  core.Score
}

// LangfuseBatch is what ReadLangfuse read.
type LangfuseBatch struct {
	Datasets []LangfuseDataset
	Runs     []LangfuseRun
	Scores   []LangfuseScore // every score read, for the calls
	Capped   []string        // what a limit cut short, like "scores: 50000"
}

// The reader's limits and its paging and retry pace. Variables, so a test can lower them.
var (
	langfuseMaxDatasets = 50
	langfuseMaxItems    = 10_000 // per dataset
	langfuseMaxRuns     = 100    // in all
	langfuseMaxRunItems = 10_000 // per run
	langfuseMaxScores   = 50_000
	langfuseMaxPages    = 1_000       // per list: a server that keeps reporting more pages is refused
	langfusePageSize    = 100         // the most Langfuse answers per page
	langfuseRetryUnit   = time.Second // a retry waits Retry-After, or 1, 2 and 4, of these
)

const (
	langfuseMaxBody       = 32 << 20 // the largest answer read
	langfuseRetries       = 3        // after a 429 or a 503
	langfuseMaxRetryAfter = 10       // in units
	langfuseTimeout       = time.Minute
	langfuseMaxChoice     = 64 // in characters: a longer categorical value is no choice
	langfuseItemScores    = 50 // the most scores Langfuse gives with one run item
	langfuseScoreTypes    = "NUMERIC,BOOLEAN,CATEGORICAL"
)

// langfuseEpoch is the lower time bound sent when Since is zero: the experiment lists require one.
var langfuseEpoch = time.Unix(0, 0).UTC()

// LangfuseDatasetName is the bobr name of the Langfuse dataset name: langfuse.<name> when the name,
// lowercased, is already a valid name of at most 110 characters; else langfuse.<slug>-<first 8 hex
// characters of sha256 of the name>, the slug being the name lowercased with every run of characters outside
// a-z, 0-9, '.', '_' and '-' made one '-', trimmed of '-' and cut to 100 characters. The rule is fixed, so a
// second import writes the same datasets.
func LangfuseDatasetName(name string) string {
	lower := strings.ToLower(name)
	if core.ValidName(lower) && len(lower) <= 110 {
		return "langfuse." + lower
	}
	var slug strings.Builder
	dash := false
	for _, r := range lower {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			slug.WriteRune(r)
			dash = false
		case !dash:
			slug.WriteByte('-')
			dash = true
		}
	}
	s := strings.Trim(slug.String(), "-")
	s = s[:min(len(s), 100)] // ASCII only, so a byte cut is a character cut
	sum := sha256.Sum256([]byte(name))
	if s == "" {
		return "langfuse." + hex.EncodeToString(sum[:4])
	}
	return "langfuse." + s + "-" + hex.EncodeToString(sum[:4])
}

// langfuseCaseID is the case id of a dataset item: lf-<item id> when that is a valid name, else lf-<first 16
// hex characters of sha256 of the item id>.
func langfuseCaseID(itemID string) string {
	if id := "lf-" + itemID; core.ValidName(id) {
		return id
	}
	sum := sha256.Sum256([]byte(itemID))
	return "lf-" + hex.EncodeToString(sum[:8])
}

// ReadLangfuse reads the datasets o names (all when none), their active items as cases, their runs that
// were active at or after o.Since with every item of each and its scores, and the scores made at or after
// o.Since. A refused key and a dataset o names that Langfuse lacks are errors that wrap core.ErrInvalid.
func ReadLangfuse(ctx context.Context, o LangfuseOptions) (*LangfuseBatch, error) {
	c := &langfuseClient{base: strings.TrimRight(o.URL, "/"), user: o.PublicKey, pass: o.SecretKey, http: cmp.Or(o.HTTP, http.DefaultClient)}
	b := &LangfuseBatch{Datasets: []LangfuseDataset{}, Runs: []LangfuseRun{}, Scores: []LangfuseScore{}, Capped: []string{}}
	datasets, err := c.datasets(ctx, o.Datasets, b)
	if err != nil {
		return nil, err
	}
	from := langfuseEpoch
	if !o.Since.IsZero() {
		from = o.Since.UTC()
	}
	type readRun struct {
		dataset int // in b.Datasets
		caseOf  map[string]string
		exp     langfuseExperiment
		items   []langfuseRunItem
	}
	var runs []readRun
	noInput, noRuns := 0, false
	for _, ds := range datasets {
		cases, caseOf, skipped, err := c.cases(ctx, ds.Name, b)
		if err != nil {
			return nil, err
		}
		noInput += skipped
		b.Datasets = append(b.Datasets, LangfuseDataset{Name: ds.Name, Cases: cases})
		if noRuns {
			continue
		}
		exps, err := c.experiments(ctx, ds.ID, from, langfuseMaxRuns-len(runs), b)
		var status langfuseStatus
		if errors.As(err, &status) && status.status == http.StatusNotFound {
			// A Langfuse without the experiments API, such as a v3 server that has not turned it on: its
			// datasets and scores still import.
			noRuns = true
			b.Capped = append(b.Capped, "runs: none read, this Langfuse does not serve /api/public/experiments (404)")
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, exp := range exps {
			items, err := c.runItems(ctx, ds.Name, exp, b)
			if err != nil {
				return nil, err
			}
			runs = append(runs, readRun{dataset: len(b.Datasets) - 1, caseOf: caseOf, exp: exp, items: items})
		}
	}
	if noInput > 0 {
		b.Capped = append(b.Capped, fmt.Sprintf("items without input: %d", noInput))
	}
	if b.Scores, err = c.scores(ctx, o.Since, b); err != nil {
		return nil, err
	}
	byTrace := map[string][]LangfuseScore{}
	for _, s := range b.Scores {
		if s.TraceID != "" {
			byTrace[s.TraceID] = append(byTrace[s.TraceID], s)
		}
	}
	for _, r := range runs {
		ds := b.Datasets[r.dataset]
		b.Runs = append(b.Runs, LangfuseRun{Dataset: ds.Name, Run: langfuseRun(ds, r.caseOf, r.exp, r.items, byTrace)})
	}
	return b, nil
}

// langfuseRun is one run: a result per run item whose dataset item is a case, its repeat counting the run
// items of the same case in start order, its scores those on the run item's trace and its score their mean,
// each value clamped to [0, 1]. A run item's scores are those the scores list holds for its trace, then those
// Langfuse gave with the run item that the list does not hold (past its limit), each score once: the list's
// copy holds the comment, the run item's does not.
func langfuseRun(ds LangfuseDataset, caseOf map[string]string, exp langfuseExperiment, items []langfuseRunItem, byTrace map[string][]LangfuseScore) Run {
	candidate := langfuseCandidate(exp.Name)
	run := Run{Name: ds.Name + "/" + exp.Name, Candidates: []string{candidate}, Cases: ds.Cases}
	slices.SortStableFunc(items, func(a, b langfuseRunItem) int { return a.StartTime.Compare(b.StartTime) })
	repeats := map[string]int{}
	for _, it := range items {
		caseID, ok := caseOf[it.ItemID]
		if !ok {
			continue // an archived item, one with no input, or one past the limit
		}
		res := core.EvalResult{CaseID: caseID, Candidate: candidate, Repeat: repeats[caseID], Status: core.ResultOK, State: core.StateUnscored}
		repeats[caseID]++
		var total float64
		n := 0
		seen := map[string]bool{}
		add := func(s LangfuseScore) {
			sc := s.Score
			if seen[sc.ExternalID] {
				return
			}
			seen[sc.ExternalID] = true
			sc.ExternalID = "" // the external id is the call score's: a result's score has none
			res.Scores = append(res.Scores, sc)
			if sc.Value != nil {
				total += min(max(*sc.Value, 0), 1)
				n++
			}
		}
		if it.TraceID != "" {
			for _, s := range byTrace[it.TraceID] {
				add(s)
			}
		}
		for _, s := range it.Scores {
			if slices.Contains(strings.Split(langfuseScoreTypes, ","), strings.ToUpper(s.DataType)) {
				add(langfuseScore(s))
			}
		}
		if n > 0 {
			mean := total / float64(n)
			res.Score, res.State = &mean, core.StateScored
		}
		run.Results = append(run.Results, res)
	}
	return run
}

// langfuseCandidate is a run's candidate, langfuse:<run> without control characters, cut to 128 bytes on a
// character boundary.
func langfuseCandidate(run string) string {
	c := "langfuse:" + strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, run)
	for len(c) > 128 {
		_, size := utf8.DecodeLastRuneInString(c)
		c = c[:len(c)-size]
	}
	return c
}

// langfuseInput is the request an item's input makes, and false when the item has none: a JSON string is
// one user message holding it; an object with a messages list, or a list, of {role, content} with string
// content gives those messages (system, user, assistant; another role is user); any other JSON is one user
// message holding its JSON text.
func langfuseInput(raw json.RawMessage) (core.Request, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return core.Request{}, false
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return langfuseUserText(s), true
	}
	list := raw
	var obj struct {
		Messages json.RawMessage `json:"messages"`
	}
	if raw[0] == '{' && json.Unmarshal(raw, &obj) == nil && obj.Messages != nil {
		list = obj.Messages
	}
	var msgs []langfuseMessage
	if json.Unmarshal(list, &msgs) == nil && len(msgs) > 0 && !slices.ContainsFunc(msgs, func(m langfuseMessage) bool { return m.Content == nil }) {
		req := core.Request{Messages: make([]core.Message, len(msgs))}
		for i, m := range msgs {
			role := core.Role(strings.ToLower(m.Role))
			if role != core.RoleSystem && role != core.RoleAssistant {
				role = core.RoleUser
			}
			req.Messages[i] = core.Message{Role: role, Content: []core.ContentPart{{Type: core.PartText, Text: *m.Content}}}
		}
		return req, true
	}
	var compact bytes.Buffer
	if json.Compact(&compact, raw) != nil {
		return core.Request{}, false
	}
	return langfuseUserText(compact.String()), true
}

func langfuseUserText(text string) core.Request {
	return core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: text}}}}}
}

// langfuseScore converts one score: NUMERIC keeps its value; BOOLEAN is the value 0 or 1 with the choice
// true or false; CATEGORICAL is the choice (when at most 64 characters) with a value only when the answer
// gives a number, else state unscored. The judge is imported:langfuse:<source lowercased>.
func langfuseScore(s langfuseScoreJSON) LangfuseScore {
	sc := core.Score{
		Name: s.Name, Source: core.ScoreSourceImported, Judge: "imported:langfuse:" + strings.ToLower(s.Source),
		State: core.StateUnscored, ExternalID: "langfuse:" + s.ID, CreatedAt: s.Timestamp.UTC(),
	}
	if s.Comment != nil {
		sc.Reason = *s.Comment
	}
	val := bytes.TrimSpace(s.Value)
	given := len(val) > 0 && string(val) != "null" // a JSON null decodes into anything without an error
	var num float64
	isNum := given && json.Unmarshal(val, &num) == nil
	switch strings.ToUpper(s.DataType) {
	case "NUMERIC":
		if isNum {
			sc.Value = &num
		}
	case "BOOLEAN":
		var b bool
		if isBool := given && json.Unmarshal(val, &b) == nil; isBool || isNum {
			b = b || (isNum && num != 0)
			v := 0.0
			if b {
				v = 1
			}
			sc.Value, sc.Choice = &v, strconv.FormatBool(b)
		}
	case "CATEGORICAL":
		var choice string
		if given && json.Unmarshal(val, &choice) == nil && utf8.RuneCountInString(choice) <= langfuseMaxChoice {
			sc.Choice = choice
		}
		if isNum {
			sc.Value = &num
		}
	}
	if sc.Value != nil {
		sc.State = core.StateScored
	}
	out := LangfuseScore{Score: sc}
	if sub := s.Subject; sub != nil {
		switch sub.Kind {
		case "trace":
			out.TraceID = sub.ID
		case "observation":
			out.TraceID, out.ObservationID = sub.TraceID, sub.ID
		}
	}
	return out
}

// What the reader decodes from Langfuse's answers.
type (
	langfuseDatasetJSON struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	langfuseMessage struct {
		Role    string  `json:"role"`
		Content *string `json:"content"` // nil when it is not a string
	}
	langfuseItemJSON struct {
		ID             string          `json:"id"`
		Status         string          `json:"status"`
		Input          json.RawMessage `json:"input"`
		ExpectedOutput json.RawMessage `json:"expectedOutput"`
	}
	langfuseExperiment struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	langfuseRunItem struct {
		TraceID   string              `json:"traceId"`
		StartTime time.Time           `json:"startTime"`
		ItemID    string              `json:"experimentItemId"` // the dataset item
		Scores    []langfuseScoreJSON `json:"scores"`           // the item's and its trace's, with no comment
	}
	langfuseScoreJSON struct {
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		DataType  string          `json:"dataType"`
		Value     json.RawMessage `json:"value"`
		Source    string          `json:"source"`
		Comment   *string         `json:"comment"`
		Timestamp time.Time       `json:"timestamp"`
		Subject   *struct {
			Kind    string `json:"kind"`
			ID      string `json:"id"`
			TraceID string `json:"traceId"`
		} `json:"subject"`
	}
)

// datasets reads the datasets the names pick (all when there are none), up to the limit. A name Langfuse
// lacks is an error.
func (c *langfuseClient) datasets(ctx context.Context, names []string, b *LangfuseBatch) ([]langfuseDatasetJSON, error) {
	var out []langfuseDatasetJSON
	seen := map[string]bool{}
	capped := false
	err := langfuseList(ctx, c, "/api/public/v2/datasets", url.Values{}, false, func(d langfuseDatasetJSON) bool {
		if seen[d.Name] || (len(names) > 0 && !slices.Contains(names, d.Name)) {
			return true
		}
		seen[d.Name] = true
		if len(out) == langfuseMaxDatasets {
			capped = true
			return len(names) > 0 // with names, read on to check each one
		}
		out = append(out, d)
		return true
	})
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if !seen[name] {
			return nil, core.Errorf(core.ErrInvalid, "langfuse has no dataset %s", name)
		}
	}
	if capped {
		b.Capped = append(b.Capped, fmt.Sprintf("datasets: %d", langfuseMaxDatasets))
	}
	return out, nil
}

// cases reads a dataset's items as cases, up to the limit, skipping archived ones and those with no input
// (counted in noInput). caseOf maps an item id to its case id.
func (c *langfuseClient) cases(ctx context.Context, dataset string, b *LangfuseBatch) (cases []core.Case, caseOf map[string]string, noInput int, err error) {
	cases, caseOf = []core.Case{}, map[string]string{}
	ids := map[string]bool{}
	err = langfuseList(ctx, c, "/api/public/dataset-items", url.Values{"datasetName": {dataset}}, false, func(it langfuseItemJSON) bool {
		if strings.EqualFold(it.Status, "ARCHIVED") || caseOf[it.ID] != "" {
			return true
		}
		input, ok := langfuseInput(it.Input)
		if !ok {
			noInput++
			return true
		}
		if len(cases) == langfuseMaxItems {
			b.Capped = append(b.Capped, fmt.Sprintf("items in %s: %d", dataset, langfuseMaxItems))
			return false
		}
		id := langfuseCaseID(it.ID)
		if ids[id] {
			return true
		}
		ids[id], caseOf[it.ID] = true, id
		cs := core.Case{ID: id, Input: input}
		if exp := bytes.TrimSpace(it.ExpectedOutput); len(exp) > 0 && string(exp) != "null" {
			cs.Expected = exp
		}
		cases = append(cases, cs)
		return true
	})
	return cases, caseOf, noInput, err
}

// experiments reads a dataset's runs active at or after from, at most room of them.
func (c *langfuseClient) experiments(ctx context.Context, datasetID string, from time.Time, room int, b *LangfuseBatch) ([]langfuseExperiment, error) {
	var out []langfuseExperiment
	q := url.Values{"fromStartTime": {from.Format(time.RFC3339Nano)}, "datasetId": {datasetID}}
	err := langfuseList(ctx, c, "/api/public/experiments", q, true, func(e langfuseExperiment) bool {
		if len(out) >= room {
			if !slices.Contains(b.Capped, fmt.Sprintf("runs: %d", langfuseMaxRuns)) {
				b.Capped = append(b.Capped, fmt.Sprintf("runs: %d", langfuseMaxRuns))
			}
			return false
		}
		out = append(out, e)
		return true
	})
	return out, err
}

// runItems reads every item of a run, up to the limit.
func (c *langfuseClient) runItems(ctx context.Context, dataset string, exp langfuseExperiment, b *LangfuseBatch) ([]langfuseRunItem, error) {
	var out []langfuseRunItem
	q := url.Values{"fromStartTime": {langfuseEpoch.Format(time.RFC3339)}, "experimentId": {exp.ID}, "fields": {"core,scores"},
		"scoreLimit": {strconv.Itoa(langfuseItemScores)}}
	err := langfuseList(ctx, c, "/api/public/experiment-items", q, true, func(it langfuseRunItem) bool {
		if len(out) == langfuseMaxRunItems {
			b.Capped = append(b.Capped, fmt.Sprintf("run items in %s/%s: %d", dataset, exp.Name, langfuseMaxRunItems))
			return false
		}
		out = append(out, it)
		return true
	})
	return out, err
}

// scores reads the numeric, boolean and categorical scores made at or after since, up to the limit.
func (c *langfuseClient) scores(ctx context.Context, since time.Time, b *LangfuseBatch) ([]LangfuseScore, error) {
	out := []LangfuseScore{}
	q := url.Values{"fields": {"details,subject"}, "dataType": {langfuseScoreTypes}}
	if !since.IsZero() {
		q.Set("fromTimestamp", since.UTC().Format(time.RFC3339Nano))
	}
	err := langfuseList(ctx, c, "/api/public/v3/scores", q, true, func(s langfuseScoreJSON) bool {
		if len(out) == langfuseMaxScores {
			b.Capped = append(b.Capped, fmt.Sprintf("scores: %d", langfuseMaxScores))
			return false
		}
		out = append(out, langfuseScore(s))
		return true
	})
	return out, err
}

// langfuseClient speaks Langfuse's public API with Basic auth: the public key as the user, the secret key as
// the password.
type langfuseClient struct {
	base, user, pass string
	http             *http.Client
}

// langfuseList reads a list page by page, handing each element to each until it answers false. A page list
// (cursor false) asks for page 1, 2 and on until a short page or the last page; a cursor list sends the
// cursor each answer gives until one gives none.
func langfuseList[T any](ctx context.Context, c *langfuseClient, path string, q url.Values, cursor bool, each func(T) bool) error {
	q.Set("limit", strconv.Itoa(langfusePageSize))
	seen := map[string]bool{}
	for page := 1; ; page++ {
		if page > langfuseMaxPages {
			return fmt.Errorf("langfuse: GET %s: more than %d pages", path, langfuseMaxPages)
		}
		if !cursor {
			q.Set("page", strconv.Itoa(page))
		}
		var ans struct {
			Data []T `json:"data"`
			Meta struct {
				TotalPages int    `json:"totalPages"`
				Cursor     string `json:"cursor"`
			} `json:"meta"`
		}
		status, err := c.get(ctx, path, q, &ans)
		if err != nil {
			return err
		}
		if ans.Data == nil {
			return langfuseNotJSON(path, status)
		}
		for _, v := range ans.Data {
			if !each(v) {
				return nil
			}
		}
		if cursor {
			next := ans.Meta.Cursor
			if next == "" || len(ans.Data) == 0 || seen[next] {
				return nil
			}
			seen[next] = true
			q.Set("cursor", next)
		} else if len(ans.Data) < langfusePageSize || page >= ans.Meta.TotalPages {
			return nil
		}
	}
}

// get sends one GET and decodes its answer into v. A 429 or a 503 is retried up to 3 times, after
// Retry-After seconds (at most 10) or 1, 2 and 4 seconds.
func (c *langfuseClient) get(ctx context.Context, path string, q url.Values, v any) (int, error) {
	for attempt := 0; ; attempt++ {
		status, retryAfter, body, err := c.once(ctx, path, q)
		if err != nil {
			return 0, fmt.Errorf("langfuse: GET %s: unreachable", path)
		}
		switch {
		case (status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable) && attempt < langfuseRetries:
			t := time.NewTimer(langfuseWait(attempt, retryAfter))
			select {
			case <-ctx.Done():
				t.Stop()
				return 0, fmt.Errorf("langfuse: GET %s: unreachable", path)
			case <-t.C:
			}
			continue
		case status == http.StatusUnauthorized || status == http.StatusForbidden:
			return status, core.Errorf(core.ErrInvalid, "langfuse refused the keys (%d)", status)
		case status < 200 || status > 299:
			return status, langfuseStatus{path: path, status: status}
		}
		if json.Unmarshal(body, v) != nil {
			return status, langfuseNotJSON(path, status)
		}
		return status, nil
	}
}

// langfuseWait is how long a retry waits: Retry-After seconds (at most 10) when the answer gives a number,
// else 1, 2 and 4 seconds for the attempts 0, 1 and 2.
func langfuseWait(attempt int, retryAfter string) time.Duration {
	if n, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && n >= 0 {
		return time.Duration(min(n, langfuseMaxRetryAfter)) * langfuseRetryUnit
	}
	return time.Duration(1<<attempt) * langfuseRetryUnit
}

// langfuseStatus is the error of an answer outside 2xx that is not a refused key.
type langfuseStatus struct {
	path   string
	status int
}

func (e langfuseStatus) Error() string { return fmt.Sprintf("langfuse: GET %s: %d", e.path, e.status) }

// once sends one GET and reads at most langfuseMaxBody bytes of its answer.
func (c *langfuseClient) once(ctx context.Context, path string, q url.Values) (status int, retryAfter string, body []byte, err error) {
	ctx, cancel := context.WithTimeout(ctx, langfuseTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path+"?"+q.Encode(), nil)
	if err != nil {
		return 0, "", nil, err
	}
	req.SetBasicAuth(c.user, c.pass)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, "", nil, err
	}
	defer resp.Body.Close()
	body, err = io.ReadAll(io.LimitReader(resp.Body, langfuseMaxBody))
	if err != nil {
		return 0, "", nil, err
	}
	return resp.StatusCode, resp.Header.Get("Retry-After"), body, nil
}

// langfuseNotJSON is the error of an answer that is not the JSON expected.
func langfuseNotJSON(path string, status int) error {
	return fmt.Errorf("langfuse: GET %s: %d, not the JSON expected", path, status)
}
