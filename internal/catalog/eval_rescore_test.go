// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

func TestRescoreCommand(t *testing.T) {
	c, _, ok := catalog.Find([]string{"eval", "rescore"})
	if !ok || catalog.ToolName(c) != "eval_rescore" || !c.Mutates || c.CLIOnly {
		t.Fatalf("eval rescore: found %v, tool %q, mutates %v, CLI only %v", ok, catalog.ToolName(c), c.Mutates, c.CLIOnly)
	}
	id := core.NewID()
	req, err := c.Prepare(catalog.Values{"run": id, "fresh": true})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(req.Body)
	if req.Method != "POST" || req.Path != "/admin/v1/eval/runs/"+id+"/rescore" || string(body) != `{"fresh":true}` {
		t.Fatalf("rescore --fresh: %s %s %s", req.Method, req.Path, body)
	}
	req, err = c.Prepare(catalog.Values{"run": id, "dry-run": true})
	if err != nil {
		t.Fatal(err)
	}
	if req.Query.Get("dry_run") != "true" || req.Path != "/admin/v1/eval/runs/"+id+"/rescore" {
		t.Fatalf("rescore --dry-run: %s %s?%s", req.Method, req.Path, req.Query.Encode())
	}

	e := evaltest.Start(t)
	e.Rules(fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(2)...)
	e.Suite(t, "smoke", "gold", core.ScorerSpec{Name: "starts-good", Type: core.ScorerRegex, Pattern: "^GOOD"})
	parent := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})

	out := e.Srv.MustCLI(t, "eval", "rescore", parent.ID)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "rescore run ") || !strings.HasSuffix(lines[0], " started from "+parent.ID) ||
		!strings.HasPrefix(lines[1], "next: bobr eval show ") {
		t.Fatalf("eval rescore printed %q", out)
	}
	newID := strings.TrimPrefix(lines[1], "next: bobr eval show ")
	if lines[0] != "rescore run "+newID+" started from "+parent.ID {
		t.Fatalf("eval rescore printed %q, want the new run %s on both lines", out, newID)
	}
	e.Wait(t, newID)
	dry := e.Srv.MustCLI(t, "eval", "rescore", parent.ID, "--dry-run")
	if !strings.HasPrefix(dry, "would run ") || !strings.Contains(dry, "x 1 candidate x 1 repeat") ||
		!strings.HasSuffix(strings.TrimSpace(dry), "nothing was started") {
		t.Fatalf("eval rescore --dry-run printed %q", dry)
	}

	var run core.EvalRun
	if err := json.Unmarshal([]byte(e.Srv.MustCLI(t, "eval", "rescore", parent.ID, "--fresh", "--json")), &run); err != nil {
		t.Fatal(err)
	}
	if run.Kind != core.RunKindRescore || run.ParentRun != parent.ID || !run.Fresh {
		t.Fatalf("eval rescore --fresh --json answered %+v, want a fresh rescore of %s", run, parent.ID)
	}
	e.Wait(t, run.ID)
}
