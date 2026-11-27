// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// slackEscape escapes the three characters Slack reads as control characters, as Slack's formatting guide asks:
// a title or text that holds "<!channel>" or "<https://x|View>" is shown as written, never a ping or a link.
var slackEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// slackPost is what a Slack incoming webhook gets: the title in bold, then the text, both escaped. Slack does
// not sign.
func slackPost(n core.Notification) (post, error) {
	body, err := json.Marshal(map[string]string{"text": "*" + slackEscape.Replace(n.Title) + "*\n" + slackEscape.Replace(n.Text)})
	if err != nil {
		return post{}, err
	}
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	return post{body: body, header: h}, nil
}
