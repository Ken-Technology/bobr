// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"encoding/json"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// slackPost is what a Slack incoming webhook gets: the title in bold, then the text. Slack does not sign.
func slackPost(n core.Notification) (post, error) {
	body, err := json.Marshal(map[string]string{"text": "*" + n.Title + "*\n" + n.Text})
	if err != nil {
		return post{}, err
	}
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	return post{body: body, header: h}, nil
}
