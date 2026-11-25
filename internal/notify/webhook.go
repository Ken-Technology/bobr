// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"encoding/json"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/changehook"
	"github.com/Ken-Technology/bobr/internal/core"
)

// webhookPost is what a webhook channel sends: the whole notification as JSON. When signed, the header
// X-Bobr-Signature is "sha256=" and the hex HMAC-SHA256 of exactly the bytes sent, keyed with secret,
// as the change webhooks sign.
func webhookPost(n core.Notification, secret []byte, signed bool) (post, error) {
	body, err := json.Marshal(n)
	if err != nil {
		return post{}, err
	}
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	if signed {
		h.Set(core.HeaderSignature, changehook.Sign(secret, body))
	}
	return post{body: body, header: h}, nil
}
