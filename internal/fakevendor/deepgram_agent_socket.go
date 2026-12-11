// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/wsproto"
)

func init() {
	addFormat("GET /v1/agent/converse", format{answer: deepgramAgentSocket, fail: deepgramFail, carries: tokenAuth("Token")})
}

// deepgramAgentSocket is /v1/agent/converse, Deepgram's Voice Agent: Welcome first; the caller's first message
// must be a Settings text message, answered with SettingsApplied, else an Error and a 1008 close. Then each
// binary message is echoed as agent audio of the same size, and other text messages (KeepAlive,
// InjectUserMessage, ...) are taken silently.
func deepgramAgentSocket(w http.ResponseWriter, req Request, _ Reply) {
	socket(w, req, http.Header{"dg-request-id": {dgSocketID}}, func(s *fakeSocket) {
		s.sendJSON(map[string]any{"type": "Welcome", "request_id": dgSocketID})
		settled := false
		for {
			msg, ok := s.read()
			if !ok {
				return
			}
			if !settled {
				if !msg.Text || dgType(msg.Data) != "Settings" {
					s.sendJSON(map[string]any{"type": "Error", "description": "the first message must be Settings", "code": "UNPARSABLE_CLIENT_MESSAGE"})
					s.close(wsproto.ClosePolicy, "settings first")
					return
				}
				settled = true
				s.sendJSON(map[string]any{"type": "SettingsApplied"})
				continue
			}
			if !msg.Text {
				s.sendBinary(make([]byte, len(msg.Data)))
			}
		}
	})
}
