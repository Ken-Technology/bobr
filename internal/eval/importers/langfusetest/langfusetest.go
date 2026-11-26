// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package langfusetest is a stand-in of Langfuse's public API for tests: an httptest server that answers
// the endpoints bobr eval import langfuse reads, from invented data, with the keys pk-test and sk-test.
package langfusetest

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The keys the stand-in takes, as Basic auth: the public key as the user, the secret key as the password.
const (
	PublicKey = "pk-test"
	SecretKey = "sk-test"
)

// FailBody is the body of every answer the stand-in fails, so a test can check no error repeats it.
const FailBody = `{"message":"stand-in failure body"}`

// Dataset is one Langfuse dataset.
type Dataset struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

// Item is one dataset item. Input and ExpectedOutput are JSON; nil is none.
type Item struct {
	ID             string          `json:"id"`
	Status         string          `json:"status"`
	Input          json.RawMessage `json:"input"`
	ExpectedOutput json.RawMessage `json:"expectedOutput"`
	DatasetName    string          `json:"datasetName"`
	CreatedAt      time.Time       `json:"createdAt"`
}

// Experiment is one dataset run, which Langfuse's API calls an experiment.
type Experiment struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	DatasetID string    `json:"datasetId"`
	StartTime time.Time `json:"startTime"`
	EndTime   time.Time `json:"endTime"`
}

// ExperimentItem is one item of an experiment: the trace that ran one dataset item. Scores is sent with
// fields=scores: the scores on the item's observation and on its trace, every type, with no comment and no
// subject (the endpoint takes neither details nor subject).
type ExperimentItem struct {
	ID               string    `json:"id"` // the item's observation
	TraceID          string    `json:"traceId"`
	StartTime        time.Time `json:"startTime"`
	ExperimentID     string    `json:"experimentId"`
	ExperimentName   string    `json:"experimentName"`
	ExperimentItemID string    `json:"experimentItemId"` // the dataset item
	Scores           []Score   `json:"scores,omitempty"`
}

// Subject is what a score is on: kind trace, observation, session or experiment.
type Subject struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	TraceID string `json:"traceId,omitempty"` // an observation's trace
}

// Score is one score, as Langfuse's v3 scores list answers it. Value is a number, a boolean or a string by
// DataType. Comment is sent with fields=details, Subject with fields=subject.
type Score struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	DataType  string    `json:"dataType"`
	Value     any       `json:"value"`
	Source    string    `json:"source"`
	Comment   string    `json:"comment,omitempty"`
	Subject   *Subject  `json:"subject,omitempty"`
	Timestamp time.Time `json:"timestamp"`
}

// Server is the stand-in. Its data is the fields below; a test may change them before the first request.
type Server struct {
	URL         string
	Datasets    []Dataset
	Items       []Item
	Experiments []Experiment
	RunItems    []ExperimentItem
	Scores      []Score
	// NoExperiments answers 404 on the experiment lists, as a Langfuse that does not serve that API does.
	NoExperiments bool

	hs    *httptest.Server
	mu    sync.Mutex
	paths []string
	fail  []int
}

// at is a time of the invented data: 2026-02-01 at h:m UTC.
func at(h, m int) time.Time { return time.Date(2026, 2, 1, h, m, 0, 0, time.UTC) }

// Start starts the stand-in with its invented data and closes it when the test ends:
//   - dataset Support Gold with items it-1 (a string input and an expected answer), it-2 (an object with
//     messages), it-3 (a list of messages) and it-4 (a JSON object, archived);
//   - dataset smoke with items s-1 (a string) and s-2 (a JSON object);
//   - one run, baseline, on Support Gold, with items it-1, it-2 and it-3 on traces tr-1, tr-2 and tr-3;
//   - scores helpful 1 on tr-1 (annotation, with a comment), correct false on tr-2 (eval), tone formal on an
//     observation of tr-3 (api, with a comment) and helpful 0.5 on tr-9, a trace no bobr call carries.
func Start(t testing.TB) *Server {
	t.Helper()
	s := &Server{
		Datasets: []Dataset{
			{ID: "ds-1", Name: "Support Gold", CreatedAt: at(9, 0)},
			{ID: "ds-2", Name: "smoke", CreatedAt: at(9, 1)},
		},
		Items: []Item{
			{ID: "it-1", Status: "ACTIVE", DatasetName: "Support Gold", Input: json.RawMessage(`"How do I reset my password?"`),
				ExpectedOutput: json.RawMessage(`{"answer":"Use the reset link on the sign-in page."}`), CreatedAt: at(9, 2)},
			{ID: "it-2", Status: "ACTIVE", DatasetName: "Support Gold", CreatedAt: at(9, 3),
				Input: json.RawMessage(`{"messages":[{"role":"system","content":"You answer support questions."},{"role":"user","content":"Where is my order?"}]}`)},
			{ID: "it-3", Status: "ACTIVE", DatasetName: "Support Gold", CreatedAt: at(9, 4),
				Input: json.RawMessage(`[{"role":"user","content":"Cancel my plan."},{"role":"assistant","content":"Which plan?"},{"role":"tool","content":"The yearly one."}]`)},
			{ID: "it-4", Status: "ARCHIVED", DatasetName: "Support Gold", Input: json.RawMessage(`{"ticket":42}`), CreatedAt: at(9, 5)},
			{ID: "s-1", Status: "ACTIVE", DatasetName: "smoke", Input: json.RawMessage(`"Say hello."`), CreatedAt: at(9, 6)},
			{ID: "s-2", Status: "ACTIVE", DatasetName: "smoke", Input: json.RawMessage(`{"topic":"billing","priority":2}`), CreatedAt: at(9, 7)},
		},
		Experiments: []Experiment{{ID: "exp-1", Name: "baseline", DatasetID: "ds-1", StartTime: at(10, 0), EndTime: at(10, 5)}},
		RunItems: []ExperimentItem{
			{ID: "obs-1", TraceID: "tr-1", StartTime: at(10, 1), ExperimentID: "exp-1", ExperimentName: "baseline", ExperimentItemID: "it-1"},
			{ID: "obs-2", TraceID: "tr-2", StartTime: at(10, 2), ExperimentID: "exp-1", ExperimentName: "baseline", ExperimentItemID: "it-2"},
			{ID: "obs-3", TraceID: "tr-3", StartTime: at(10, 3), ExperimentID: "exp-1", ExperimentName: "baseline", ExperimentItemID: "it-3"},
		},
		Scores: []Score{
			{ID: "sc-1", Name: "helpful", DataType: "NUMERIC", Value: 1.0, Source: "ANNOTATION", Comment: "Clear and correct.",
				Subject: &Subject{Kind: "trace", ID: "tr-1"}, Timestamp: at(11, 0)},
			{ID: "sc-2", Name: "correct", DataType: "BOOLEAN", Value: false, Source: "EVAL",
				Subject: &Subject{Kind: "trace", ID: "tr-2"}, Timestamp: at(11, 1)},
			{ID: "sc-3", Name: "tone", DataType: "CATEGORICAL", Value: "formal", Source: "API", Comment: "Polite throughout.",
				Subject: &Subject{Kind: "observation", ID: "obs-3", TraceID: "tr-3"}, Timestamp: at(11, 2)},
			{ID: "sc-4", Name: "helpful", DataType: "NUMERIC", Value: 0.5, Source: "EVAL",
				Subject: &Subject{Kind: "trace", ID: "tr-9"}, Timestamp: at(11, 3)},
		},
	}
	s.hs = httptest.NewServer(http.HandlerFunc(s.serve))
	s.URL = s.hs.URL
	t.Cleanup(s.hs.Close)
	return s
}

// Close stops the stand-in: every later request fails to connect.
func (s *Server) Close() { s.hs.Close() }

// Paths answers each request served so far, as its path and query, in order.
func (s *Server) Paths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.paths)
}

// Fail429Once makes the next request answer 429 with Retry-After: 1.
func (s *Server) Fail429Once() { s.FailNext(http.StatusTooManyRequests) }

// FailNext makes the next request answer status with FailBody. Calls queue up.
func (s *Server) FailNext(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail = append(s.fail, status)
}

// AddScore adds a score to the data.
func (s *Server) AddScore(sc Score) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Scores = append(s.Scores, sc)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paths = append(s.paths, r.URL.RequestURI())
	if len(s.fail) > 0 {
		status := s.fail[0]
		s.fail = s.fail[1:]
		if status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "1")
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(FailBody))
		return
	}
	if user, pass, ok := r.BasicAuth(); !ok || user != PublicKey || pass != SecretKey {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(FailBody))
		return
	}
	q := r.URL.Query()
	limit := 50
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			http.Error(w, `{"message":"limit must be 1 to 100"}`, http.StatusBadRequest)
			return
		}
		limit = n
	}
	if r.Method != http.MethodGet {
		http.Error(w, `{"message":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	if s.NoExperiments && strings.HasPrefix(r.URL.Path, "/api/public/experiment") {
		http.Error(w, `{"message":"not found"}`, http.StatusNotFound)
		return
	}
	switch r.URL.Path {
	case "/api/public/v2/datasets":
		paged(w, q, limit, s.Datasets)
	case "/api/public/dataset-items":
		name := q.Get("datasetName")
		paged(w, q, limit, slices.DeleteFunc(slices.Clone(s.Items), func(it Item) bool { return name != "" && it.DatasetName != name }))
	case "/api/public/experiments":
		from, ok := fromTime(w, q.Get("fromStartTime"))
		if !ok {
			return
		}
		var out []Experiment
		for _, e := range s.Experiments {
			if e.EndTime.Before(from) || (q.Has("datasetId") && !slices.Contains(strings.Split(q.Get("datasetId"), ","), e.DatasetID)) {
				continue
			}
			if e.StartTime.Before(from) {
				e.StartTime = from // Langfuse clips an experiment's start to the range asked for
			}
			out = append(out, e)
		}
		cursored(w, q, limit, out)
	case "/api/public/experiment-items":
		from, ok := fromTime(w, q.Get("fromStartTime"))
		if !ok {
			return
		}
		scoreLimit := 50
		if v := q.Get("scoreLimit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 50 {
				http.Error(w, `{"message":"scoreLimit must be 1 to 50"}`, http.StatusBadRequest)
				return
			}
			scoreLimit = n
		}
		withScores := slices.Contains(strings.Split(q.Get("fields"), ","), "scores")
		var out []ExperimentItem
		for _, it := range s.RunItems {
			if !it.StartTime.Before(from) && (!q.Has("experimentId") || slices.Contains(strings.Split(q.Get("experimentId"), ","), it.ExperimentID)) {
				if withScores {
					it.Scores = s.itemScores(it, scoreLimit)
				}
				out = append(out, it)
			}
		}
		slices.Reverse(out) // newest first, as Langfuse lists them
		cursored(w, q, limit, out)
	case "/api/public/v3/scores":
		var from time.Time
		if v := q.Get("fromTimestamp"); v != "" {
			var ok bool
			if from, ok = fromTime(w, v); !ok {
				return
			}
		}
		fields := strings.Split(q.Get("fields"), ",")
		var out []Score
		for _, sc := range s.Scores {
			if sc.Timestamp.Before(from) || (q.Has("dataType") && !slices.Contains(strings.Split(q.Get("dataType"), ","), sc.DataType)) {
				continue
			}
			if !slices.Contains(fields, "details") {
				sc.Comment = ""
			}
			if !slices.Contains(fields, "subject") {
				sc.Subject = nil
			}
			out = append(out, sc)
		}
		cursored(w, q, limit, out)
	default:
		http.Error(w, `{"message":"not found"}`, http.StatusNotFound)
	}
}

// itemScores are the scores on an experiment item's observation or on its trace, at most limit of them,
// without comment or subject.
func (s *Server) itemScores(it ExperimentItem, limit int) []Score {
	out := []Score{}
	for _, sc := range s.Scores {
		sub := sc.Subject
		if sub == nil || !((sub.Kind == "trace" && sub.ID == it.TraceID) || (sub.Kind == "observation" && sub.ID == it.ID)) {
			continue
		}
		if len(out) == limit {
			break
		}
		sc.Comment, sc.Subject = "", nil
		out = append(out, sc)
	}
	return out
}

// fromTime parses a lower time bound, answering 400 when it does not parse.
func fromTime(w http.ResponseWriter, v string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		http.Error(w, `{"message":"a lower time bound is required"}`, http.StatusBadRequest)
		return time.Time{}, false
	}
	return t, true
}

// paged answers one page of all, by page (from 1) and limit, with Langfuse's page meta.
func paged[T any](w http.ResponseWriter, q map[string][]string, limit int, all []T) {
	page := 1
	if v := first(q, "page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			http.Error(w, `{"message":"page must be 1 or more"}`, http.StatusBadRequest)
			return
		}
		page = n
	}
	lo, hi := min((page-1)*limit, len(all)), min(page*limit, len(all))
	write(w, map[string]any{"data": nonNil(all[lo:hi]), "meta": map[string]int{
		"page": page, "limit": limit, "totalItems": len(all), "totalPages": (len(all) + limit - 1) / limit,
	}})
}

// cursored answers one page of all from the cursor, an offset in base64url, with the next cursor when more
// follow.
func cursored[T any](w http.ResponseWriter, q map[string][]string, limit int, all []T) {
	offset := 0
	if v := first(q, "cursor"); v != "" {
		b, err := base64.RawURLEncoding.DecodeString(v)
		if err == nil {
			offset, err = strconv.Atoi(string(b))
		}
		if err != nil || offset < 0 {
			http.Error(w, `{"message":"bad cursor"}`, http.StatusBadRequest)
			return
		}
	}
	lo, hi := min(offset, len(all)), min(offset+limit, len(all))
	meta := map[string]any{"limit": limit}
	if hi < len(all) {
		meta["cursor"] = base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(hi)))
	}
	write(w, map[string]any{"data": nonNil(all[lo:hi]), "meta": meta})
}

func first(q map[string][]string, key string) string {
	if v := q[key]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func write(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
