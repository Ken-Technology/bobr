// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func TestCatalogNoticesJobIsWired(t *testing.T) {
	srv, err := server.Build(config.Config{MasterKey: make([]byte, 32)}, testdb.Store(t), slog.New(slog.DiscardHandler), "test")
	if err != nil {
		t.Fatal(err)
	}
	var jobs []api.Job
	for _, j := range srv.Parts.Jobs {
		if j.Name == "catalog.notices" {
			jobs = append(jobs, j)
		}
	}
	if len(jobs) != 1 || jobs[0].Every != 10*time.Second || jobs[0].PerProcess || jobs[0].Run == nil {
		t.Fatalf("catalog.notices jobs: %+v, want one, every 10s, not per process", jobs)
	}
}

// noticeJobTweak takes the catalog.notices job out of the parts, so the background does not run it, and keeps it in
// job: the test runs its rounds itself.
func noticeJobTweak(job *api.Job) func(*api.Parts) {
	return func(p *api.Parts) {
		p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool {
			if j.Name == "catalog.notices" {
				*job = j
				return true
			}
			return false
		})
	}
}

// noticeRecorder is a notifier that keeps every catalog notification and sends each one. Other jobs share the
// parts' notifier, so it keeps only kind catalog.
type noticeRecorder struct {
	mu       sync.Mutex
	channels []string
	sent     []core.Notification
}

func (r *noticeRecorder) Notify(_ context.Context, _, channel string, n core.Notification) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n.Kind == "catalog" {
		r.channels = append(r.channels, channel)
		r.sent = append(r.sent, n)
	}
	return nil
}

func (r *noticeRecorder) got() ([]string, []core.Notification) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.channels), slices.Clone(r.sent)
}

// noticeMoved sets project demo's catalog.notify to ops, makes one family.moved notice with the catalog service,
// runs one round of job with the server's API and answers the notice as GET /admin/v1/notices/{id} reads it.
func noticeMoved(t *testing.T, srv *servertest.Server, job api.Job) (core.Notice, *api.API) {
	t.Helper()
	if job.Run == nil {
		t.Fatal("the parts have no catalog.notices job")
	}
	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project", `{"patch":{"catalog":{"notify":["ops"]}}}`,
		core.HeaderReason, "demo")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH settings/project: %d %s", resp.StatusCode, body)
	}
	n, err := srv.Parts.Catalog.Notify(context.Background(), core.Notice{Project: "demo", Type: "family.moved",
		Subject: "family:swift", Text: "swift moved to swift-3", Data: json.RawMessage(`{"family":"swift"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if n.Delivery != "pending" {
		t.Fatalf("the notice's delivery is %q, want pending to ops", n.Delivery)
	}
	a := api.New(srv.Parts)
	if err := job.Run(context.Background(), a); err != nil {
		t.Fatalf("a catalog.notices round: %v", err)
	}
	return noticeRead(t, srv, n.ID), a
}

func noticeRead(t *testing.T, srv *servertest.Server, id int64) core.Notice {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/notices/"+strconv.FormatInt(id, 10), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET notice %d: %d %s", id, resp.StatusCode, body)
	}
	var n core.Notice
	if err := json.Unmarshal(body, &n); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return n
}

// TestCatalogNoticesJobRecordsMissingChannel: with the server's own notifier and no channel ops, the notice's
// delivery to ops is failed with an error naming ops.
func TestCatalogNoticesJobRecordsMissingChannel(t *testing.T) {
	var job api.Job
	srv := servertest.Start(t, noticeJobTweak(&job))
	n, _ := noticeMoved(t, srv, job)
	ops := n.Deliveries["ops"]
	if n.Delivery != "failed" || ops.State != "failed" || ops.Attempts != 1 || !strings.Contains(ops.LastError, "ops") {
		t.Errorf("delivery %q, ops %+v; want failed with an error naming ops", n.Delivery, ops)
	}
}

// TestCatalogNoticesJobUsesPartsNotifier: the job sends through the notifier the parts hold when it runs.
func TestCatalogNoticesJobUsesPartsNotifier(t *testing.T) {
	var job api.Job
	rec := &noticeRecorder{}
	srv := servertest.Start(t, noticeJobTweak(&job), func(p *api.Parts) { p.Notifier = rec })
	n, a := noticeMoved(t, srv, job)
	if n.Delivery != "sent" || n.Deliveries["ops"].State != "sent" {
		t.Errorf("delivery %q, ops %+v; want sent", n.Delivery, n.Deliveries["ops"])
	}
	channels, sent := rec.got()
	if !slices.Equal(channels, []string{"ops"}) || sent[0].Text != "swift moved to swift-3" ||
		string(sent[0].Data) != `{"id":`+strconv.FormatInt(n.ID, 10)+`,"type":"family.moved","subject":"family:swift","data":{"family":"swift"}}` {
		t.Fatalf("the recorder got %v %+v, want one catalog notification of the notice to ops", channels, sent)
	}
	if err := job.Run(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if channels, _ := rec.got(); len(channels) != 1 {
		t.Errorf("a second round sent %d more", len(channels)-1)
	}
}
