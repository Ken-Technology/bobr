// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"strings"
	"testing"
)

// TestPromptShowVariables: prompt show lists the variables a spec declares, an optional one with no default as
// "(optional)", and with none declared the variables its template uses, each required.
func TestPromptShowVariables(t *testing.T) {
	for _, c := range []struct {
		name, spec, want string
	}{
		{"optional, no default", `{"type":"text","text":"Hi {{name}}","variables":[{"name":"name","required":false}]}`,
			"variables: name (optional)\n"},
		{"none declared", `{"type":"text","text":"Hi {{name}} on {{plan}}, {{name}}"}`, "variables: name, plan\n"},
	} {
		var buf bytes.Buffer
		body := `{"name":"a/b","version":1,"newest_version":1,"labels":[],"reason":"r","actor":"x","created_at":"2026-06-01T10:00:00Z",` +
			`"spec":` + c.spec + `}`
		if err := printPromptShow(&buf, []byte(body)); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if out := buf.String(); !strings.Contains(out, "\n"+c.want+"\n") {
			t.Errorf("%s: printed %q, want a line %q", c.name, out, c.want)
		}
	}
}
