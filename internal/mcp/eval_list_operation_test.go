// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package mcp_test

import (
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/mcp"
)

// eval_list with operation sends the filter and refuses an answer that holds a run of another operation, or of none,
// as a server older than the filter gives; the operation's runs alone, or no operation asked, answer as before.
func TestEvalListRefusesAnotherOperationsRuns(t *testing.T) {
	s := mcp.New(catalog.All(), "test")
	old := `{"runs":[{"id":"r1","operation":"support.reply"},{"id":"r2"}]}`
	for _, c := range []struct {
		args    map[string]any
		body    string
		refused bool
	}{
		{map[string]any{"operation": "support.reply"}, old, true},
		{map[string]any{"operation": "support.reply"}, `{"runs":[{"id":"r1","operation":"support.reply"},{"id":"r2","operation":"support.classify"}]}`, true},
		{map[string]any{"operation": "support.reply"}, `{"runs":[{"id":"r1","operation":"support.reply"}]}`, false},
		{map[string]any{"operation": "support.reply"}, `{"runs":[]}`, false},
		{map[string]any{}, old, false},
	} {
		d := &mcpFakeDoer{status: 200, body: c.body}
		isErr, text := toolCall(t, s, d, "eval_list", c.args)
		switch {
		case len(d.got) != 1:
			t.Errorf("%v on %s: %d requests, want 1", c.args, c.body, len(d.got))
		case c.args["operation"] != nil && d.got[0].Query.Get("operation") != c.args["operation"]:
			t.Errorf("%v: sent query %v, want the operation", c.args, d.got[0].Query)
		case c.refused && (!isErr || !strings.Contains(text, `"unsupported"`) || !strings.Contains(text, "by operation needs a newer bobr server")):
			t.Errorf("%v on %s: isError %v, text %s; want the unsupported error", c.args, c.body, isErr, text)
		case !c.refused && (isErr || !strings.Contains(text, `"runs"`)):
			t.Errorf("%v on %s: isError %v, text %s; want the runs", c.args, c.body, isErr, text)
		}
	}
}
