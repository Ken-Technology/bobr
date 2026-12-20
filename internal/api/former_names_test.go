// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/wsproto"
)

// fakeRename sets up former names without the rename route: it writes kind to with from's spec, runs repoint
// (which moves whatever names from over to to), deletes from, records the former name and reloads the snapshot.
// Unlike a rename, it leaves from's history and its deleted row under from.
func fakeRename(t *testing.T, srv *servertest.Server, kind core.Kind, from, to string, repoint ...func()) {
	t.Helper()
	ctx := context.Background()
	obj, err := srv.Store.GetObject(ctx, "demo", kind, from)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.Store.Put(ctx, core.PutObject{Project: "demo", Kind: kind, Name: to, Spec: obj.Spec,
		Reason: "rename", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	for _, f := range repoint {
		f()
	}
	if _, _, err := srv.Store.Put(ctx, core.PutObject{Project: "demo", Kind: kind, Name: from, Delete: true,
		Reason: "rename", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.RecordRename(ctx, "demo", kind, from, to); err != nil {
		t.Fatal(err)
	}
	if err := srv.Parts.Registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
}

// holdAgain makes a live operation hold name, a former name of the live operation cur, again. A write cannot create
// an object under a former name of a live object, so cur is deleted, name is created on small-1, and cur is created
// again with its spec.
func holdAgain(t *testing.T, srv *servertest.Server, name, cur string) {
	t.Helper()
	ctx := context.Background()
	obj, err := srv.Store.GetObject(ctx, "demo", core.KindOperation, cur)
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range []core.PutObject{
		{Kind: core.KindOperation, Name: cur, Delete: true},
		{Kind: core.KindOperation, Name: name, Spec: json.RawMessage(`{"group":"support","type":"chat","settings":{"model":"small-1"}}`)},
		{Kind: core.KindOperation, Name: cur, Spec: obj.Spec},
	} {
		in.Project, in.Reason, in.Actor, in.ActorKind = "demo", "hold again", "admin", "key"
		if _, _, err := srv.Store.Put(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	if err := srv.Parts.Registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
}

// callsOf is how many ledger rows name operation. Do settles the ledger first, so every call made before is in it.
func callsOf(t *testing.T, srv *servertest.Server, operation string) int {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/calls?operation="+operation, "")
	var page struct {
		Calls []struct {
			Operation string `json:"operation"`
		} `json:"calls"`
	}
	if err := json.Unmarshal(body, &page); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("calls of %s: %d %s", operation, resp.StatusCode, body)
	}
	for _, c := range page.Calls {
		if c.Operation != operation {
			t.Fatalf("calls of %s list one of %s", operation, c.Operation)
		}
	}
	return len(page.Calls)
}

// wantRenamed checks the answer's X-Bobr-Renamed values.
func wantRenamed(t *testing.T, what string, resp *http.Response, want ...string) {
	t.Helper()
	if got := resp.Header.Values(core.HeaderRenamed); !slices.Equal(got, want) {
		t.Fatalf("%s: X-Bobr-Renamed = %q, want %q", what, got, want)
	}
}

// formerNamesTurn is the request of a native call: one user turn.
const formerNamesTurn = `"request":{"messages":[{"role":"user","content":[{"type":"text","text":"Say hi"}]}]}`

// A call to a former operation name runs as the current operation, says so, and is recorded under the current
// name; the former name is never registered again.
func TestFormerOperationNameAnswers(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	fakeRename(t, srv, core.KindOperation, "support.reply", "support.answer")

	resp, body := srv.Do(t, "POST", "/v1/calls", `{"operation":"support.reply",`+formerNamesTurn+`}`)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != "small-1" {
		t.Fatalf("call to the former name: %d %s", resp.StatusCode, body)
	}
	wantRenamed(t, "the former name", resp, "operation support.reply is now support.answer")

	// The OpenAI route, with the operation in its header.
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", `{"messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat completion naming the former operation: %d %s", resp.StatusCode, body)
	}
	wantRenamed(t, "chat completion", resp, "operation support.reply is now support.answer")

	// A call refused before it resolved is recorded under the current name too, and says so.
	resp, body = srv.Do(t, "POST", "/v1/calls", `{"operation":"support.reply",`+formerNamesTurn+`}`, core.HeaderDeadline, "soon")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a bad deadline: %d %s", resp.StatusCode, body)
	}
	wantRenamed(t, "a refused call", resp, "operation support.reply is now support.answer")

	if n := callsOf(t, srv, "support.answer"); n != 3 {
		t.Fatalf("support.answer has %d calls, want 3", n)
	}
	if n := callsOf(t, srv, "support.reply"); n != 0 {
		t.Fatalf("support.reply has %d calls, want 0", n)
	}
	resp, got := srv.Do(t, "GET", "/admin/v1/objects/operation/support.reply", "")
	if resp.StatusCode != http.StatusNotFound ||
		!strings.Contains(string(got), "operation support.reply does not exist: it was renamed to support.answer") {
		t.Fatalf("GET the former name: %d %s", resp.StatusCode, got)
	}
	// The resolve route reads the operation as a call does.
	resp, got = srv.Do(t, "GET", "/admin/v1/resolve?operation=support.reply", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(got), `"operation":"support.answer"`) ||
		!strings.Contains(string(got), `"group":"support"`) {
		t.Fatalf("resolve the former name: %d %s", resp.StatusCode, got)
	}

	// A call to the current name carries no header.
	resp, body = srv.Do(t, "POST", "/v1/calls", `{"operation":"support.answer",`+formerNamesTurn+`}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call to the current name: %d %s", resp.StatusCode, body)
	}
	wantRenamed(t, "the current name", resp)
}

// A call that names a former model name, with or without a level, runs on the current model and says so.
func TestFormerModelNameAnswers(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	fakeRename(t, srv, core.KindModel, "small-1", "small-2", func() {
		if resp, got := srv.Do(t, "PATCH", "/admin/v1/objects/operation/support.reply", `{"patch":{"settings":{"model":"small-2"}}}`,
			core.HeaderReason, "move"); resp.StatusCode != http.StatusOK {
			t.Fatalf("repoint: %d %s", resp.StatusCode, got)
		}
	})

	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1@high","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != "small-2" {
		t.Fatalf("call naming the former model: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	wantRenamed(t, "the former model", resp, "model small-1 is now small-2")

	// A streamed answer carries it on its headers too.
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderModel) != "small-2" {
		t.Fatalf("streamed call naming the former model: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	wantRenamed(t, "a streamed answer", resp, "model small-1 is now small-2")
	if _, got := srv.Do(t, "GET", "/admin/v1/objects/model/small-2", ""); !strings.Contains(string(got), `"former_names":["small-1"]`) {
		t.Fatalf("the renamed model does not list its former name: %s", got)
	}

	// The current name carries no header.
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-2","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call naming the current model: %d %s", resp.StatusCode, body)
	}
	wantRenamed(t, "the current model", resp)
}

// A prompt read by a former name answers the current prompt, under the same label and version rules, and says so.
func TestFormerPromptNameAnswers(t *testing.T) {
	srv := servertest.Start(t)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Fgreeting", `{"spec":{"type":"text","text":"Hello."}}`)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Fgreeting", `{"spec":{"labels":{"production":1}}}`)
	fakeRename(t, srv, core.KindPrompt, "support/greeting", "support/welcome", func() {
		promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Fwelcome", `{"spec":{"labels":{"production":1}}}`)
		promptWrite(t, srv, "DELETE", "/admin/v1/objects/prompt_labels/support%2Fgreeting", "")
	})

	for _, query := range []string{"", "?label=production", "?label=latest", "?version=1"} {
		resp, body := srv.Do(t, "GET", "/v1/prompts/support%2Fgreeting"+query, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("prompt by its former name%s: %d %s", query, resp.StatusCode, body)
		}
		if p := fetched(t, body); p.Name != "support/welcome" || p.Text != "Hello." {
			t.Fatalf("prompt by its former name%s: %s", query, body)
		}
		wantRenamed(t, "prompt by its former name"+query, resp, "prompt support/greeting is now support/welcome")
	}
	resp, body := srv.Do(t, "GET", "/v1/prompts/support%2Fgreeting?label=staging", "")
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(string(body), "prompt support/welcome has no label staging") {
		t.Fatalf("a label the prompt lacks: %d %s", resp.StatusCode, body)
	}

	// The Langfuse-compatible read answers it the same way.
	resp, body = srv.Do(t, "GET", "/api/public/v2/prompts/support%2Fgreeting", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"name":"support/welcome"`) {
		t.Fatalf("Langfuse read by the former name: %d %s", resp.StatusCode, body)
	}
	wantRenamed(t, "Langfuse read", resp, "prompt support/greeting is now support/welcome")
	if _, got := srv.Do(t, "GET", "/admin/v1/objects/prompt/support%2Fwelcome", ""); !strings.Contains(string(got), `"former_names":["support/greeting"]`) {
		t.Fatalf("the renamed prompt does not list its former name: %s", got)
	}

	resp, body = srv.Do(t, "GET", "/v1/prompts/support%2Fwelcome", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("prompt by its current name: %d %s", resp.StatusCode, body)
	}
	wantRenamed(t, "prompt by its current name", resp)
}

// The admin object reads list an object's former names, and a read of a former name says what it became.
func TestObjectFormerNames(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	fakeRename(t, srv, core.KindOperation, "support.reply", "support.answer")

	_, got := srv.Do(t, "GET", "/admin/v1/objects/operation/support.answer", "")
	if !strings.Contains(string(got), `"former_names":["support.reply"]`) {
		t.Fatalf("object: %s", got)
	}
	_, got = srv.Do(t, "GET", "/admin/v1/objects/operation", "")
	if !strings.Contains(string(got), `"former_names":["support.reply"]`) {
		t.Fatalf("list: %s", got)
	}
	_, got = srv.Do(t, "GET", "/admin/v1/objects/group/support", "")
	if strings.Contains(string(got), "former_names") {
		t.Fatalf("an object never renamed carries former_names: %s", got)
	}
	resp, got := srv.Do(t, "GET", "/admin/v1/objects/operation/support.reply", "")
	if resp.StatusCode != http.StatusNotFound ||
		!strings.Contains(string(got), `"code":"not_found"`) ||
		!strings.Contains(string(got), "operation support.reply does not exist: it was renamed to support.answer") {
		t.Fatalf("GET the former name: %d %s", resp.StatusCode, got)
	}
}

// A batch job created with a former operation name is stored under the current name.
func TestFormerOperationNameBatch(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	fakeRename(t, srv, core.KindOperation, "support.reply", "support.answer")

	resp, body := srv.Do(t, http.MethodPost, "/v1/batch/jobs", `{"spec":{"operation":"support.reply"},"rows":[`+
		`{"custom_id":"r1","request":{"messages":[{"role":"user","content":[{"type":"text","text":"hello"}]}]}}]}`)
	var job core.BatchJob
	if err := json.Unmarshal(body, &job); err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	if job.Operation != "support.answer" || job.Spec.Operation != "support.answer" {
		t.Fatalf("job operation %q, spec %q; want support.answer", job.Operation, job.Spec.Operation)
	}
}

// A live name always wins: once an operation holds a former name again, a call to it runs on that operation, with
// no X-Bobr-Renamed, and the renamed operation no longer lists it among its former names.
func TestFormerNameLiveNameWins(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	fakeRename(t, srv, core.KindOperation, "support.reply", "support.answer")
	holdAgain(t, srv, "support.reply", "support.answer")

	resp, body := srv.Do(t, "POST", "/v1/calls", `{"operation":"support.reply",`+formerNamesTurn+`}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call to the live name: %d %s", resp.StatusCode, body)
	}
	wantRenamed(t, "a live name", resp)
	if n := callsOf(t, srv, "support.reply"); n != 1 {
		t.Fatalf("support.reply has %d calls, want 1", n)
	}
	if n := callsOf(t, srv, "support.answer"); n != 0 {
		t.Fatalf("support.answer has %d calls, want 0", n)
	}
	if resp, got := srv.Do(t, "GET", "/admin/v1/objects/operation/support.reply", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("GET the live name: %d %s", resp.StatusCode, got)
	}
	if _, got := srv.Do(t, "GET", "/admin/v1/objects/operation/support.answer", ""); strings.Contains(string(got), "former_names") {
		t.Fatalf("a former name a live operation holds again is still listed: %s", got)
	}
}

// What must not change: an operation no object ever had is still registered, under group unsorted, while the
// project has former names.
func TestFormerNamesLeaveRegisteringAlone(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	fakeRename(t, srv, core.KindOperation, "support.reply", "support.answer")

	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "agents.plan")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call to a new operation: %d %s", resp.StatusCode, body)
	}
	wantRenamed(t, "a new operation", resp)
	resp, got := srv.Do(t, "GET", "/admin/v1/objects/operation/agents.plan", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(got), `"group":"unsorted"`) {
		t.Fatalf("the new operation is not registered: %d %s", resp.StatusCode, got)
	}
	if n := callsOf(t, srv, "agents.plan"); n != 1 {
		t.Fatalf("agents.plan has %d calls, want 1", n)
	}
}

// A realtime socket opened on a former operation name runs as the current operation, and its 101 says so.
func TestFormerOperationNameRealtime(t *testing.T) {
	srv, _, _, _ := rtSetup(t)
	fakeRename(t, srv, core.KindOperation, "call.live", "call.voice")

	conn, resp := realtimeDial(t, srv, "/v1/realtime/listen?encoding=linear16&model=live-m", core.HeaderOperation, "call.live")
	wantRenamed(t, "the 101", resp, "operation call.live is now call.voice")
	callID := resp.Header.Get(core.HeaderCallID)
	in := realtimeFrames(conn)
	_ = conn.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", true))
	realtimeNext(t, in)
	if rows := realtimeRows(t, srv, callID, 2); rows[len(rows)-1].Operation != "call.voice" {
		t.Fatalf("the socket's row names %q, want call.voice", rows[len(rows)-1].Operation)
	}
}
