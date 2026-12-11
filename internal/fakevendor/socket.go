// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/wsproto"
)

// Message is one whole data message a fake socket got from its caller.
type Message struct {
	Text bool
	Data []byte
}

// maxSocketFrame is the most payload of one frame a fake socket reads.
const maxSocketFrame = 16 << 20

// fakeSocket is one socket a format answers: it logs what the caller sends on the request.
type fakeSocket struct {
	c   *wsproto.Conn
	req Request
}

// socket accepts req's upgrade with the extra headers and runs serve on the socket, then closes it. A request that
// is not an upgrade answers 400 in its format's error shape.
func socket(w http.ResponseWriter, req Request, extra http.Header, serve func(s *fakeSocket)) {
	if wsproto.CheckUpgrade(req.in) != nil {
		formats[req.Pattern].fail(w, http.StatusBadRequest)
		return
	}
	c, err := wsproto.Accept(w, req.in, extra)
	if err != nil {
		return // the connection is gone
	}
	defer c.Close()
	serve(&fakeSocket{c: c, req: req})
}

// read returns the caller's next whole data message, logged on the request. A ping is answered with a pong; a
// close is answered with the same code and ends the socket (ok false), as does a dropped connection.
func (s *fakeSocket) read() (Message, bool) {
	var msg Message
	for {
		f, err := s.c.ReadFrame(maxSocketFrame)
		if err != nil {
			return Message{}, false
		}
		switch f.Opcode {
		case wsproto.OpClose:
			code, _ := wsproto.CloseCode(f.Payload)
			if code == wsproto.CloseNoStatus {
				code = wsproto.CloseNormal
			}
			_ = s.c.WriteRaw(wsproto.CloseFrame(code, "", false))
			return Message{}, false
		case wsproto.OpPing:
			_ = s.c.WriteRaw(wsproto.Encode(wsproto.OpPong, f.Payload, false))
			continue
		case wsproto.OpPong:
			continue
		case wsproto.OpText:
			msg = Message{Text: true}
		case wsproto.OpBinary:
			msg = Message{}
		} // a continuation frame adds to the message it continues
		msg.Data = append(msg.Data, f.Payload...)
		if !f.Fin {
			continue
		}
		s.req.v.mu.Lock()
		s.req.log.Messages = append(s.req.log.Messages, Message{Text: msg.Text, Data: slices.Clone(msg.Data)})
		s.req.v.mu.Unlock()
		return msg, true
	}
}

// sendJSON sends v as a text message.
func (s *fakeSocket) sendJSON(v any) {
	b, _ := json.Marshal(v)
	_ = s.c.WriteRaw(wsproto.Encode(wsproto.OpText, b, false))
}

// sendBinary sends b as a binary message.
func (s *fakeSocket) sendBinary(b []byte) {
	_ = s.c.WriteRaw(wsproto.Encode(wsproto.OpBinary, b, false))
}

// close sends a close frame and waits up to a second for the caller's reply.
func (s *fakeSocket) close(code int, reason string) {
	_ = s.c.WriteRaw(wsproto.CloseFrame(code, reason, false))
	_ = s.c.SetReadDeadline(time.Now().Add(time.Second))
	for {
		f, err := s.c.ReadFrame(maxSocketFrame)
		if err != nil || f.Opcode == wsproto.OpClose {
			return
		}
	}
}
