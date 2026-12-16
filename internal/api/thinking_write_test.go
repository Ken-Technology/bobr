// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// thinkingWarnings is the thinking_level warnings of a write's answer.
func thinkingWarnings(ws []core.CheckResult) []core.CheckResult {
	var out []core.CheckResult
	for _, w := range ws {
		if w.Name == "thinking_level" {
			out = append(out, w)
		}
	}
	return out
}

// TestThinkingWriteRefusedEverywhere: the API, the CLI, the MCP tool, apply and the variant routes all refuse a level
// the operation's own model lacks, with the same sentence, and an empty level clears it; a group write that reaches it
// is warned, not refused, and a write answers each warning once.
func TestThinkingWriteRefusedEverywhere(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil) // small-1: low, medium and high; support.reply asks low
	srv.MustCLI(t, "model", "add", "small-2", "--tier", "fake-a", "--price-input", "1", "--price-output", "2")
	const refusal = "operation support.reply asks for thinking max, but model small-1 has only low, medium and high"

	// The object route.
	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/operation/support.reply", `{"patch":{"settings":{"thinking":"max"}}}`)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), `"invalid"`) || !strings.Contains(string(body), refusal) {
		t.Fatalf("PATCH: %d %s", resp.StatusCode, body)
	}

	// The CLI.
	_, stderr, code := srv.CLI(t, "op", "set", "support.reply", "--thinking", "max")
	if code != 5 || !strings.Contains(stderr, refusal) {
		t.Fatalf("op set: exit %d, stderr %s", code, stderr)
	}

	// Apply.
	resp, body = srv.Do(t, "POST", "/admin/v1/apply",
		`[{"kind":"operation","name":"support.reply","spec":{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"max","max_tokens":512}}}]`)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), refusal) {
		t.Fatalf("apply: %d %s", resp.StatusCode, body)
	}

	// The variant route.
	_, stderr, code = srv.CLI(t, "variant", "add", "support.reply", "b", "--weight", "0", "--thinking", "max")
	if code != 5 || !strings.Contains(stderr, "operation support.reply variant b asks for thinking max, but model small-1 has only low, medium and high") {
		t.Fatalf("variant add: exit %d, stderr %s", code, stderr)
	}

	// A switch to a model with no thinking control must clear the level, and --thinking '' does.
	_, stderr, code = srv.CLI(t, "op", "set", "support.reply", "--model", "small-2")
	if code != 5 || !strings.Contains(stderr, "operation support.reply asks for thinking low, but model small-2 has no thinking control: leave the level unset") {
		t.Fatalf("op set --model small-2: exit %d, stderr %s", code, stderr)
	}
	var set struct {
		Object core.Object `json:"object"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "op", "set", "support.reply", "--model", "small-2", "--thinking", "", "--json")), &set); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(set.Object.Spec), `"thinking"`) {
		t.Fatalf("--thinking '' left a level: %s", set.Object.Spec)
	}
	srv.MustCLI(t, "op", "set", "support.reply", "--model", "small-1", "--thinking", "low")

	// The MCP tool refuses with the same sentence, and takes "thinking": "" as the CLI takes --thinking ''.
	if res := mcpTool(t, srv, "op_set", map[string]any{"name": "support.reply", "thinking": "max"}); res["isError"] != true ||
		!strings.Contains(mcpText(res), refusal) {
		t.Fatalf("op_set thinking max: %v", res)
	}
	if res := mcpTool(t, srv, "op_set", map[string]any{"name": "support.reply", "model": "small-2", "thinking": ""}); res["isError"] == true {
		t.Fatalf("op_set with an empty thinking: %s", mcpText(res))
	}
	obj, err := srv.Store.GetObject(context.Background(), srv.Project, core.KindOperation, "support.reply")
	if err != nil || strings.Contains(string(obj.Spec), `"thinking"`) || !strings.Contains(string(obj.Spec), `"small-2"`) {
		t.Fatalf("op_set with an empty thinking left %s (%v)", obj.Spec, err)
	}
	srv.MustCLI(t, "op", "set", "support.reply", "--model", "small-1", "--thinking", "low")

	// A group write reaches several models: a dry run answers the warning and refuses nothing.
	srv.MustCLI(t, "op", "add", "support.plain", "--group", "support", "--model", "small-1")
	var dry struct {
		Warnings []core.CheckResult `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "set", "group", "support", "--spec", `{"settings":{"thinking":"max"}}`, "--dry-run", "--json")), &dry); err != nil {
		t.Fatal(err)
	}
	want := core.CheckResult{Name: "thinking_level", OK: false, Advisory: true,
		Message: "operation support.plain takes thinking max from group support, but model small-1 has only low, medium and high: it is sent high"}
	if len(dry.Warnings) != 1 || dry.Warnings[0] != want {
		t.Fatalf("group dry run warnings %+v, want %+v", dry.Warnings, want)
	}

	// A variant that names only its model takes the operation's level: warned once, written.
	var added struct {
		Warnings []core.CheckResult `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "variant", "add", "support.reply", "c", "--weight", "0", "--model", "small-2", "--json")), &added); err != nil {
		t.Fatal(err)
	}
	if ws := thinkingWarnings(added.Warnings); len(ws) != 1 ||
		ws[0].Message != "operation support.reply variant c asks for thinking low, but model small-2 has no thinking control: no level is sent" {
		t.Fatalf("variant c warnings %+v", added.Warnings)
	}

	// The group write itself, not a dry run: warned once, written.
	var written struct {
		Change   *core.Change       `json:"change"`
		Warnings []core.CheckResult `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "set", "group", "support", "--spec", `{"settings":{"thinking":"max"}}`, "--json")), &written); err != nil {
		t.Fatal(err)
	}
	if ws := thinkingWarnings(written.Warnings); written.Change == nil || len(ws) != 1 || ws[0] != want {
		t.Fatalf("group write: change %+v, warnings %+v, want one %+v", written.Change, written.Warnings, want)
	}
	// The CLI prints each warning once, after the write's line.
	stdout, stderr, code := srv.CLI(t, "set", "group", "support", "--spec", `{"settings":{"thinking":"minimal","max_tokens":700}}`)
	if code != 0 || strings.Count(stdout, "warn: thinking_level: ") != 1 ||
		!strings.Contains(stdout, "warn: thinking_level: operation support.plain takes thinking minimal from group support, but model small-1 has only low, medium and high") {
		t.Fatalf("group write: exit %d, stdout %s, stderr %s", code, stdout, stderr)
	}

	// variant set --thinking '' clears a variant's own level and keeps its model.
	srv.MustCLI(t, "variant", "set", "support.reply", "c", "--model", "small-1", "--thinking", "high")
	var cleared struct {
		Objects []core.Object `json:"objects"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "variant", "set", "support.reply", "c", "--thinking", "", "--json")), &cleared); err != nil {
		t.Fatal(err)
	}
	var op core.OperationSpec
	if len(cleared.Objects) != 1 || json.Unmarshal(cleared.Objects[0].Spec, &op) != nil {
		t.Fatalf("variant set --thinking '': %+v", cleared.Objects)
	}
	found := false
	for _, v := range op.Variants {
		if v.Name == "c" {
			found = true
			if v.Settings.Thinking != core.ThinkingUnset || v.Settings.Model != "small-1" {
				t.Fatalf("variant c after --thinking '': %+v", v.Settings)
			}
		}
	}
	if !found {
		t.Fatalf("variant c is gone: %s", cleared.Objects[0].Spec)
	}
}

// TestThinkingRenameKeepsStoredLevel: bobr rename moves an operation, or the model its operations name, with a level
// the model lacks already stored: the rename saves and warns nothing, as the mismatch is the same one under its new
// name.
func TestThinkingRenameKeepsStoredLevel(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil) // small-1: low, medium and high
	// The stored mismatch, made the way one comes to exist: small-1 has max while support.pin is added with it.
	srv.MustCLI(t, "set", "model", "small-1", "--patch", `{"capabilities":{"thinking_levels":["low","medium","high","max"]}}`, "--reason", "r")
	srv.MustCLI(t, "op", "add", "support.pin", "--group", "support", "--model", "small-1", "--thinking", "max")
	srv.MustCLI(t, "set", "model", "small-1", "--patch", `{"capabilities":{"thinking_levels":["low","medium","high"]}}`, "--reason", "r")

	for _, args := range [][]string{
		{"rename", "operation", "support.pin", "support.pinned", "--dry-run"},
		{"rename", "operation", "support.pin", "support.pinned"},
		{"rename", "model", "small-1", "small-9", "--dry-run"},
		{"rename", "model", "small-1", "small-9"},
	} {
		stdout, stderr, code := srv.CLI(t, append(args, "--json")...)
		var ans struct {
			Warnings []core.CheckResult `json:"warnings"`
		}
		if code != 0 || json.Unmarshal([]byte(stdout), &ans) != nil || len(thinkingWarnings(ans.Warnings)) != 0 {
			t.Fatalf("%v: exit %d, stdout %s, stderr %s", args, code, stdout, stderr)
		}
	}
	obj, err := srv.Store.GetObject(context.Background(), srv.Project, core.KindOperation, "support.pinned")
	if err != nil || !strings.Contains(string(obj.Spec), `"small-9"`) || !strings.Contains(string(obj.Spec), `"max"`) {
		t.Fatalf("support.pinned after the renames: %s (%v)", obj.Spec, err)
	}
}
