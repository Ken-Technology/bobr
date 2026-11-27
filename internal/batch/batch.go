// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package batch runs batch jobs: rows planned onto lanes, sent to vendor batch APIs or run as calls,
// and their answers stored. Parts, scheduler steps and batch adapters register from init() in their
// own files, so no two tasks edit one wiring file.
package batch

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// BoxPurpose is the secretbox purpose of row text and results.
const BoxPurpose = "batch"

// JobName is the name of the scheduler job.
const JobName = "batch.scheduler"

// Deps is what wire.go gives the batch package.
type Deps struct {
	Store     core.Store
	Registry  *registry.Memory
	MasterKey []byte
	Client    *http.Client // the shared outbound client: no redirects, the outbound address rule
	Tick      time.Duration
	Workers   int
	Clock     core.Clock
	Log       *slog.Logger
}

// Env is what every part and step is built from: the Deps, the batch box, the steps, this process's name,
// and the server's API once bound.
type Env struct {
	Deps
	Box   core.SecretBox
	Steps Steps  // the scheduler's steps: the defaults, then every registered step func
	Node  string // this process's name in leases and events: <hostname>-<pid>-<6 random hex>
	api   atomic.Pointer[api.API]
	sends sends // the job-end sends Announce runs beside the round, which Drain waits for

	adapters map[string]core.BatchAdapter // built by New, one per registered batch API
}

// API is the server's built API, or nil before the server binds it. Read it when a request or a round
// runs, never while a part is built.
func (e *Env) API() *api.API { return e.api.Load() }

// RowText is what a row's sealed request holds: exactly one of Request and Embed.
type RowText struct {
	Request *core.Request      `json:"request,omitempty"`
	Embed   *core.EmbedRequest `json:"embed,omitempty"`
}

// RowAnswer is what a row's sealed result holds: exactly one of Response and Embed.
type RowAnswer struct {
	Response *core.Response      `json:"response,omitempty"`
	Embed    *core.EmbedResponse `json:"embedding,omitempty"`
}

// The fields of a row that are sealed, each with its own associated data.
const (
	fieldRequest = "request"
	fieldResult  = "result"
)

// RowAAD is the associated data a row's field is sealed with: the job id, the row id (its call id) and
// the field name ("request" or "result"), joined by NUL bytes.
func RowAAD(jobID, rowID, field string) []byte {
	return []byte(jobID + "\x00" + rowID + "\x00" + field)
}

// SealText, OpenText, SealAnswer and OpenAnswer seal and open a row's request and result as JSON with
// e.Box and RowAAD. An open that fails answers an error that never holds the text.
func (e *Env) SealText(jobID, rowID string, t RowText) ([]byte, error) {
	return e.seal(jobID, rowID, fieldRequest, t)
}

func (e *Env) OpenText(jobID, rowID string, sealed []byte) (RowText, error) {
	var t RowText
	err := e.open(jobID, rowID, fieldRequest, sealed, &t)
	return t, err
}

func (e *Env) SealAnswer(jobID, rowID string, a RowAnswer) ([]byte, error) {
	return e.seal(jobID, rowID, fieldResult, a)
}

func (e *Env) OpenAnswer(jobID, rowID string, sealed []byte) (RowAnswer, error) {
	var a RowAnswer
	err := e.open(jobID, rowID, fieldResult, sealed, &a)
	return a, err
}

// seal marshals v and seals it for one field of one row. Its error never holds the text.
func (e *Env) seal(jobID, rowID, field string, v any) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("batch: the %s of row %s does not encode", field, rowID)
	}
	sealed, err := e.Box.Seal(data, RowAAD(jobID, rowID, field))
	if err != nil {
		return nil, fmt.Errorf("batch: seal the %s of row %s: %w", field, rowID, err)
	}
	return sealed, nil
}

// open opens one field of one row and decodes it into v. Its error never holds the text: the box's errors
// are fixed text, and a decode error, whose text may quote the input, is replaced.
func (e *Env) open(jobID, rowID, field string, sealed []byte, v any) error {
	data, err := e.Box.Open(sealed, RowAAD(jobID, rowID, field))
	if err != nil {
		return fmt.Errorf("batch: open the %s of row %s: %w", field, rowID, err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("batch: the %s of row %s does not decode", field, rowID)
	}
	return nil
}

// partBuilders and adapterBuilders are what the init() funcs of the package's files registered.
var (
	partBuilders    []func(e *Env, p *api.BatchParts) error
	adapterBuilders = map[string]func(hc *http.Client) core.BatchAdapter{}
)

// registerPart adds a builder of handler parts. Each owner calls it from init() in its own file;
// New calls every builder in the order registered.
func registerPart(build func(e *Env, p *api.BatchParts) error) {
	partBuilders = append(partBuilders, build)
}

// registerAdapter adds the batch adapter of one batch API ("openai", "anthropic"). Each adapter's task
// calls it from init() in its own file (internal/batch/adapter_<api>.go). Registering one API twice panics.
func registerAdapter(api string, build func(hc *http.Client) core.BatchAdapter) {
	if _, ok := adapterBuilders[api]; ok {
		panic("batch: the batch adapter " + api + " is registered twice")
	}
	adapterBuilders[api] = build
}

// Adapter is the batch adapter of api, built once by New with d.Client, or nil when none is registered.
func (e *Env) Adapter(api string) core.BatchAdapter { return e.adapters[api] }

// Batch is the built batch package.
type Batch struct {
	Parts api.BatchParts
	env   *Env
}

// New checks d (Store, Registry, Client, Clock and Log set; Tick at least 1s; Workers at least 1;
// otherwise an error naming the field), builds the box with secretbox.New(d.MasterKey, BoxPurpose),
// builds every registered adapter with d.Client, names the process, sets each step to its default and runs
// every registered step func in order, and builds every registered part. A builder's error is returned,
// wrapped with "batch: ".
func New(d Deps) (*Batch, error) {
	if err := d.check(); err != nil {
		return nil, err
	}
	box, err := secretbox.New(d.MasterKey, BoxPurpose)
	if err != nil {
		return nil, fmt.Errorf("batch: %w", err)
	}
	e := &Env{Deps: d, Box: box, Node: nodeName(), adapters: make(map[string]core.BatchAdapter, len(adapterBuilders))}
	for name, build := range adapterBuilders {
		e.adapters[name] = build(d.Client)
	}
	e.Steps = buildSteps(d)
	b := &Batch{env: e}
	for _, build := range partBuilders {
		if err := build(e, &b.Parts); err != nil {
			return nil, fmt.Errorf("batch: %w", err)
		}
	}
	return b, nil
}

// check names the first field of d that New cannot run with.
func (d Deps) check() error {
	switch {
	case d.Store == nil:
		return errors.New("batch: Deps.Store is not set")
	case d.Registry == nil:
		return errors.New("batch: Deps.Registry is not set")
	case d.Client == nil:
		return errors.New("batch: Deps.Client is not set")
	case d.Clock == nil:
		return errors.New("batch: Deps.Clock is not set")
	case d.Log == nil:
		return errors.New("batch: Deps.Log is not set")
	case d.Tick < time.Second:
		return fmt.Errorf("batch: Deps.Tick must be at least 1s, got %s", d.Tick)
	case d.Workers < 1:
		return fmt.Errorf("batch: Deps.Workers must be at least 1, got %d", d.Workers)
	}
	return nil
}

// nodeName is this process's name in leases and events: the host name, the process id and 6 random hex
// digits, so two servers in one process (as in tests) have different names.
func nodeName() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "bobr"
	}
	var b [3]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s-%d-%s", host, os.Getpid(), hex.EncodeToString(b[:]))
}

// Job is the batch.scheduler job: Name "batch.scheduler", Every d.Tick, PerProcess true (it takes due
// jobs with FOR UPDATE SKIP LOCKED and a job lease, so it runs in every process without a lock). Run is one
// round of the scheduler (scheduler.go); Drain waits for the executor's sync and flex calls still in flight, and
// for the job-end sends still running (notify.go).
func (b *Batch) Job() api.Job {
	return api.Job{Name: JobName, Every: b.env.Tick, PerProcess: true, Run: b.round,
		Drain: func(ctx context.Context) { b.env.Steps.Executor.Wait(ctx); b.env.sends.Wait(ctx) }}
}

// Bind keeps the server's built API for Env.API. wire.go appends it to Parts.Bind.
func (b *Batch) Bind(a *api.API) { b.env.api.Store(a) }
