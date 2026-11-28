// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
)

// TestCheckCommandsUndecidedOnUnreadableAnswer holds privacy check, prompt check and vendor test to what otel test
// does: a 200 the CLI cannot read, an empty body or one without the field the check decides on, exits 8, never 0,
// so a CI gate does not pass on it. A body that is not JSON at all is not printed and exits 1.
func TestCheckCommandsUndecidedOnUnreadableAnswer(t *testing.T) {
	srv := contractStartServer(t)
	for _, line := range [][]string{
		{"privacy", "check"},
		{"prompt", "check", "support/reply-system", "3"},
		{"vendor", "test", "fake-j", "--type", "evaluation"},
	} {
		words := strings.Join(line, " ")
		for _, c := range []struct {
			body string
			json bool
			want int
		}{
			{"", true, cli.ExitUndecided},
			{`{"changed": false}`, true, cli.ExitUndecided},
			{`{"changed": false}`, false, cli.ExitUndecided},
			{`{"unmet": null, "ok": null, "passed": null}`, true, cli.ExitUndecided},
			{"<html>bad gateway</html>", true, cli.ExitError},
			{"<html>bad gateway</html>", false, cli.ExitError},
		} {
			args := line
			if c.json {
				args = contractWith(line, "--json")
			}
			srv.answer(http.StatusOK, c.body)
			if _, errOut, code := contractRun(t, srv.URL, args...); code != c.want {
				t.Errorf("bobr %s (json %v) on a 200 %q: exit %d, stderr %q; want %d", words, c.json, c.body, code, errOut, c.want)
			}
		}
	}
}
