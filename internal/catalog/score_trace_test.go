// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

const (
	cliTrace = "4bf92f3577b34da6a3ce929d0e0e4736"
	cliSpan  = "00f067aa0ba902b7"
)

func TestScoreAddOnSpan(t *testing.T) {
	srv := servertest.Start(t)
	out := srv.MustCLI(t, "score", "add", "--trace", cliTrace, "--span", cliSpan, "--name", "correct", "--value", "0", "--json")
	var added struct {
		Scores []core.Score `json:"scores"`
	}
	if err := json.Unmarshal([]byte(out), &added); err != nil || len(added.Scores) != 1 || added.Scores[0].TraceID != cliTrace ||
		added.Scores[0].SpanID != cliSpan || added.Scores[0].Value == nil || *added.Scores[0].Value != 0 {
		t.Fatalf("score add --json: %v\n%s", err, out)
	}
	out = srv.MustCLI(t, "score", "add", "--trace", cliTrace, "--name", "resolved", "--choice", "yes")
	if want := "score resolved on trace " + cliTrace + ": yes\nnext: bobr score list --trace " + cliTrace + "\n"; out != want {
		t.Fatalf("score add printed %q, want %q", out, want)
	}
	out = srv.MustCLI(t, "score", "add", "--trace", cliTrace, "--span", cliSpan, "--name", "tool_ok", "--value", "1")
	if want := "score tool_ok on trace " + cliTrace + " span " + cliSpan + ": 1\nnext: bobr score list --trace " + cliTrace + "\n"; out != want {
		t.Fatalf("score add printed %q, want %q", out, want)
	}
	var list struct {
		Scores []core.Score `json:"scores"`
	}
	out = srv.MustCLI(t, "score", "list", "--trace", cliTrace, "--json")
	if err := json.Unmarshal([]byte(out), &list); err != nil || len(list.Scores) != 3 || list.Scores[0].ID != added.Scores[0].ID {
		t.Fatalf("score list --trace --json: %v\n%s", err, out)
	}
	out = srv.MustCLI(t, "score", "list", "--trace", cliTrace, "--span", cliSpan)
	if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) != 2 || !strings.HasPrefix(lines[0], "correct ") ||
		!strings.HasPrefix(lines[1], "tool_ok ") {
		t.Fatalf("score list --span printed %q", out)
	}
	if out = srv.MustCLI(t, "score", "list", "--trace", "5bf92f3577b34da6a3ce929d0e0e4736"); out != "no scores\n" {
		t.Fatalf("score list on a trace with none printed %q", out)
	}
}

func TestScoreTargetFlags(t *testing.T) {
	srv := servertest.Start(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"score", "add", "--call", core.NewID(), "--trace", cliTrace, "--name", "correct", "--value", "1"},
			"name one target: --call, --trace or --session"},
		{[]string{"score", "add", "--span", cliSpan, "--name", "correct", "--value", "1"}, "name one target: --call, --trace or --session"},
		{[]string{"score", "add", "--session", "s1", "--span", cliSpan, "--name", "correct", "--value", "1"}, "--span needs --trace"},
		{[]string{"score", "add", "--name", "correct", "--value", "1"}, "name one target: --call, --trace or --session"},
		{[]string{"score", "list", "--trace", cliTrace, "--session", "s1"}, "name one target: --call, --trace or --session"},
		{[]string{"score", "list"}, "name one target: --call, --trace or --session"},
	} {
		out, stderr, code := srv.CLI(t, c.args...)
		if code != 2 || !strings.Contains(stderr, c.want) {
			t.Errorf("%v: exit %d, want 2 and %q\nstdout: %s\nstderr: %s", c.args, code, c.want, out, stderr)
		}
	}
}

func TestScoreListSession(t *testing.T) {
	srv := servertest.Start(t)
	out := srv.MustCLI(t, "score", "add", "--session", "s1", "--name", "satisfied", "--value", "1")
	if want := "score satisfied on session s1: 1\nnext: bobr score list --session s1\n"; out != want {
		t.Fatalf("score add printed %q, want %q", out, want)
	}
	srv.MustCLI(t, "score", "add", "--session", "s1", "--name", "resolved", "--choice", "yes")
	out = srv.MustCLI(t, "score", "list", "--session", "s1")
	if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) != 2 ||
		strings.Join(strings.Fields(lines[0])[:4], " ") != "satisfied - feedback 1" ||
		strings.Join(strings.Fields(lines[1])[:4], " ") != "resolved - feedback yes" {
		t.Fatalf("score list --session printed %q", out)
	}
	if out = srv.MustCLI(t, "score", "list", "--session", "s2"); out != "no scores\n" {
		t.Fatalf("score list on a session with none printed %q", out)
	}
}
