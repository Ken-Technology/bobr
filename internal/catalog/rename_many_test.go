// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestRenameManyBuildsAndPrints: bobr rename-many sends every OLD=NEW pair of one kind, and prints the set.
func TestRenameManyBuildsAndPrints(t *testing.T) {
	cmd, _, ok := catalog.Find([]string{"rename-many"})
	if !ok || cmd.PrintArgs == nil {
		t.Fatal("no command rename-many with PrintArgs")
	}
	if catalog.ToolName(cmd) != "rename_many" || !cmd.Write {
		t.Fatalf("rename-many: tool %q write %v", catalog.ToolName(cmd), cmd.Write)
	}
	v := catalog.Values{"kind": "operation", "pair": []string{"support.reply=help.reply", "support.classify=help.classify"}}
	req, err := cmd.Build(v)
	if err != nil || req.Method != "POST" || req.Path != "/admin/v1/renames" {
		t.Fatalf("build: %+v %v", req, err)
	}
	if got, _ := json.Marshal(req.Body); string(got) !=
		`{"kind":"operation","renames":[{"from":"support.reply","to":"help.reply"},{"from":"support.classify","to":"help.classify"}]}` {
		t.Fatalf("body %s", got)
	}
	for _, bad := range []string{"support.reply", "=help.reply", "support.reply="} {
		if _, err := cmd.Build(catalog.Values{"kind": "operation", "pair": []string{bad}}); err == nil ||
			err.Error() != fmt.Sprintf("pair must be OLD=NEW, got %q", bad) {
			t.Fatalf("pair %q: %v", bad, err)
		}
	}

	// answer is the route's answer: a dry run's set and changes have id 0.
	answer := func(set, first, second int) string {
		return fmt.Sprintf(`{"change_set":{"id":%d,"title":"Rename 2 operations"},"changes":[`+
			`{"id":%d,"kind":"operation","name":"help.reply","version":4,"renamed_from":"support.reply"},`+
			`{"id":%d,"kind":"operation","name":"help.classify","version":2,"renamed_from":"support.classify"}],"warnings":[]}`,
			set, first, second)
	}
	var out bytes.Buffer
	if err := cmd.PrintArgs(&out, v, []byte(answer(12, 51, 52))); err != nil {
		t.Fatal(err)
	}
	if s, want := out.String(), "renamed 2 operations (change set 12, 2 changes)\n"+
		"renamed operation support.reply to help.reply at version 4 (change 51)\n"+
		"renamed operation support.classify to help.classify at version 2 (change 52)\n"; s != want {
		t.Errorf("rename-many printed %q, want %q", s, want)
	}
	v["dry-run"] = true
	out.Reset()
	if err := cmd.PrintArgs(&out, v, []byte(answer(0, 0, 0))); err != nil {
		t.Fatal(err)
	}
	if s, want := out.String(), "would rename operation support.reply to help.reply at version 4\n"+
		"would rename operation support.classify to help.classify at version 2\n"+
		"dry run: renaming 2 operations would write 2 changes; nothing was written\n"; s != want {
		t.Errorf("rename-many --dry-run printed %q, want %q", s, want)
	}
	// A kind of two words reads as words.
	out.Reset()
	if err := cmd.PrintArgs(&out, catalog.Values{"kind": "rate_limit", "pair": []string{"a=b", "c=d"}}, []byte(answer(13, 53, 54))); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.HasPrefix(s, "renamed 2 rate limits (change set 13, 2 changes)\n") {
		t.Errorf("rename-many of rate limits printed %q", s)
	}
}

// TestRenameManyCommand: bobr rename-many renames two operations as one change set against a live server.
func TestRenameManyCommand(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	srv.MustCLI(t, "op", "add", "support.classify", "--group", "support", "--model", "small-1")
	out := srv.MustCLI(t, "rename-many", "operation", "--pair", "support.reply=help.reply", "--pair", "support.classify=help.classify",
		"--note", "clearer names")
	if !strings.Contains(out, "renamed 2 operations (change set ") ||
		!strings.Contains(out, "renamed operation support.reply to help.reply at version") ||
		!strings.Contains(out, "renamed operation support.classify to help.classify at version") {
		t.Fatalf("rename-many printed %q", out)
	}
	if _, errOut, code := srv.CLI(t, "rename-many", "operation", "--pair", "help.reply=a.1", "--pair", "help.reply=a.2"); code == 0 ||
		!strings.Contains(errOut, "operation help.reply is renamed twice") {
		t.Fatalf("a pair twice: %d %q", code, errOut)
	}
}
