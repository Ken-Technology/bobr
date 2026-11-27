// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A title and text that hold Slack's control characters, such as a caller's cancel reason "<!channel>" or
// "<https://x|View job>", are posted escaped, so Slack shows them as written: no ping, no link. A security rule.
func TestSlackEscapesControlCharacters(t *testing.T) {
	p, err := slackPost(core.Notification{Title: "Batch job j1 canceled <!here>",
		Text: "Canceled: <!channel> & <https://x.example|View job>."})
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]string
	if err := json.Unmarshal(p.body, &body); err != nil {
		t.Fatal(err)
	}
	want := "*Batch job j1 canceled &lt;!here&gt;*\nCanceled: &lt;!channel&gt; &amp; &lt;https://x.example|View job&gt;."
	if len(body) != 1 || body["text"] != want {
		t.Fatalf("body %s, want text %q", p.body, want)
	}
}
