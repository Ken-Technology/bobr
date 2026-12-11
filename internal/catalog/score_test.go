// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/mcp"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func TestScoreAddAndList(t *testing.T) {
	srv := servertest.Start(t)
	call := core.NewID()
	out := srv.MustCLI(t, "score", "add", "--call", call, "--name", "user_rating", "--value", "1", "--external-id", "fb-1")
	if want := "score user_rating on call " + call + ": 1\nnext: bobr score list --call " + call + "\n"; out != want {
		t.Fatalf("score add printed %q, want %q", out, want)
	}
	// The same external id replaces the score.
	srv.MustCLI(t, "score", "add", "--call", call, "--name", "user_rating", "--value", "0", "--external-id", "fb-1")
	var list struct {
		Scores []core.Score `json:"scores"`
	}
	out = srv.MustCLI(t, "score", "list", "--call", call, "--json")
	if err := json.Unmarshal([]byte(out), &list); err != nil || len(list.Scores) != 1 || list.Scores[0].Name != "user_rating" ||
		list.Scores[0].Source != core.ScoreSourceFeedback || list.Scores[0].Value == nil || *list.Scores[0].Value != 0 {
		t.Fatalf("score list --json: %v\n%s", err, out)
	}
	if !strings.Contains(out, `"source": "feedback"`) {
		t.Fatalf("score list --json does not hold the source as written: %s", out)
	}
	out = srv.MustCLI(t, "score", "list", "--call", call)
	if fields := strings.Fields(out); len(fields) != 6 || fields[0] != "user_rating" || fields[2] != "feedback" || fields[3] != "0" {
		t.Fatalf("score list printed %q", out)
	}
	if out = srv.MustCLI(t, "score", "list", "--call", core.NewID()); out != "no scores\n" {
		t.Fatalf("score list on a call with none printed %q", out)
	}
}

func TestScoreAddNeedsValueOrChoice(t *testing.T) {
	srv := servertest.Start(t)
	out, stderr, code := srv.CLI(t, "score", "add", "--call", core.NewID(), "--name", "user_rating")
	if code != 5 || !strings.Contains(stderr, "scores[0]: set value or choice") {
		t.Fatalf("score add with neither: exit %d, want 5\nstdout: %s\nstderr: %s", code, out, stderr)
	}
}

func TestScoreListPrintsJudges(t *testing.T) {
	c, _, ok := catalog.Find([]string{"score", "list"})
	if !ok {
		t.Fatal("no score list")
	}
	var b bytes.Buffer
	body := `{"scores":[{"id":"s1","name":"tone","criterion":"polite","source":"judge","judge":"tone-judge","judge_version":3,
		"state":"grader_error","created_at":"2026-11-24T10:03:00Z"},{"id":"s2","name":"verdict","source":"human","choice":"good",
		"state":"scored","created_at":"2026-11-24T10:04:00Z"}]}`
	if err := c.Print(&b, []byte(body)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != 2 || strings.Join(strings.Fields(lines[0]), " ") != "tone polite judge grader_error tone-judge v3 2026-11-24T10:03:00Z" ||
		strings.Join(strings.Fields(lines[1]), " ") != "verdict - human good - 2026-11-24T10:04:00Z" {
		t.Fatalf("printed:\n%s", b.String())
	}
}

func TestScoreToolsOnMCP(t *testing.T) {
	byName := map[string]mcp.Tool{}
	for _, tool := range mcp.New(catalog.All(), "test").Tools() {
		byName[tool.Name] = tool
	}
	add, ok := byName["score_add"]
	if !ok || add.Annotations.ReadOnlyHint || add.Annotations.DestructiveHint {
		t.Errorf("score_add: listed %v, annotations %+v; want neither read-only nor destructive", ok, add.Annotations)
	}
	if list, ok := byName["score_list"]; !ok || !list.Annotations.ReadOnlyHint {
		t.Errorf("score_list: listed %v, annotations %+v; want read-only", ok, list.Annotations)
	}
	if del, ok := byName["score_delete"]; !ok || !del.Annotations.DestructiveHint {
		t.Errorf("score_delete: listed %v, annotations %+v; want destructive", ok, del.Annotations)
	}
}

// score delete withdraws a score by its id or by --external-id; a repeat is not_found (exit 5), and naming both or
// neither is a usage error.
func TestScoreDelete(t *testing.T) {
	srv := servertest.Start(t)
	call := core.NewID()
	var added struct {
		Scores []core.Score `json:"scores"`
	}
	out := srv.MustCLI(t, "score", "add", "--call", call, "--name", "user_rating", "--value", "1", "--json")
	if err := json.Unmarshal([]byte(out), &added); err != nil || len(added.Scores) != 1 {
		t.Fatalf("score add --json: %v\n%s", err, out)
	}
	srv.MustCLI(t, "score", "add", "--call", call, "--name", "sent_unedited", "--value", "1", "--external-id", "fb-1")
	id := added.Scores[0].ID
	if out = srv.MustCLI(t, "score", "delete", id); out != "score "+id+" deleted\n" {
		t.Fatalf("score delete <id> printed %q", out)
	}
	if out = srv.MustCLI(t, "score", "delete", "--external-id", "fb-1"); out != "score with external id fb-1 deleted\n" {
		t.Fatalf("score delete --external-id printed %q", out)
	}
	if out = srv.MustCLI(t, "score", "list", "--call", call); out != "no scores\n" {
		t.Fatalf("score list after the deletes printed %q", out)
	}
	if _, stderr, code := srv.CLI(t, "score", "delete", id); code != 5 || !strings.Contains(stderr, "not_found") {
		t.Fatalf("score delete again: exit %d %q", code, stderr)
	}
	for _, args := range [][]string{{"score", "delete"}, {"score", "delete", id, "--external-id", "fb-1"}} {
		if _, stderr, code := srv.CLI(t, args...); code != 2 || !strings.Contains(stderr, "by its id or by --external-id") {
			t.Fatalf("%v: exit %d %q, want a usage error", args, code, stderr)
		}
	}
}
