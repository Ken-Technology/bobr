// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// fakeStore is a core.Store no test calls.
type fakeStore struct{ core.Store }

type fixedClock struct{}

func (fixedClock) Now() time.Time { return time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC) }

// deps is a valid Deps: every part set, a 10s tick and 32 workers.
func deps() batch.Deps {
	return batch.Deps{Store: fakeStore{}, Registry: new(registry.Memory), MasterKey: make([]byte, 32), Client: &http.Client{},
		Tick: 10 * time.Second, Workers: 32, Clock: fixedClock{}, Log: slog.New(slog.DiscardHandler)}
}

// newEnv builds the package with d and binds an API, so a test can reach its Env through a registered part.
func newEnv(t *testing.T, d batch.Deps) *batch.Env {
	t.Helper()
	var env *batch.Env
	batch.RegisterPart(func(e *batch.Env, p *api.BatchParts) error { env = e; return nil })
	if _, err := batch.New(d); err != nil {
		t.Fatal(err)
	}
	return env
}

// New refuses Deps it cannot run with, naming the field, and with no part registered builds no part.
func TestNewChecksDeps(t *testing.T) {
	batch.EmptyRegistries(t)
	for field, change := range map[string]func(*batch.Deps){
		"Tick":      func(d *batch.Deps) { d.Tick = 0 },
		"Workers":   func(d *batch.Deps) { d.Workers = 0 },
		"Store":     func(d *batch.Deps) { d.Store = nil },
		"Registry":  func(d *batch.Deps) { d.Registry = nil },
		"Client":    func(d *batch.Deps) { d.Client = nil },
		"Clock":     func(d *batch.Deps) { d.Clock = nil },
		"Log":       func(d *batch.Deps) { d.Log = nil },
		"MasterKey": func(d *batch.Deps) { d.MasterKey = make([]byte, 31) },
	} {
		d := deps()
		change(&d)
		b, err := batch.New(d)
		if err == nil || b != nil {
			t.Errorf("%s: New built %v, want an error", field, b)
			continue
		}
		want := "Deps." + field
		if field == "MasterKey" {
			want = "master key"
		}
		if !strings.HasPrefix(err.Error(), "batch: ") || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %q does not name it", field, err)
		}
	}
	if _, err := batch.New(func() batch.Deps { d := deps(); d.Tick = 999 * time.Millisecond; return d }()); err == nil {
		t.Error("a tick under 1s was accepted")
	}

	b, err := batch.New(deps())
	if err != nil {
		t.Fatal(err)
	}
	if b.Parts != (api.BatchParts{}) {
		t.Errorf("Parts = %+v, want every part nil", b.Parts)
	}
}

// The scheduler job runs every tick in every process and drains the executor at stop; a round needs the
// server's API.
func TestJobShape(t *testing.T) {
	batch.EmptyRegistries(t)
	d := deps()
	d.Tick = 3 * time.Second
	b, err := batch.New(d)
	if err != nil {
		t.Fatal(err)
	}
	j := b.Job()
	if j.Name != "batch.scheduler" || j.Every != 3*time.Second || !j.PerProcess || j.Drain == nil || j.Run == nil {
		t.Fatalf("job = %+v", j)
	}
	if err := j.Run(context.Background(), nil); err == nil {
		t.Error("Run with no API: no error")
	}
	j.Drain(context.Background()) // the default executor has nothing in flight
}

// A row's request opens only for its own job, row and field, and a failed open never shows the text.
func TestSealRoundTrip(t *testing.T) {
	batch.EmptyRegistries(t)
	env := newEnv(t, deps())
	const secret = "the private row text 7f3a"
	text := batch.RowText{Request: &core.Request{Messages: []core.Message{{Role: core.RoleUser,
		Content: []core.ContentPart{{Type: core.PartText, Text: secret}}}}}}
	const job, row = "0190a5b2-0000-7000-8000-000000000001", "0190a5b2-0000-7000-8000-0000000000a1"

	sealed, err := env.SealText(job, row, text)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sealed), secret) {
		t.Fatal("the sealed request holds the text")
	}
	got, err := env.OpenText(job, row, sealed)
	if err != nil || got.Request == nil || got.Request.Messages[0].Content[0].Text != secret || got.Embed != nil {
		t.Fatalf("OpenText = %+v, %v", got, err)
	}

	failures := map[string]error{}
	_, failures["another row"] = env.OpenText(job, "0190a5b2-0000-7000-8000-0000000000a2", sealed)
	_, failures["another job"] = env.OpenText("0190a5b2-0000-7000-8000-000000000002", row, sealed)
	_, failures["the result's associated data"] = env.OpenAnswer(job, row, sealed)
	_, failures["a cut text"] = env.OpenText(job, row, sealed[:len(sealed)-1])
	for name, err := range failures {
		if err == nil {
			t.Errorf("%s: the request opened", name)
		} else if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "7f3a") {
			t.Errorf("%s: the error holds the text: %v", name, err)
		}
	}

	answer := batch.RowAnswer{Embed: &core.EmbedResponse{Vectors: [][]float32{{0.5, 0.25}}, Usage: core.Usage{InputTokens: 3}}}
	sealed, err = env.SealAnswer(job, row, answer)
	if err != nil {
		t.Fatal(err)
	}
	if back, err := env.OpenAnswer(job, row, sealed); err != nil || back.Embed == nil || !slices.Equal(back.Embed.Vectors[0], []float32{0.5, 0.25}) {
		t.Fatalf("OpenAnswer = %+v, %v", back, err)
	}
	if _, err := env.OpenText(job, row, sealed); err == nil {
		t.Error("a result opened as a request")
	}
	if got, want := string(batch.RowAAD("j", "r", "request")), "j\x00r\x00request"; got != want {
		t.Errorf("RowAAD = %q, want %q", got, want)
	}
}

// fakeAdapter is a batch adapter that does nothing; hc is the client it was built with.
type fakeAdapter struct{ hc *http.Client }

func (fakeAdapter) Name() string { return "test" }
func (fakeAdapter) Defaults() core.VendorBatch {
	return core.VendorBatch{MaxRows: 10, MaxBytes: 1 << 20, WindowHours: 24}
}
func (fakeAdapter) Types() []core.OperationType { return []core.OperationType{core.TypeChat} }
func (fakeAdapter) Submit(context.Context, core.Target, core.VendorBatch, string, []core.BatchItem) (core.VendorBatchRef, error) {
	return core.VendorBatchRef{}, nil
}
func (fakeAdapter) Status(context.Context, core.Target, core.VendorBatchRef) (core.VendorBatchStatus, error) {
	return core.VendorBatchStatus{}, nil
}
func (fakeAdapter) Results(context.Context, core.Target, core.VendorBatchRef, func(core.BatchResult) error) error {
	return nil
}
func (fakeAdapter) Cancel(context.Context, core.Target, core.VendorBatchRef) error { return nil }
func (fakeAdapter) Find(context.Context, core.Target, string, time.Time, int) (*core.VendorBatchRef, error) {
	return nil, nil
}
func (fakeAdapter) Delete(context.Context, core.Target, core.VendorBatchRef) error { return nil }

// A registered batch adapter is built once with the shared client, and one API registered twice panics.
func TestRegisterAdapter(t *testing.T) {
	batch.EmptyRegistries(t)
	builds := 0
	batch.RegisterAdapter("test", func(hc *http.Client) core.BatchAdapter { builds++; return &fakeAdapter{hc: hc} })
	d := deps()
	env := newEnv(t, d)
	a, ok := env.Adapter("test").(*fakeAdapter)
	if !ok || a.hc != d.Client || builds != 1 {
		t.Fatalf("Adapter(test) = %#v after %d builds, want the test adapter built once with Deps.Client", env.Adapter("test"), builds)
	}
	if env.Adapter("none") != nil {
		t.Error("Adapter(none) is not nil")
	}
	defer func() {
		if recover() == nil {
			t.Error("registering test twice did not panic")
		}
	}()
	batch.RegisterAdapter("test", func(*http.Client) core.BatchAdapter { return fakeAdapter{} })
}

type planner struct{ core.JobPlanner }

// Part builders run in the order registered, and the first error ends New, wrapped with "batch: ".
func TestRegisterPartBuildsInOrder(t *testing.T) {
	batch.EmptyRegistries(t)
	var order []int
	batch.RegisterPart(func(e *batch.Env, p *api.BatchParts) error { order = append(order, 1); return nil })
	batch.RegisterPart(func(e *batch.Env, p *api.BatchParts) error {
		order = append(order, 2)
		p.Planner = planner{}
		return nil
	})
	b, err := batch.New(deps())
	if err != nil || !slices.Equal(order, []int{1, 2}) || b.Parts.Planner == nil {
		t.Fatalf("New: %v, order %v, parts %+v", err, order, b.Parts)
	}

	refused := errors.New("the planner needs a model")
	batch.RegisterPart(func(*batch.Env, *api.BatchParts) error { return refused })
	batch.RegisterPart(func(*batch.Env, *api.BatchParts) error { t.Error("a builder after a failed one ran"); return nil })
	b, err = batch.New(deps())
	if b != nil || !errors.Is(err, refused) || err.Error() != "batch: the planner needs a model" {
		t.Fatalf("New = %v, %v; want the builder's error wrapped with batch: ", b, err)
	}
}

// Env.API is nil until the server binds its API, and the built API after.
func TestBindKeepsAPI(t *testing.T) {
	batch.EmptyRegistries(t)
	var env *batch.Env
	batch.RegisterPart(func(e *batch.Env, p *api.BatchParts) error { env = e; return nil })
	b, err := batch.New(deps())
	if err != nil {
		t.Fatal(err)
	}
	if env.API() != nil {
		t.Fatal("API is set before Bind")
	}
	a := api.New(api.Parts{Bind: []func(*api.API){b.Bind}})
	if env.API() != a {
		t.Fatal("API is not the bound API")
	}
}

// The server registers the batch scheduler job.
func TestServerRunsBatchJob(t *testing.T) {
	srv := servertest.Start(t)
	var jobs []api.Job
	for _, j := range srv.Parts.Jobs {
		if j.Name == "batch.scheduler" {
			jobs = append(jobs, j)
		}
	}
	if len(jobs) != 1 || jobs[0].Every != 10*time.Second || !jobs[0].PerProcess {
		t.Fatalf("Parts.Jobs has %d batch.scheduler jobs: %+v", len(jobs), jobs)
	}
}
