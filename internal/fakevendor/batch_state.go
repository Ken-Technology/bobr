// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"time"
)

// The fake's vendor batches. The state here is the same for every batch format: OpenAI's file and batch
// endpoints (batch_openai.go) and Anthropic's message batches use it. A batch runs on the wall clock: it
// ends DelayS seconds after its create, as its script says. docs/fake-vendor.md describes it.

func init() {
	addControl("batch", controlBatch)
}

// BatchScript shapes the next vendor batch a fake vendor creates. POST /_fake/batch queues one; each
// created batch takes the oldest. With none queued a batch ends at its first status read, all answered.
type BatchScript struct {
	DelayS         float64 `json:"delay_s,omitempty"`          // seconds from create until the batch ends
	Expire         int     `json:"expire,omitempty"`           // this many rows, the last in file order, end expired and unanswered
	Fail           string  `json:"fail,omitempty"`             // "create_500": the create answers 500 and makes no batch; "failed": the batch ends failed, no results
	Hang           bool    `json:"hang,omitempty"`             // the batch never ends on its own
	CancelDelayS   float64 `json:"cancel_delay_s,omitempty"`   // seconds from a cancel until the batch is canceled
	FinishOnCancel int     `json:"finish_on_cancel,omitempty"` // when canceled, this many rows, the first in file order, end answered (billed)
}

// BatchRecord is one vendor batch a fake vendor received, as GET /_fake/batch and Batches list it.
type BatchRecord struct {
	ID           string            `json:"id"`
	Format       string            `json:"format"` // "openai" | "anthropic"
	Endpoint     string            `json:"endpoint,omitempty"`
	Window       string            `json:"completion_window,omitempty"`
	Metadata     map[string]string `json:"metadata,omitempty"`
	Rows         int               `json:"rows"`
	CustomIDs    []string          `json:"custom_ids"` // in the order received
	URLs         []string          `json:"urls"`       // each row's url, same order
	Bodies       []json.RawMessage `json:"bodies"`     // each row's body, same order
	Status       string            `json:"status"`     // the batch's state now: running, canceling, ended, canceled, expired, failed
	Cancels      int               `json:"cancels"`    // cancel requests received
	DeletedFiles []string          `json:"deleted_files"`
	CreatedAt    time.Time         `json:"created_at"`
}

// ScriptBatch queues s for the next vendor batch this vendor creates.
func (v *Vendor) ScriptBatch(s BatchScript) { stateOf(v).queue(s) }

// Batches lists the vendor batches this vendor received, oldest first.
func (v *Vendor) Batches() []BatchRecord { return stateOf(v).records(time.Now()) }

// The phases of a batch, as BatchRecord.Status names them.
const (
	phaseRunning   = "running"
	phaseCanceling = "canceling"
	phaseEnded     = "ended"
	phaseCanceled  = "canceled"
	phaseExpired   = "expired"
	phaseFailed    = "failed"
)

// The ends of one row of a batch that ended.
const (
	rowAnswered = "answered"
	rowExpired  = "expired"
	rowCanceled = "canceled"
)

// maxScriptSeconds caps a script's delays: 30 days.
const maxScriptSeconds = 30 * 24 * 3600

// batchStates holds each vendor's batch state: *Vendor -> *batchState.
var batchStates sync.Map

// batchState is one vendor's batch scripts, batches and files.
type batchState struct {
	mu      sync.Mutex
	scripts []BatchScript
	batches []*fakeBatch
	files   map[string]*fakeFile
	seq     int // numbers the ids of files, batches and answer lines
}

// fakeFile is a file a format stores, such as OpenAI's input, output and error files.
type fakeFile struct {
	ID, Filename, Purpose string
	Content               []byte // an input file's bytes; nil for a file the format builds when read
	CreatedAt             time.Time
	Batch                 *fakeBatch // the batch the file belongs to; nil for an input file no batch was made from
}

// batchLine is one row as a format's create names it.
type batchLine struct {
	CustomID string
	URL      string
	Body     json.RawMessage
}

// fakeBatch is one vendor batch.
type fakeBatch struct {
	rec        BatchRecord
	script     BatchScript
	created    time.Time
	canceledAt time.Time   // zero until a cancel reached it while it ran
	answers    []rowAnswer // nil until settle, then one per row

	// OpenAI's files of the batch.
	inputFile, outputFile, errorFile string
	filed                            bool // outputFile and errorFile are set
}

// rowAnswer is how one row of an ended batch ended: its outcome and, when answered, the fake's answer.
type rowAnswer struct {
	n       int // numbers the row's result line
	outcome string
	status  int
	body    []byte
}

// stateOf is v's batch state, made on first use with the reset hook that empties it.
func stateOf(v *Vendor) *batchState {
	if s, ok := batchStates.Load(v); ok {
		return s.(*batchState)
	}
	s, loaded := batchStates.LoadOrStore(v, &batchState{files: map[string]*fakeFile{}})
	st := s.(*batchState)
	if !loaded {
		v.mu.Lock()
		v.OnReset = append(v.OnReset, st.reset)
		v.mu.Unlock()
	}
	return st
}

// reset empties the scripts, the batches and the files.
func (s *batchState) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scripts, s.batches, s.files = nil, nil, map[string]*fakeFile{}
}

// queue appends a script and answers how many are queued.
func (s *batchState) queue(script BatchScript) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scripts = append(s.scripts, script)
	return len(s.scripts)
}

// records lists every batch as it stands at now, oldest first.
func (s *batchState) records(now time.Time) []BatchRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]BatchRecord, 0, len(s.batches))
	for _, b := range s.batches {
		r := b.rec
		r.Metadata = maps.Clone(r.Metadata)
		r.CustomIDs, r.URLs, r.DeletedFiles = slices.Clone(r.CustomIDs), slices.Clone(r.URLs), slices.Clone(r.DeletedFiles)
		r.Bodies = make([]json.RawMessage, len(b.rec.Bodies))
		for i, body := range b.rec.Bodies {
			r.Bodies[i] = slices.Clone(body)
		}
		r.Status = b.phase(now)
		out = append(out, r)
	}
	return out
}

// addFile stores a file and answers it. The caller holds s.mu.
func (s *batchState) addFile(filename, purpose string, content []byte) *fakeFile {
	s.seq++
	f := &fakeFile{ID: "file-" + strconv.Itoa(s.seq), Filename: filename, Purpose: purpose, Content: content, CreatedAt: time.Now().UTC()}
	s.files[f.ID] = f
	return f
}

// errCreate500 is create's error when the batch's script says create_500.
var errCreate500 = errors.New("the batch script makes the create answer 500")

// create makes a batch of lines in format with the next script, or answers errCreate500 and makes nothing
// when that script says create_500. rec holds what the create named (Endpoint, Window, Metadata, and ID when
// the format numbers its own); create fills the rest, with ID "batch_<n>" when it is empty.
func (s *batchState) create(format string, rec BatchRecord, lines []batchLine) (*fakeBatch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var script BatchScript
	if len(s.scripts) > 0 {
		script, s.scripts = s.scripts[0], s.scripts[1:]
	}
	if script.Fail == "create_500" {
		return nil, errCreate500
	}
	s.seq++
	if rec.ID == "" {
		rec.ID = "batch_" + strconv.Itoa(s.seq)
	}
	rec.Format, rec.Rows, rec.CreatedAt = format, len(lines), time.Now().UTC()
	rec.CustomIDs, rec.URLs, rec.Bodies = make([]string, 0, len(lines)), make([]string, 0, len(lines)), make([]json.RawMessage, 0, len(lines))
	for _, l := range lines {
		rec.CustomIDs = append(rec.CustomIDs, l.CustomID)
		rec.URLs = append(rec.URLs, l.URL)
		rec.Bodies = append(rec.Bodies, l.Body)
	}
	rec.DeletedFiles = []string{}
	b := &fakeBatch{rec: rec, script: script, created: rec.CreatedAt}
	s.batches = append(s.batches, b)
	return b, nil
}

// batch is the batch with id, or nil. The caller holds s.mu.
func (s *batchState) batch(id string) *fakeBatch {
	for _, b := range s.batches {
		if b.rec.ID == id {
			return b
		}
	}
	return nil
}

// phase is the batch's state at now: failed when its script says so; after a cancel, canceling until
// CancelDelayS has passed, then canceled; else running until DelayS has passed (for ever when it hangs),
// then expired when its script expires rows, else ended.
func (b *fakeBatch) phase(now time.Time) string {
	s := b.script
	switch {
	case s.Fail == "failed":
		return phaseFailed
	case !b.canceledAt.IsZero():
		if now.Before(b.canceledAt.Add(seconds(s.CancelDelayS))) {
			return phaseCanceling
		}
		return phaseCanceled
	case s.Hang || now.Before(b.created.Add(seconds(s.DelayS))):
		return phaseRunning
	case s.Expire > 0:
		return phaseExpired
	}
	return phaseEnded
}

// cancel counts a cancel at now; one that reaches the batch while it runs starts its cancel. A cancel after
// the batch ended changes nothing but the count. The caller holds s.mu.
func (b *fakeBatch) cancel(now time.Time) {
	b.rec.Cancels++
	if b.canceledAt.IsZero() && b.phase(now) == phaseRunning {
		b.canceledAt = now
	}
}

// outcome is how row i ended at now: answered, expired, canceled, or "" while the batch has not ended (or
// failed). On ended every row is answered; on expired the last Expire rows expired; on canceled the first
// FinishOnCancel rows are answered and the rest canceled.
func (b *fakeBatch) outcome(i int, now time.Time) string {
	switch b.phase(now) {
	case phaseEnded:
		return rowAnswered
	case phaseExpired:
		if i >= b.rec.Rows-b.script.Expire {
			return rowExpired
		}
		return rowAnswered
	case phaseCanceled:
		if i < b.script.FinishOnCancel {
			return rowAnswered
		}
		return rowCanceled
	}
	return ""
}

// settle makes each row's answer, once, when the batch has ended with results (ended, expired or canceled),
// so every read of its results sees the same answers. It reports whether the batch has them. The caller
// holds s.mu.
func (s *batchState) settle(v *Vendor, b *fakeBatch, now time.Time) bool {
	if b.answers != nil {
		return true
	}
	switch b.phase(now) {
	case phaseEnded, phaseExpired, phaseCanceled:
	default:
		return false
	}
	answers := make([]rowAnswer, b.rec.Rows)
	for i := range answers {
		s.seq++
		a := rowAnswer{n: s.seq, outcome: b.outcome(i, now)}
		if a.outcome == rowAnswered {
			a.status, a.body = answerLine(v, b.rec.URLs[i], b.rec.Bodies[i])
		}
		answers[i] = a
	}
	b.answers = answers
	return true
}

// answerLine is the fake's own answer to one row: what the format registered for url answers for body, with
// a Reply{} whose usage is the vendor's (Vendor.UsageFor, the prompt cache). A model PUT /_fake/missing names
// answers that format's 404, and a url no format serves 404 in OpenAI's error shape. So a chat line gets the
// fake's chat answer, and an embedding line its embedding answer.
func answerLine(v *Vendor, url string, body []byte) (status int, answer []byte) {
	rec := httptest.NewRecorder()
	f, ok := formats[url]
	if !ok || f.answer == nil {
		openAIFail(rec, http.StatusNotFound)
		return rec.Code, rec.Body.Bytes()
	}
	if model := bodyModel(body); f.missing != nil && model != "" {
		v.mu.Lock()
		missing := slices.Contains(v.missing, model)
		v.mu.Unlock()
		if missing {
			f.missing(rec, model)
			return rec.Code, rec.Body.Bytes()
		}
	}
	req := Request{Method: http.MethodPost, Path: url, Pattern: url, Header: http.Header{}, Body: body, ReceivedAt: time.Now().UTC(), v: v}
	u := v.usage(req, nil)
	if u != nil && u.check() != nil { // as serveFormat: a usage the routes would refuse answers 500
		f.fail(rec, http.StatusInternalServerError)
		return rec.Code, rec.Body.Bytes()
	}
	f.answer(rec, req, Reply{Usage: u})
	return rec.Code, rec.Body.Bytes()
}

// seconds is s seconds as a Duration.
func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

// check refuses a script the fake cannot run.
func (s BatchScript) check() error {
	switch s.Fail {
	case "", "create_500", "failed":
	default:
		return fmt.Errorf("fail %q is not create_500 or failed", s.Fail)
	}
	for _, n := range []struct {
		name  string
		value float64
	}{{"delay_s", s.DelayS}, {"cancel_delay_s", s.CancelDelayS}, {"expire", float64(s.Expire)}, {"finish_on_cancel", float64(s.FinishOnCancel)}} {
		if n.value < 0 || n.value > maxScriptSeconds {
			return fmt.Errorf("%s %v is not 0 to %d", n.name, n.value, maxScriptSeconds)
		}
	}
	return nil
}

// controlBatch is /_fake/batch: POST queues a BatchScript and answers {"queued": <n>}; GET answers
// {"batches": [<record>, ...]}, oldest first.
func controlBatch(v *Vendor, w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var script BatchScript
		if !decode(w, r, &script) {
			return
		}
		if err := script.check(); err != nil {
			badRequest(w, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]int{"queued": stateOf(v).queue(script)})
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"batches": v.Batches()})
	default:
		w.Header().Set("Allow", "GET, POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "use GET or POST " + r.URL.Path})
	}
}
