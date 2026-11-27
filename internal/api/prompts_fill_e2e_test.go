// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/changehook"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// replySystemVars declares the two variables of support/reply-system, both required.
const replySystemVars = `[{"name":"customer_name"},{"name":"product"}]`

// fillSlice is acceptance step 2 on a fresh server with support/reply-system v1 written, labeled production and,
// when bind is true, bound to support.reply, each with an object write.
func fillSlice(t *testing.T, bind bool) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t)
	fv := fakevendor.Start(t)
	fillPrompt(t, srv, fv, nil, bind)
	return srv, fv
}

// fillPrompt registers the slice on srv with vendors a and b (RegisterSlice), then writes support/reply-system v1,
// labels it production and, when bind is true, binds it to support.reply.
func fillPrompt(t *testing.T, srv *servertest.Server, a, b *fakevendor.Vendor, bind bool) {
	t.Helper()
	srv.RegisterSlice(t, a, b)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Freply-system",
		`{"spec":{"type":"text","text":`+jsonText(replySystemV1)+`,"variables":`+replySystemVars+`}}`)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Freply-system", `{"spec":{"labels":{"production":1}}}`)
	if bind {
		promptWrite(t, srv, "PATCH", "/admin/v1/objects/operation/support.reply",
			`{"patch":{"settings":{"prompt":{"name":"support/reply-system","label":"production"}}}}`)
	}
}

// fillNative is a POST /v1/calls on support.reply with one user turn and body variables (a JSON object, or "").
func fillNative(t *testing.T, srv *servertest.Server, variables string) (*http.Response, []byte) {
	t.Helper()
	body := `{"operation":"support.reply",`
	if variables != "" {
		body += `"variables":` + variables + `,`
	}
	body += `"request":{"messages":[{"role":"user","content":[{"type":"text","text":"Where is my order?"}]}]}}`
	return srv.Do(t, "POST", "/v1/calls", body)
}

// vendorChats are the chat requests fv received, oldest first.
func vendorChats(fv *fakevendor.Vendor) []fakevendor.Request {
	return slices.DeleteFunc(fv.Requests(), func(r fakevendor.Request) bool { return r.Path != "/v1/chat/completions" })
}

// sentTurn is one message the vendor received, its content as text.
type sentTurn struct{ Role, Text string }

// lastSent is the messages of the newest chat request fv received.
func lastSent(t *testing.T, fv *fakevendor.Vendor) []sentTurn {
	t.Helper()
	chats := vendorChats(fv)
	if len(chats) == 0 {
		t.Fatal("the vendor received no chat request")
	}
	var body struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(chats[len(chats)-1].Body, &body); err != nil {
		t.Fatal(err)
	}
	var out []sentTurn
	for _, m := range body.Messages {
		var s string
		if json.Unmarshal(m.Content, &s) != nil { // a list of text parts
			var parts []struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(m.Content, &parts); err != nil {
				t.Fatalf("content %s: %v", m.Content, err)
			}
			for _, p := range parts {
				s += p.Text
			}
		}
		out = append(out, sentTurn{m.Role, s})
	}
	return out
}

// newestRow is the newest ledger row of support.reply, from `bobr calls list --op support.reply --json`.
func newestRow(t *testing.T, srv *servertest.Server) core.CallRow {
	t.Helper()
	rows := nativeRows(t, srv, "support.reply")
	if len(rows) == 0 {
		t.Fatal("support.reply has no rows")
	}
	return rows[0]
}

func errMessage(t *testing.T, body []byte) string {
	t.Helper()
	msg, _ := at(decode(t, body), "error", "message").(string)
	return msg
}

// TestPromptFillNative is acceptance step 4: the native route's variables fill the bound prompt, which the vendor
// receives as the system message, and the row names the prompt version.
func TestPromptFillNative(t *testing.T) {
	srv, fv := fillSlice(t, true)
	resp, body := fillNative(t, srv, `{"customer_name":"Ana","product":"Widget"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	want := []sentTurn{{"system", "You answer for Widget. The customer is Ana.\n"}, {"user", "Where is my order?"}}
	if got := lastSent(t, fv); !slices.Equal(got, want) {
		t.Fatalf("the vendor received %+v, want %+v", got, want)
	}
	out := srv.MustCLI(t, "calls", "list", "--op", "support.reply", "--json")
	if !strings.Contains(out, `"prompt_name": "support/reply-system"`) || !strings.Contains(out, `"prompt_version": 1`) {
		t.Fatalf("calls list: %s", out)
	}
	if row := newestRow(t, srv); row.Status != "ok" || row.PromptName != "support/reply-system" || row.PromptVersion != 1 {
		t.Fatalf("newest row %+v", row)
	}
}

// TestPromptFillOpenAIRoute is acceptance step 5: bobr_variables in an OpenAI body fill the prompt and never
// reach the vendor.
func TestPromptFillOpenAIRoute(t *testing.T) {
	srv, fv := fillSlice(t, true)
	resp, body := chat(t, srv, `{"model":"small-1","messages":[{"role":"user","content":"Hi"}],`+
		`"bobr_variables":{"customer_name":"Ana","product":"Widget"}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	want := []sentTurn{{"system", "You answer for Widget. The customer is Ana.\n"}, {"user", "Hi"}}
	if got := lastSent(t, fv); !slices.Equal(got, want) {
		t.Fatalf("the vendor received %+v, want %+v", got, want)
	}
	chats := vendorChats(fv)
	if b := chats[len(chats)-1].Body; bytes.Contains(b, []byte("bobr_variables")) {
		t.Fatalf("the vendor received bobr_variables: %s", b)
	}
	if row := oneRow(t, srv, resp); row.PromptName != "support/reply-system" || row.PromptVersion != 1 {
		t.Fatalf("row %+v", row)
	}
}

// TestPromptFillAnthropicRoute: bobr_variables in an Anthropic body fill the prompt and never reach the vendor. The
// call goes to an Anthropic-format vendor (fake-b), whose adapter sends the body's other fields of its own format
// (metadata here) on, so a bobr_variables left in the request would reach it too.
func TestPromptFillAnthropicRoute(t *testing.T) {
	srv := servertest.Start(t)
	fa, fb := fakevendor.Start(t), fakevendor.Start(t)
	fillPrompt(t, srv, fa, fb, true)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	srv.MustCLI(t, "op", "set", "support.reply", "--vendors", "fake-b,fake-a", "--reason", "anthropic first")
	resp, body := srv.Do(t, "POST", "/v1/messages", `{"model":"small-1","max_tokens":64,"messages":[{"role":"user","content":"Hi"}],`+
		`"metadata":{"user_id":"u-1"},"bobr_variables":{"customer_name":"Ana","product":"Widget"}}`, core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if n := len(vendorChats(fa)); n != 0 {
		t.Fatalf("fake-a received %d requests; the call should go to fake-b", n)
	}
	sent := slices.DeleteFunc(fb.Requests(), func(r fakevendor.Request) bool { return r.Path != "/v1/messages" })
	if len(sent) != 1 {
		t.Fatalf("fake-b received %d /v1/messages requests, want 1", len(sent))
	}
	var got struct {
		System   json.RawMessage `json:"system"`
		Metadata map[string]any  `json:"metadata"`
	}
	b := sent[0].Body
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(got.System, []byte("You answer for Widget. The customer is Ana.")) || got.Metadata["user_id"] != "u-1" {
		t.Fatalf("fake-b received %s", b)
	}
	if bytes.Contains(b, []byte("bobr_variables")) {
		t.Fatalf("the vendor received bobr_variables: %s", b)
	}
}

// TestPromptFillMissingVariable is acceptance step 6: a missing variable refuses the call before any vendor
// attempt, and the refused row names the prompt version.
func TestPromptFillMissingVariable(t *testing.T) {
	srv, fv := fillSlice(t, true)
	resp, body := fillNative(t, srv, `{"customer_name":"Ana"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "support/reply-system v1 needs variable product")
	if n := len(vendorChats(fv)); n != 0 {
		t.Fatalf("the vendor received %d requests", n)
	}
	if row := newestRow(t, srv); row.Status != "refused" || row.PromptName != "support/reply-system" || row.PromptVersion != 1 ||
		row.ErrorKind != core.ErrBadRequest {
		t.Fatalf("newest row %+v", row)
	}

	// A bad value in bobr_variables is refused the same way, on the OpenAI route.
	resp, body = chat(t, srv, `{"model":"small-1","messages":[{"role":"user","content":"Hi"}],`+
		`"bobr_variables":{"customer_name":"Ana","product":{"name":"Widget"}}}`)
	wantOpenAIError(t, resp, body, http.StatusBadRequest, "invalid", "")
	if msg := errMessage(t, body); !strings.Contains(msg, "support/reply-system v1") || !strings.Contains(msg, "product") ||
		strings.Contains(msg, "Widget") {
		t.Fatalf("bad value: %s", body)
	}
	if row := oneRow(t, srv, resp); row.Status != "refused" || row.PromptName != "support/reply-system" || row.PromptVersion != 1 {
		t.Fatalf("bad value row %+v", row)
	}
	if n := len(vendorChats(fv)); n != 0 {
		t.Fatalf("the vendor received %d requests", n)
	}
}

// TestPromptFillNoInjection is acceptance step 7: a value that looks like a variable is sent as it is.
func TestPromptFillNoInjection(t *testing.T) {
	srv, fv := fillSlice(t, true)
	resp, body := fillNative(t, srv, `{"customer_name":"{{product}}","product":"Widget"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if got := lastSent(t, fv); len(got) == 0 || got[0].Text != "You answer for Widget. The customer is {{product}}.\n" {
		t.Fatalf("the vendor received %+v", got)
	}
}

// TestPromptFillVariablesTwice: variables at the top level and in request is refused; a top-level number is sent
// as JSON writes it; request.variables alone fills the prompt.
func TestPromptFillVariablesTwice(t *testing.T) {
	srv, fv := fillSlice(t, true)
	resp, body := srv.Do(t, "POST", "/v1/calls", `{"operation":"support.reply","variables":{"customer_name":"Ana","product":"Widget"},`+
		`"request":{"variables":{"customer_name":"Ana","product":"Widget"},"messages":[{"role":"user","content":[{"type":"text","text":"Hi"}]}]}}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "variables are set at the top level and in request; send them once")
	if row := newestRow(t, srv); row.Status != "refused" || row.ID != resp.Header.Get(core.HeaderCallID) {
		t.Fatalf("newest row %+v", row)
	}
	if n := len(vendorChats(fv)); n != 0 {
		t.Fatalf("the vendor received %d requests", n)
	}

	resp, body = srv.Do(t, "POST", "/v1/calls", `{"operation":"support.reply","variables":{"customer_name":"Ana","product":3},`+
		`"request":{"messages":[{"role":"user","content":[{"type":"text","text":"Hi"}]}]}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a number: %d %s", resp.StatusCode, body)
	}
	if got := lastSent(t, fv); got[0].Text != "You answer for 3. The customer is Ana.\n" {
		t.Fatalf("the vendor received %+v", got)
	}

	resp, body = srv.Do(t, "POST", "/v1/calls", `{"operation":"support.reply",`+
		`"request":{"variables":{"customer_name":"Bo","product":"Gadget"},"messages":[{"role":"user","content":[{"type":"text","text":"Hi"}]}]}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("request.variables: %d %s", resp.StatusCode, body)
	}
	if got := lastSent(t, fv); got[0].Text != "You answer for Gadget. The customer is Bo.\n" {
		t.Fatalf("the vendor received %+v", got)
	}

	// A bad top-level value is refused by the fill step, which names the prompt; variables with no request are
	// refused by the route.
	resp, body = fillNative(t, srv, `{"customer_name":"Ana","product":null}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "support/reply-system v1: variables product must be strings, numbers or booleans")
	resp, body = srv.Do(t, "POST", "/v1/calls", `{"operation":"support.reply","variables":{"product":"Widget"}}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "variables need a request: they fill the prompt of a chat call")
}

// TestPromptFillNativeBadValue: a top-level variables value that is an object, on the native route, is refused
// like the same value in bobr_variables: the message and the refused row name the prompt and its version, and the
// vendor gets nothing. On an operation that binds no prompt the variables are not checked, so the call runs.
func TestPromptFillNativeBadValue(t *testing.T) {
	srv, fv := fillSlice(t, true)
	resp, body := fillNative(t, srv, `{"customer_name":"Ana","product":{"a":1}}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "support/reply-system v1: variables product must be strings, numbers or booleans")
	if row := newestRow(t, srv); row.Status != "refused" || row.PromptName != "support/reply-system" || row.PromptVersion != 1 ||
		row.ID != resp.Header.Get(core.HeaderCallID) {
		t.Fatalf("newest row %+v", row)
	}
	if n := len(vendorChats(fv)); n != 0 {
		t.Fatalf("the vendor received %d requests", n)
	}

	srv, fv = fillSlice(t, false)
	if resp, body = fillNative(t, srv, `{"customer_name":"Ana","product":{"a":1}}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("no prompt bound: %d %s", resp.StatusCode, body)
	}
	if chats := vendorChats(fv); len(chats) != 1 || bytes.Contains(chats[0].Body, []byte("bobr_variables")) {
		t.Fatalf("no prompt bound: the vendor received %d requests: %+v", len(chats), chats)
	}
}

// TestPromptFillLabelMoveAndRevert is acceptance step 8: moving the label with an object write changes what the
// next call sends, and reverting that change puts it back. The change webhook receives both changes.
func TestPromptFillLabelMoveAndRevert(t *testing.T) {
	srv, fv := fillSlice(t, true)
	var mu sync.Mutex
	var delivered []string
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		delivered = append(delivered, r.Header.Get(changehook.HeaderDelivery))
		mu.Unlock()
	}))
	defer receiver.Close()
	hook, ok := srv.Parts.Store.(*changehook.Store)
	if !ok {
		t.Fatalf("Parts.Store is %T, want *changehook.Store", srv.Parts.Store)
	}
	promptWrite(t, srv, "PUT", "/admin/v1/objects/settings/project", fmt.Sprintf(`{"spec":{"change_webhook_url":%q}}`, receiver.URL))
	hook.Wait()

	const v2 = "You reply for {{product}}. The customer is {{customer_name}}.\n"
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Freply-system",
		`{"spec":{"type":"text","text":`+jsonText(v2)+`,"variables":`+replySystemVars+`}}`)
	_, move := changesWritten(t)(changesWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Freply-system",
		`{"spec":{"labels":{"production":2}}}`))

	// sends retries the call for at most 10 seconds until the vendor receives want, and checks the row's version.
	sends := func(want string, version int64) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(200 * time.Millisecond) {
			resp, body := fillNative(t, srv, `{"customer_name":"Ana","product":"Widget"}`)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("%d %s", resp.StatusCode, body)
			}
			if got := lastSent(t, fv); got[0].Text == want {
				if row := oneRow(t, srv, resp); row.PromptVersion != version || row.PromptName != "support/reply-system" {
					t.Fatalf("row %+v, want version %d", row, version)
				}
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("the vendor still received %+v after 10 seconds, want %q", lastSent(t, fv), want)
			}
		}
	}
	sends("You reply for Widget. The customer is Ana.\n", 2)

	_, undo := changesWritten(t)(changesWrite(t, srv, "POST", fmt.Sprintf("/admin/v1/changes/%d/revert", move.ID), ""))
	if undo.RevertOf == nil || *undo.RevertOf != move.ID {
		t.Fatalf("revert change %+v", undo)
	}
	sends("You answer for Widget. The customer is Ana.\n", 1)

	hook.Wait()
	mu.Lock()
	got := slices.Clone(delivered)
	mu.Unlock()
	for _, id := range []int64{move.ID, undo.ID} {
		if !slices.Contains(got, fmt.Sprint(id)) {
			t.Fatalf("the webhook received changes %v, want %d among them", got, id)
		}
	}
}

// TestPromptFillNotServed: a bound prompt the snapshot leaves out refuses the call with 404, before any vendor
// attempt.
func TestPromptFillNotServed(t *testing.T) {
	srv, fv := fillSlice(t, true)
	// srv.Store is the store under the wrappers, so no prompt guard reads this write. The include names a prompt
	// that does not exist, so the snapshot leaves the only version of support/x out.
	if _, _, err := srv.Store.Put(context.Background(), core.PutObject{Project: "demo", Kind: core.KindPrompt, Name: "support/x",
		Spec: json.RawMessage(`{"type":"text","text":"A {{> support/missing}}"}`), Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	promptWrite(t, srv, "PATCH", "/admin/v1/objects/operation/support.reply",
		`{"patch":{"settings":{"prompt":{"name":"support/x","label":"latest"}}}}`)
	if p := cliResolve(t, srv); p.Settings.Prompt == nil || p.Settings.Prompt.Name != "support/x" || p.Prompt != nil {
		t.Fatalf("resolve: binding %+v, prompt %+v", p.Settings.Prompt, p.Prompt)
	}

	resp, body := fillNative(t, srv, `{"customer_name":"Ana","product":"Widget"}`)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "")
	if msg := errMessage(t, body); !strings.Contains(msg, "support/x@latest") || !strings.Contains(msg, "support.reply") {
		t.Fatalf("message %q", msg)
	}
	if n := len(vendorChats(fv)); n != 0 {
		t.Fatalf("the vendor received %d requests", n)
	}
	if row := newestRow(t, srv); row.Status != "refused" || row.ID != resp.Header.Get(core.HeaderCallID) {
		t.Fatalf("newest row %+v", row)
	}
}

// TestReportedPromptHeader: with no binding, X-Bobr-Prompt names the version an app rendered itself when the
// snapshot holds it; otherwise the header is ignored, never refused.
func TestReportedPromptHeader(t *testing.T) {
	srv, fv := fillSlice(t, false)
	for _, c := range []struct {
		header  string
		name    string
		version int64
	}{
		{"support/reply-system@1", "support/reply-system", 1},
		{"support/reply-system@9", "", 0},
		{"support/other@1", "", 0},
	} {
		resp, body := chat(t, srv, `{"model":"small-1","messages":[{"role":"user","content":"Hi"}]}`, core.HeaderPrompt, c.header)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s", c.header, resp.StatusCode, body)
		}
		if row := oneRow(t, srv, resp); row.Status != "ok" || row.PromptName != c.name || row.PromptVersion != c.version {
			t.Fatalf("%s: row %+v", c.header, row)
		}
		if got := lastSent(t, fv); len(got) != 1 || got[0].Role != "user" {
			t.Fatalf("%s: the vendor received %+v", c.header, got)
		}
	}
}
