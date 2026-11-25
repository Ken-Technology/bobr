// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// includeSlice is the slice of acceptance step 2 with support/tone v1 "Be brief." and support/reply-system v1
// "Hello {{customer_name}}. {{> support/tone}}", each labelled production, and support.reply bound to
// support/reply-system@production, all written with the bobr prompt commands.
func includeSlice(t *testing.T) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t)
	fv := fakevendor.Start(t)
	srv.RegisterSlice(t, fv, nil)
	includeSet(t, srv, "support/tone", "Be brief.", 1)
	includeSet(t, srv, "support/reply-system", "Hello {{customer_name}}. {{> support/tone}}", 1)
	srv.MustCLI(t, "prompt", "bind", "support.reply", "support/reply-system@production", "--reason", "include test")
	return srv, fv
}

// includeSet writes text as version of prompt name with `bobr prompt set`, then labels that version production
// with `bobr prompt label set`.
func includeSet(t *testing.T, srv *servertest.Server, name, text string, version int64) {
	t.Helper()
	out := srv.MustCLI(t, "prompt", "set", name, "--text", text, "--reason", "include test")
	v := strconv.FormatInt(version, 10)
	if out != "created "+name+" v"+v+"\n" && out != name+" is now v"+v+"\n" {
		t.Fatalf("prompt set %s: %q, want v%d", name, out, version)
	}
	srv.MustCLI(t, "prompt", "label", "set", name, "production", "--version", v, "--reason", "include test")
}

// includeResolve is GET /admin/v1/resolve?operation=support.reply, decoded.
func includeResolve(t *testing.T, srv *servertest.Server) core.Resolved {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/resolve?operation=support.reply", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("resolve: %d %s", resp.StatusCode, body)
	}
	var res core.Resolved
	if err := json.Unmarshal(body, &res); err != nil {
		t.Fatalf("resolve: %v: %s", err, body)
	}
	return res
}

// includeCall makes one call of support.reply with variables (a JSON object, or "") and returns the system text
// the vendor received.
func includeCall(t *testing.T, srv *servertest.Server, fv *fakevendor.Vendor, variables string) string {
	t.Helper()
	resp, body := fillNative(t, srv, variables)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call: %d %s", resp.StatusCode, body)
	}
	sent := lastSent(t, fv)
	if len(sent) != 2 || sent[0].Role != "system" || sent[1] != (sentTurn{"user", "Where is my order?"}) {
		t.Fatalf("the vendor received %+v", sent)
	}
	return sent[0].Text
}

// includeEventually calls until the vendor receives want as the system text, for at most 10 seconds while the
// snapshot reloads.
func includeEventually(t *testing.T, srv *servertest.Server, fv *fakevendor.Vendor, variables, want string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		got := includeCall(t, srv, fv, variables)
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the vendor received system %q 10 seconds after the change, want %q", got, want)
		}
	}
}

// TestIncludeReachesVendor: a bound prompt that includes another reaches the vendor expanded, and resolve names
// the included version.
func TestIncludeReachesVendor(t *testing.T) {
	srv, fv := includeSlice(t)
	if got := includeCall(t, srv, fv, `{"customer_name":"Ana"}`); got != "Hello Ana. Be brief." {
		t.Fatalf("the vendor received system %q", got)
	}
	res := includeResolve(t, srv)
	if res.Prompt == nil || res.Prompt.Version != 1 ||
		!reflect.DeepEqual(res.Prompt.Includes, []core.PromptVersionRef{{Name: "support/tone", Version: 1}}) {
		t.Fatalf("resolve prompt = %+v", res.Prompt)
	}
	if strings.Contains(res.Prompt.Text, "{{>") {
		t.Fatalf("the served template holds an include: %q", res.Prompt.Text)
	}
	if row := newestRow(t, srv); row.PromptName != "support/reply-system" || row.PromptVersion != 1 {
		t.Fatalf("newest row %+v", row)
	}
}

// TestIncludeFollowsLabel is acceptance step 10's label move: moving the included prompt's label changes the next
// call, the resolved includes and the config hash, with no write to the prompt that includes it.
func TestIncludeFollowsLabel(t *testing.T) {
	srv, fv := includeSlice(t)
	if got := includeCall(t, srv, fv, `{"customer_name":"Ana"}`); got != "Hello Ana. Be brief." {
		t.Fatalf("the vendor received system %q", got)
	}
	before := includeResolve(t, srv)

	includeSet(t, srv, "support/tone", "Be warm.", 2)
	includeEventually(t, srv, fv, `{"customer_name":"Ana"}`, "Hello Ana. Be warm.")
	after := includeResolve(t, srv)
	if after.Prompt == nil || after.Prompt.Version != 1 ||
		!reflect.DeepEqual(after.Prompt.Includes, []core.PromptVersionRef{{Name: "support/tone", Version: 2}}) {
		t.Fatalf("resolve prompt after the move = %+v", after.Prompt)
	}
	if after.ConfigHash == before.ConfigHash {
		t.Fatalf("config_hash %q did not change", after.ConfigHash)
	}
}

// TestIncludeConflictsAndCycle is acceptance step 10's refusals: the included prompt's label and the prompt itself
// cannot go while a held version includes it, and a version that includes its includer is refused as a cycle.
func TestIncludeConflictsAndCycle(t *testing.T) {
	srv, _ := includeSlice(t)

	_, errOut, code := srv.CLI(t, "set", "prompt_labels", "support/tone", "--patch", `{"labels":{"production":null}}`, "--reason", "drop")
	if code != cli.ExitAPI || !strings.Contains(errOut, "conflict") || !strings.Contains(errOut, "used by support/reply-system v1") {
		t.Fatalf("drop the label: exit %d, stderr %q", code, errOut)
	}
	_, errOut, code = srv.CLI(t, "delete", "prompt", "support/tone", "--reason", "drop")
	if code != cli.ExitAPI || !strings.Contains(errOut, "conflict") || !strings.Contains(errOut, "used by support/reply-system v1") {
		t.Fatalf("delete the prompt: exit %d, stderr %q", code, errOut)
	}

	_, errOut, code = srv.CLI(t, "prompt", "set", "support/tone", "--text", "{{> support/reply-system}}", "--reason", "loop")
	if code != cli.ExitAPI || !strings.Contains(errOut, "invalid") || !strings.Contains(errOut, "cycle") ||
		!strings.Contains(errOut, "support/tone -> support/reply-system -> support/tone") {
		t.Fatalf("a tone version that includes reply-system: exit %d, stderr %q", code, errOut)
	}
	if obj := registryGet(t, srv, "prompt", "support/tone"); obj.Version != 1 || !strings.Contains(string(obj.Spec), "Be brief.") {
		t.Fatalf("support/tone after the refused write: %+v", obj)
	}
	var labels core.PromptLabelsSpec
	if obj := registryGet(t, srv, "prompt_labels", "support/tone"); json.Unmarshal(obj.Spec, &labels) != nil ||
		!reflect.DeepEqual(labels.Labels, map[string]int64{"production": 1}) {
		t.Fatalf("support/tone labels after the refused writes: %s", obj.Spec)
	}
}

// TestIncludePinnedVersion: an include that pins an old, unlabelled version is written, held and served.
func TestIncludePinnedVersion(t *testing.T) {
	srv := servertest.Start(t)
	fv := fakevendor.Start(t)
	srv.RegisterSlice(t, fv, nil)
	srv.MustCLI(t, "prompt", "set", "support/footer", "--text", "F1", "--reason", "include test")
	srv.MustCLI(t, "prompt", "set", "support/footer", "--text", "F2", "--reason", "include test")
	srv.MustCLI(t, "prompt", "set", "support/pinned", "--text", "X {{> support/footer@v1}}", "--reason", "include test")
	srv.MustCLI(t, "prompt", "bind", "support.reply", "support/pinned@v1", "--reason", "include test")
	if got := includeCall(t, srv, fv, ""); got != "X F1" {
		t.Fatalf("the vendor received system %q", got)
	}
	if p := includeResolve(t, srv).Prompt; p == nil ||
		!reflect.DeepEqual(p.Includes, []core.PromptVersionRef{{Name: "support/footer", Version: 1}}) {
		t.Fatalf("resolve prompt = %+v", p)
	}
}

// TestIncludeLimitsOnWrite: a chain of six nested includes is refused when it is written; five pass.
func TestIncludeLimitsOnWrite(t *testing.T) {
	srv := servertest.Start(t)
	includeSet(t, srv, "c/p6", "end", 1)
	for i := 5; i >= 1; i-- {
		includeSet(t, srv, "c/p"+strconv.Itoa(i), "{{> c/p"+strconv.Itoa(i+1)+"}}", 1)
	}
	_, errOut, code := srv.CLI(t, "prompt", "set", "c/p0", "--text", "{{> c/p1}}", "--reason", "too deep")
	if code != cli.ExitAPI || !strings.Contains(errOut, "invalid") ||
		!strings.Contains(errOut, "deeper than 5 levels: c/p1 -> c/p2 -> c/p3 -> c/p4 -> c/p5 -> c/p6") {
		t.Fatalf("six levels: exit %d, stderr %q", code, errOut)
	}
	if _, _, code := srv.CLI(t, "get", "prompt", "c/p0"); code == cli.ExitOK {
		t.Fatal("the refused prompt was written")
	}
}

// TestIncludedVariables: the resolved prompt's variables cover the included prompt's, and a default there fills
// a call that leaves the variable out.
func TestIncludedVariables(t *testing.T) {
	srv, fv := includeSlice(t)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Ftone",
		`{"spec":{"type":"text","text":"Be {{mood}}.","variables":[{"name":"mood","required":false,"default":"calm"}]}}`)
	srv.MustCLI(t, "prompt", "label", "set", "support/tone", "production", "--version", "2", "--reason", "include test")

	includeEventually(t, srv, fv, `{"customer_name":"Ana"}`, "Hello Ana. Be calm.")
	p := includeResolve(t, srv).Prompt
	no := false
	want := []core.PromptVariable{{Name: "customer_name"}, {Name: "mood", Required: &no, Default: "calm"}}
	if p == nil || !reflect.DeepEqual(p.Variables, want) {
		t.Fatalf("resolve prompt = %+v, want variables %+v", p, want)
	}
	if got := includeCall(t, srv, fv, `{"customer_name":"Ana","mood":"warm"}`); got != "Hello Ana. Be warm." {
		t.Fatalf("with mood: the vendor received system %q", got)
	}

	// customer_name stays required.
	resp, body := fillNative(t, srv, `{"mood":"warm"}`)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(errMessage(t, body), "support/reply-system v1 needs variable customer_name") {
		t.Fatalf("without customer_name: %d %s", resp.StatusCode, body)
	}
}
