// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package importers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/importers/langfusetest"
)

// lfOptions are the options that read lf with its keys.
func lfOptions(lf *langfusetest.Server) LangfuseOptions {
	return LangfuseOptions{URL: lf.URL + "/", PublicKey: langfusetest.PublicKey, SecretKey: langfusetest.SecretKey, HTTP: http.DefaultClient}
}

// lfPaging lowers the page size to 2 for the test, so every list is read over several pages, and makes
// retries wait nothing.
func lfPaging(t *testing.T) {
	t.Helper()
	size, unit := langfusePageSize, langfuseRetryUnit
	langfusePageSize, langfuseRetryUnit = 2, 0
	t.Cleanup(func() { langfusePageSize, langfuseRetryUnit = size, unit })
}

// lfText is a request's messages as role: text lines.
func lfText(r core.Request) string {
	var lines []string
	for _, m := range r.Messages {
		lines = append(lines, string(m.Role)+": "+m.Content[0].Text)
	}
	return strings.Join(lines, "\n")
}

func TestReadLangfuse(t *testing.T) {
	lfPaging(t)
	lf := langfusetest.Start(t)
	b, err := ReadLangfuse(context.Background(), lfOptions(lf))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Datasets) != 2 || b.Datasets[0].Name != "Support Gold" || b.Datasets[1].Name != "smoke" || len(b.Capped) != 0 {
		t.Fatalf("datasets %+v, capped %v", b.Datasets, b.Capped)
	}
	gold, smoke := b.Datasets[0].Cases, b.Datasets[1].Cases
	if len(gold) != 3 || len(smoke) != 2 {
		t.Fatalf("Support Gold has %d cases and smoke %d, want 3 (the archived item skipped) and 2", len(gold), len(smoke))
	}
	want := map[string]string{
		"lf-it-1": "user: How do I reset my password?",
		"lf-it-2": "system: You answer support questions.\nuser: Where is my order?",
		"lf-it-3": "user: Cancel my plan.\nassistant: Which plan?\nuser: The yearly one.",
		"lf-s-1":  "user: Say hello.",
		"lf-s-2":  `user: {"topic":"billing","priority":2}`,
	}
	for _, c := range slices.Concat(gold, smoke) {
		if got := lfText(c.Input); got != want[c.ID] {
			t.Errorf("case %s input %q, want %q", c.ID, got, want[c.ID])
		}
		if wantExp := c.ID == "lf-it-1"; (c.Expected != nil) != wantExp || c.Recorded != nil {
			t.Errorf("case %s expected %s, recorded %v", c.ID, c.Expected, c.Recorded)
		}
	}
	var exp struct {
		Answer string `json:"answer"`
	}
	if err := json.Unmarshal(gold[0].Expected, &exp); err != nil || exp.Answer != "Use the reset link on the sign-in page." {
		t.Fatalf("it-1's expected answer %s", gold[0].Expected)
	}

	if len(b.Runs) != 1 {
		t.Fatalf("%d runs, want 1", len(b.Runs))
	}
	run := b.Runs[0]
	if run.Dataset != "Support Gold" || run.Run.Name != "Support Gold/baseline" || !slices.Equal(run.Run.Candidates, []string{"langfuse:baseline"}) ||
		len(run.Run.Cases) != 3 || len(run.Run.Results) != 3 {
		t.Fatalf("run %+v", run)
	}
	type wantResult struct {
		caseID, state, scoreName, choice, judge string
		value, score                            *float64
	}
	one, zero := 1.0, 0.0
	for i, w := range []wantResult{
		{"lf-it-1", core.StateScored, "helpful", "", "imported:langfuse:annotation", &one, &one},
		{"lf-it-2", core.StateScored, "correct", "false", "imported:langfuse:eval", &zero, &zero},
		{"lf-it-3", core.StateUnscored, "tone", "formal", "imported:langfuse:api", nil, nil},
	} {
		r := run.Run.Results[i]
		if r.CaseID != w.caseID || r.Candidate != "langfuse:baseline" || r.Repeat != 0 || r.Status != core.ResultOK || r.State != w.state ||
			r.Output != nil || !floatIs(r.Score, w.score) || len(r.Scores) != 1 {
			t.Fatalf("result %d: %+v", i, r)
		}
		sc := r.Scores[0]
		wantState := core.StateScored
		if w.value == nil {
			wantState = core.StateUnscored
		}
		if sc.Name != w.scoreName || sc.Choice != w.choice || sc.Judge != w.judge || sc.Source != core.ScoreSourceImported ||
			sc.State != wantState || !floatIs(sc.Value, w.value) || sc.ExternalID != "" {
			t.Fatalf("result %d's score: %+v", i, sc)
		}
	}

	if len(b.Scores) != 4 {
		t.Fatalf("%d scores, want 4", len(b.Scores))
	}
	for i, w := range []struct{ trace, obs, id, reason string }{
		{"tr-1", "", "langfuse:sc-1", "Clear and correct."},
		{"tr-2", "", "langfuse:sc-2", ""},
		{"tr-3", "obs-3", "langfuse:sc-3", "Polite throughout."},
		{"tr-9", "", "langfuse:sc-4", ""},
	} {
		s := b.Scores[i]
		if s.TraceID != w.trace || s.ObservationID != w.obs || s.Score.ExternalID != w.id || s.Score.Reason != w.reason || s.Score.CreatedAt.IsZero() {
			t.Errorf("score %d: %+v", i, s)
		}
	}
	// Every list was read over pages of 2: three pages of items (four and two), and two of scores by cursor.
	var itemPages, scorePages int
	for _, p := range lf.Paths() {
		itemPages += strings.Count(p, "/api/public/dataset-items?")
		scorePages += strings.Count(p, "/api/public/v3/scores?")
	}
	if itemPages != 3 || scorePages != 2 {
		t.Fatalf("read %d pages of items and %d of scores, want 3 and 2: %v", itemPages, scorePages, lf.Paths())
	}
}

// floatIs reports whether a and b are both nil or both the same value.
func floatIs(a, b *float64) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

func TestReadLangfuseFilters(t *testing.T) {
	lfPaging(t)
	lf := langfusetest.Start(t)
	o := lfOptions(lf)
	o.Datasets = []string{"smoke"}
	b, err := ReadLangfuse(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Datasets) != 1 || b.Datasets[0].Name != "smoke" || len(b.Datasets[0].Cases) != 2 || len(b.Runs) != 0 {
		t.Fatalf("with smoke only: %+v", b)
	}
	for _, p := range lf.Paths() {
		if strings.Contains(p, "Support") {
			t.Fatalf("read Support Gold's %s", p)
		}
	}

	o.Datasets = []string{"smoke", "nope"}
	if _, err := ReadLangfuse(context.Background(), o); err == nil || err.Error() != "langfuse has no dataset nope" {
		t.Fatalf("an unknown dataset: %v", err)
	}

	lf = langfusetest.Start(t)
	o = lfOptions(lf)
	o.Since = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	if b, err = ReadLangfuse(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if len(b.Datasets) != 2 || len(b.Runs) != 0 || len(b.Scores) != 0 {
		t.Fatalf("since after the run: %d datasets, %d runs, %d scores", len(b.Datasets), len(b.Runs), len(b.Scores))
	}
	var fromTimestamp, fromStartTime bool
	for _, p := range lf.Paths() {
		fromTimestamp = fromTimestamp || (strings.HasPrefix(p, "/api/public/v3/scores?") && strings.Contains(p, "fromTimestamp=2026-03-01T00%3A00%3A00Z"))
		fromStartTime = fromStartTime || (strings.HasPrefix(p, "/api/public/experiments?") && strings.Contains(p, "fromStartTime=2026-03-01T00%3A00%3A00Z"))
	}
	if !fromTimestamp || !fromStartTime {
		t.Fatalf("since was not sent: %v", lf.Paths())
	}
}

func TestReadLangfuseErrors(t *testing.T) {
	lfPaging(t)
	lf := langfusetest.Start(t)
	secret := func(t *testing.T, err error) {
		t.Helper()
		for _, s := range []string{langfusetest.SecretKey, langfusetest.PublicKey, "wrong-key", langfusetest.FailBody, "stand-in"} {
			if strings.Contains(err.Error(), s) {
				t.Fatalf("the error %q holds %q", err, s)
			}
		}
	}

	o := lfOptions(lf)
	o.SecretKey = "wrong-key"
	_, err := ReadLangfuse(context.Background(), o)
	if err == nil || err.Error() != "langfuse refused the keys (401)" || !strings.Contains(err.Error(), "401") {
		t.Fatalf("wrong keys: %v", err)
	}
	secret(t, err)

	lf.FailNext(http.StatusInternalServerError)
	_, err = ReadLangfuse(context.Background(), lfOptions(lf))
	if err == nil || err.Error() != "langfuse: GET /api/public/v2/datasets: 500" {
		t.Fatalf("a 500: %v", err)
	}
	secret(t, err)

	lf.Fail429Once()
	if _, err := ReadLangfuse(context.Background(), lfOptions(lf)); err != nil {
		t.Fatalf("a 429 then a 200: %v", err)
	}
	for range 4 {
		lf.FailNext(http.StatusServiceUnavailable)
	}
	if _, err := ReadLangfuse(context.Background(), lfOptions(lf)); err == nil || err.Error() != "langfuse: GET /api/public/v2/datasets: 503" {
		t.Fatalf("four 503s: %v", err)
	}

	lf.Close()
	_, err = ReadLangfuse(context.Background(), lfOptions(lf))
	if err == nil || err.Error() != "langfuse: GET /api/public/v2/datasets: unreachable" {
		t.Fatalf("a closed server: %v", err)
	}
}

func TestReadLangfuseNotJSON(t *testing.T) {
	for _, body := range []string{`not json`, `{"meta":{}}`, `{"data":"x"}`, `{"data":[{"name":5}]}`} {
		hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
		_, err := ReadLangfuse(context.Background(), LangfuseOptions{URL: hs.URL, HTTP: http.DefaultClient})
		hs.Close()
		if err == nil || err.Error() != "langfuse: GET /api/public/v2/datasets: 200, not the JSON expected" {
			t.Errorf("an answer of %s: %v", body, err)
		}
	}
	// A path in the URL is kept: a Langfuse under a sub-path.
	lf := langfusetest.Start(t)
	o := lfOptions(lf)
	o.URL = lf.URL + "/sub/"
	if _, err := ReadLangfuse(context.Background(), o); err == nil || err.Error() != "langfuse: GET /api/public/v2/datasets: 404" {
		t.Fatalf("under a sub-path: %v", err)
	}
	if paths := lf.Paths(); len(paths) != 1 || !strings.HasPrefix(paths[0], "/sub/api/public/v2/datasets?") {
		t.Fatalf("under a sub-path, read %v", paths)
	}
}

func TestReadLangfuseCaps(t *testing.T) {
	lfPaging(t)
	limits := []*int{&langfuseMaxDatasets, &langfuseMaxItems, &langfuseMaxRuns, &langfuseMaxRunItems, &langfuseMaxScores}
	saved := make([]int, len(limits))
	for i, l := range limits {
		saved[i] = *l
	}
	t.Cleanup(func() {
		for i, l := range limits {
			*l = saved[i]
		}
	})
	langfuseMaxDatasets, langfuseMaxItems, langfuseMaxRuns, langfuseMaxRunItems, langfuseMaxScores = 1, 2, 1, 2, 3
	lf := langfusetest.Start(t)
	lf.Experiments = append(lf.Experiments, langfusetest.Experiment{ID: "exp-2", Name: "candidate", DatasetID: "ds-1",
		StartTime: time.Date(2026, 2, 2, 10, 0, 0, 0, time.UTC), EndTime: time.Date(2026, 2, 2, 10, 5, 0, 0, time.UTC)})
	lf.Items = append([]langfusetest.Item{{ID: "it-5", Status: "ACTIVE", DatasetName: "Support Gold"}}, lf.Items...) // no input
	b, err := ReadLangfuse(context.Background(), lfOptions(lf))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"datasets: 1", "items in Support Gold: 2", "runs: 1", "run items in Support Gold/baseline: 2", "items without input: 1", "scores: 3"}
	if !slices.Equal(b.Capped, want) {
		t.Fatalf("capped %q, want %q", b.Capped, want)
	}
	if len(b.Datasets) != 1 || len(b.Datasets[0].Cases) != 2 || len(b.Runs) != 1 || len(b.Scores) != 3 {
		t.Fatalf("%d datasets, %d runs, %d scores", len(b.Datasets), len(b.Runs), len(b.Scores))
	}
	// Two run items were read, newest first: it-3's, whose item is past the items limit, and it-2's.
	if r := b.Runs[0].Run.Results; len(r) != 1 || r[0].CaseID != "lf-it-2" {
		t.Fatalf("results %+v, want lf-it-2's only", r)
	}
}

// Run items of the same dataset item are repeats 0, 1 and 2 in start order, whatever order Langfuse lists them in.
func TestReadLangfuseRepeats(t *testing.T) {
	lfPaging(t)
	lf := langfusetest.Start(t)
	at := func(m int) time.Time { return time.Date(2026, 2, 1, 10, m, 0, 0, time.UTC) }
	lf.RunItems = append(lf.RunItems,
		langfusetest.ExperimentItem{ID: "obs-1c", TraceID: "tr-1c", StartTime: at(10), ExperimentID: "exp-1", ExperimentName: "baseline", ExperimentItemID: "it-1"},
		langfusetest.ExperimentItem{ID: "obs-1b", TraceID: "tr-1b", StartTime: at(5), ExperimentID: "exp-1", ExperimentName: "baseline", ExperimentItemID: "it-1"})
	for trace, v := range map[string]float64{"tr-1b": 0.25, "tr-1c": 0.75} {
		lf.Scores = append(lf.Scores, langfusetest.Score{ID: "sc-" + trace, Name: "helpful", DataType: "NUMERIC", Value: v, Source: "EVAL",
			Subject: &langfusetest.Subject{Kind: "trace", ID: trace}, Timestamp: at(30)})
	}
	b, err := ReadLangfuse(context.Background(), lfOptions(lf))
	if err != nil {
		t.Fatal(err)
	}
	var got []float64
	for _, r := range b.Runs[0].Run.Results {
		if r.CaseID == "lf-it-1" {
			if r.Repeat != len(got) || r.Score == nil {
				t.Fatalf("lf-it-1's result %d: %+v", len(got), r)
			}
			got = append(got, *r.Score)
		}
	}
	if !slices.Equal(got, []float64{1, 0.25, 0.75}) {
		t.Fatalf("lf-it-1's repeats 0, 1 and 2 score %v, want tr-1's 1, tr-1b's 0.25 and tr-1c's 0.75", got)
	}
}

// A result's scores come with its run item too, so a run past the scores limit is still scored. The scores
// list's copy wins, since only it holds the comment; a text score is no score.
func TestReadLangfuseRunScoresPastTheScoresLimit(t *testing.T) {
	lfPaging(t)
	saved := langfuseMaxScores
	langfuseMaxScores = 1
	t.Cleanup(func() { langfuseMaxScores = saved })
	lf := langfusetest.Start(t)
	lf.Scores = append(lf.Scores, langfusetest.Score{ID: "sc-text", Name: "note", DataType: "TEXT", Value: "Fine.", Source: "ANNOTATION",
		Subject: &langfusetest.Subject{Kind: "trace", ID: "tr-2"}, Timestamp: time.Date(2026, 2, 1, 11, 9, 0, 0, time.UTC)})
	b, err := ReadLangfuse(context.Background(), lfOptions(lf))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Scores) != 1 || !slices.Contains(b.Capped, "scores: 1") {
		t.Fatalf("%d scores, capped %v", len(b.Scores), b.Capped)
	}
	results := b.Runs[0].Run.Results
	for i, w := range []struct{ name, choice, reason, state string }{
		{"helpful", "", "Clear and correct.", core.StateScored},
		{"correct", "false", "", core.StateScored},
		{"tone", "formal", "", core.StateUnscored},
	} {
		r := results[i]
		if r.State != w.state || len(r.Scores) != 1 {
			t.Fatalf("result %d: %+v", i, r)
		}
		if sc := r.Scores[0]; sc.Name != w.name || sc.Choice != w.choice || sc.Reason != w.reason || sc.ExternalID != "" || sc.CreatedAt.IsZero() {
			t.Fatalf("result %d's score: %+v", i, sc)
		}
	}
	for _, p := range lf.Paths() {
		if strings.HasPrefix(p, "/api/public/experiment-items?") && !strings.Contains(p, "fields=core%2Cscores") {
			t.Fatalf("run items read without their scores: %s", p)
		}
	}
}

// A Langfuse that does not serve the experiments API still gives its datasets and scores; the cut is noted.
func TestReadLangfuseNoExperimentsAPI(t *testing.T) {
	lf := langfusetest.Start(t)
	lf.NoExperiments = true
	b, err := ReadLangfuse(context.Background(), lfOptions(lf))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"runs: none read, this Langfuse does not serve /api/public/experiments (404)"}
	if len(b.Datasets) != 2 || len(b.Runs) != 0 || len(b.Scores) != 4 || !slices.Equal(b.Capped, want) {
		t.Fatalf("%d datasets, %d runs, %d scores, capped %q", len(b.Datasets), len(b.Runs), len(b.Scores), b.Capped)
	}
	asked := 0
	for _, p := range lf.Paths() {
		asked += strings.Count(p, "/api/public/experiments?")
	}
	if asked != 1 {
		t.Fatalf("asked for experiments %d times, want once", asked)
	}
}

// A server that keeps reporting more pages is read up to the page limit, then refused.
func TestReadLangfusePageLimit(t *testing.T) {
	lfPaging(t)
	saved := langfuseMaxPages
	langfuseMaxPages = 3
	t.Cleanup(func() { langfuseMaxPages = saved })
	pages := 0
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		pages++
		_, _ = w.Write([]byte(`{"data":[{"id":"d","name":"same"},{"id":"d","name":"same"}],"meta":{"totalPages":1000000}}`))
	}))
	t.Cleanup(hs.Close)
	_, err := ReadLangfuse(context.Background(), LangfuseOptions{URL: hs.URL, HTTP: http.DefaultClient})
	if err == nil || err.Error() != "langfuse: GET /api/public/v2/datasets: more than 3 pages" || pages != 3 {
		t.Fatalf("after %d pages: %v", pages, err)
	}
}

func TestLangfuseRetryWait(t *testing.T) {
	for _, c := range []struct {
		attempt    int
		retryAfter string
		want       time.Duration
	}{
		{0, "", time.Second}, {1, "", 2 * time.Second}, {2, "", 4 * time.Second},
		{0, "3", 3 * time.Second}, {0, "0", 0}, {2, "1000", 10 * time.Second},
		{1, "-1", 2 * time.Second}, {0, "Wed, 21 Oct 2026 07:28:00 GMT", time.Second},
	} {
		if got := langfuseWait(c.attempt, c.retryAfter); got != c.want {
			t.Errorf("attempt %d with Retry-After %q waits %v, want %v", c.attempt, c.retryAfter, got, c.want)
		}
	}
}

func TestLangfuseCandidate(t *testing.T) {
	if got := langfuseCandidate("night\tly\n run\x7f"); got != "langfuse:nightly run" {
		t.Fatalf("a run name with control characters is candidate %q", got)
	}
	if got := langfuseCandidate(strings.Repeat("é", 100)); len(got) > 128 || !utf8.ValidString(got) {
		t.Fatalf("a long run name is candidate %q (%d bytes)", got, len(got))
	}
}

func TestLangfuseDatasetName(t *testing.T) {
	hashed := regexp.MustCompile(`^langfuse\.support-gold-[0-9a-f]{8}$`)
	long := strings.Repeat("Ab ", 60)
	for _, c := range []struct{ in, want string }{
		{"smoke", "langfuse.smoke"},
		{"Smoke", "langfuse.smoke"},
		{"qa_set-2.v1", "langfuse.qa_set-2.v1"},
	} {
		if got := LangfuseDatasetName(c.in); got != c.want {
			t.Errorf("LangfuseDatasetName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	gold := LangfuseDatasetName("Support Gold")
	if !hashed.MatchString(gold) || LangfuseDatasetName("Support Gold") != gold || LangfuseDatasetName("support gold") == gold {
		t.Fatalf("Support Gold is %q", gold)
	}
	for _, name := range []string{"Support Gold", "smoke", long, "  --Ünïcode!! name--  ", "日本語", strings.Repeat("a", 111), "-x"} {
		if got := LangfuseDatasetName(name); !core.ValidName(got) || !strings.HasPrefix(got, "langfuse.") {
			t.Errorf("LangfuseDatasetName(%q) = %q, not a valid name", name, got)
		}
	}
	if got := LangfuseDatasetName(long); len(got) != len("langfuse.")+100+1+8 {
		t.Errorf("a long name is %q (%d characters)", got, len(got))
	}
	if got := LangfuseDatasetName("日本語"); !regexp.MustCompile(`^langfuse\.[0-9a-f]{8}$`).MatchString(got) {
		t.Errorf("a name with no letter a-z is %q", got)
	}
}

func TestLangfuseCaseID(t *testing.T) {
	if got := langfuseCaseID("it-1"); got != "lf-it-1" {
		t.Fatalf("it-1 is %q", got)
	}
	for _, id := range []string{"IT/1", strings.Repeat("a", 126), "clx 1"} {
		got := langfuseCaseID(id)
		if !regexp.MustCompile(`^lf-[0-9a-f]{16}$`).MatchString(got) || got != langfuseCaseID(id) {
			t.Errorf("item id %q is case %q", id, got)
		}
	}
}

func TestLangfuseInput(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`"hi"`, "user: hi"},
		{`[{"role":"system","content":"s"},{"role":"Assistant","content":"a"},{"role":"bot","content":"b"}]`, "system: s\nassistant: a\nuser: b"},
		{`{"messages":[{"role":"user","content":"q"}],"other":1}`, "user: q"},
		{`[{"role":"user","content":[{"type":"text","text":"x"}]}]`, `user: [{"role":"user","content":[{"type":"text","text":"x"}]}]`},
		{`[{"role":"user"}]`, `user: [{"role":"user"}]`},
		{`[]`, "user: []"},
		{`{"messages":"not a list"}`, `user: {"messages":"not a list"}`},
		{` 42 `, "user: 42"},
	} {
		req, ok := langfuseInput(json.RawMessage(c.in))
		if got := lfText(req); !ok || got != c.want {
			t.Errorf("input %s: %v %q, want %q", c.in, ok, got, c.want)
		}
	}
	for _, in := range []string{"", "null", " null "} {
		if _, ok := langfuseInput(json.RawMessage(in)); ok {
			t.Errorf("input %q has an input", in)
		}
	}
}

func TestLangfuseScoreValues(t *testing.T) {
	score := func(dataType, value string) core.Score {
		return langfuseScore(langfuseScoreJSON{ID: "s", Name: "n", DataType: dataType, Value: json.RawMessage(value), Source: "EVAL"}).Score
	}
	two := 2.0
	for _, c := range []struct {
		dataType, value, choice, state string
		want                           *float64
	}{
		{"NUMERIC", "2", "", core.StateScored, &two},
		{"NUMERIC", "null", "", core.StateUnscored, nil},
		{"BOOLEAN", "true", "true", core.StateScored, ptr(1)},
		{"BOOLEAN", "1", "true", core.StateScored, ptr(1)},
		{"BOOLEAN", "null", "", core.StateUnscored, nil},
		{"CATEGORICAL", `"formal"`, "formal", core.StateUnscored, nil},
		{"CATEGORICAL", `"` + strings.Repeat("x", 65) + `"`, "", core.StateUnscored, nil},
		{"CATEGORICAL", `0.5`, "", core.StateScored, ptr(0.5)},
	} {
		sc := score(c.dataType, c.value)
		if sc.Choice != c.choice || sc.State != c.state || !floatIs(sc.Value, c.want) {
			t.Errorf("%s %s: %+v", c.dataType, c.value, sc)
		}
	}
	// A value outside [0, 1] is kept on the score, and clamped in the result's mean.
	numeric := func(id, value string) LangfuseScore {
		return langfuseScore(langfuseScoreJSON{ID: id, Name: "n", DataType: "NUMERIC", Value: json.RawMessage(value), Source: "EVAL"})
	}
	run := langfuseRun(LangfuseDataset{Name: "d"}, map[string]string{"it": "lf-it"}, langfuseExperiment{Name: "r"},
		[]langfuseRunItem{{TraceID: "t", ItemID: "it"}}, map[string][]LangfuseScore{"t": {numeric("a", "2"), numeric("b", "0")}})
	if r := run.Results[0]; *r.Scores[0].Value != 2 || *r.Score != 0.5 {
		t.Fatalf("a value of 2 and one of 0: %+v", r)
	}
}

func ptr(v float64) *float64 { return &v }
