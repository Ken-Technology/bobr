// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"strings"
	"testing"
)

// calls export writes only rows on stdout, so `bobr calls export > calls.ndjson` never holds an error: it
// refuses --json, and no error after the flags are read prints there as JSON, wherever a --json word sits on
// the command line. A flag it cannot read is still a usage error in JSON under --json, as
// TestCLIContractLocalCommands wants of every local command.
func TestCallsExportNoJSONOnStdout(t *testing.T) {
	vars := map[string]string{"HOME": t.TempDir(), "BOBR_URL": "http://127.0.0.1:9", "BOBR_KEY": "bobr_test"} // nothing answers there
	for _, c := range []struct {
		args   []string
		code   int
		stderr string
	}{
		{[]string{"--json"}, ExitUsage, "bobr calls export: takes no --json; its output is already JSON, one row per line\n"},
		{[]string{"--json", "--since", "soon"}, ExitUsage, "bobr calls export: takes no --json"},
		{[]string{"--where", "-json"}, ExitNetwork, "error: cannot reach bobr at http://127.0.0.1:9"},
		{[]string{"--where", "-json", "--since", "soon"}, ExitUsage, "bobr calls export: --since takes an RFC 3339 time"},
	} {
		stdout, stderr, code := upCLI(t, vars, append([]string{"calls", "export"}, c.args...)...)
		if code != c.code || stdout != "" || !strings.HasPrefix(stderr, c.stderr) {
			t.Errorf("calls export %q: exit %d\nstdout: %s\nstderr: %s\nwant exit %d, nothing on stdout and %q", c.args, code, stdout, stderr, c.code, c.stderr)
		}
	}
}
