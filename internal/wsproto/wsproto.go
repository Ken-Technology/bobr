// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package wsproto is the part of RFC 6455 websockets the realtime relay needs: the opening handshake on both
// sides, reading and writing frames, and Pipe, which relays one socket to another frame for frame. It never
// offers or accepts an extension (no permessage-deflate), so a frame read from one side is a valid frame for
// the other side as it stands. It is written from the RFC; nothing in it is ported from other code.
package wsproto

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// The opcodes.
const (
	OpContinuation byte = 0x0
	OpText         byte = 0x1
	OpBinary       byte = 0x2
	OpClose        byte = 0x8
	OpPing         byte = 0x9
	OpPong         byte = 0xA
)

// The close codes bobr sends or reads.
const (
	CloseNormal        = 1000
	CloseGoingAway     = 1001
	CloseProtocolError = 1002
	CloseNoStatus      = 1005 // read only: a close frame with no code
	CloseAbnormal      = 1006 // read only: the connection dropped with no close frame
	ClosePolicy        = 1008
	CloseTooBig        = 1009
	CloseInternal      = 1011
)

var (
	ErrProtocol = errors.New("wsproto: protocol error")
	ErrTooBig   = errors.New("wsproto: message too big")
)

const (
	acceptGUID   = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	maxRefusal   = 64 << 10         // bytes of a refused handshake's body Dial keeps
	defaultIdle  = 30 * time.Second // the most one write may block when Conn.WriteIdle is 0
	maxCloseText = 123              // a close reason's bytes: a control frame holds 125
)

// AcceptKey is the Sec-WebSocket-Accept value for the client's Sec-WebSocket-Key.
func AcceptKey(key string) string {
	sum := sha1.Sum([]byte(key + acceptGUID))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// hasToken reports whether a comma-separated header holds token, in any case.
func hasToken(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for _, t := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), token) {
				return true
			}
		}
	}
	return false
}

// CheckUpgrade reports why r is not a websocket upgrade bobr answers, or nil when it is one.
func CheckUpgrade(r *http.Request) error {
	key, err := base64.StdEncoding.DecodeString(r.Header.Get("Sec-WebSocket-Key"))
	switch {
	case r.Method != http.MethodGet || !r.ProtoAtLeast(1, 1) || r.ProtoMajor != 1:
		return errors.New("a websocket upgrade is a GET over HTTP/1.1")
	case !hasToken(r.Header, "Connection", "upgrade") || !hasToken(r.Header, "Upgrade", "websocket"):
		return errors.New("the request does not ask for a websocket upgrade")
	case r.Header.Get("Sec-WebSocket-Version") != "13":
		return errors.New("Sec-WebSocket-Version must be 13")
	case err != nil || len(key) != 16:
		return errors.New("Sec-WebSocket-Key must be 16 bytes in base64")
	}
	return nil
}

// Accept answers r's upgrade with 101, the extra headers and no extension, and returns the socket. The
// connection's deadlines are cleared: the server's write deadline belongs to the HTTP answer.
func Accept(w http.ResponseWriter, r *http.Request, extra http.Header) (*Conn, error) {
	if err := CheckUpgrade(r); err != nil {
		return nil, err
	}
	nc, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return nil, fmt.Errorf("wsproto: hijack: %w", err)
	}
	_ = nc.SetDeadline(time.Time{})
	var b strings.Builder
	b.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ")
	b.WriteString(AcceptKey(r.Header.Get("Sec-WebSocket-Key")))
	b.WriteString("\r\n")
	clean := strings.NewReplacer("\r", "", "\n", "")
	for k, vs := range extra {
		for _, v := range vs {
			b.WriteString(clean.Replace(k) + ": " + clean.Replace(v) + "\r\n")
		}
	}
	b.WriteString("\r\n")
	_ = nc.SetWriteDeadline(time.Now().Add(defaultIdle))
	if _, err = rw.WriteString(b.String()); err == nil {
		err = rw.Flush()
	}
	if err != nil {
		_ = nc.Close()
		return nil, fmt.Errorf("wsproto: write the 101: %w", err)
	}
	_ = nc.SetWriteDeadline(time.Time{})
	// Read the connection itself, after the bytes the server's reader holds: that reader ends the request's
	// context on a read error, so a caller that hangs up would look like the context ending.
	var src io.Reader = nc
	if n := rw.Reader.Buffered(); n > 0 {
		held, _ := rw.Reader.Peek(n)
		src = io.MultiReader(bytes.NewReader(append([]byte(nil), held...)), nc)
	}
	return &Conn{Conn: nc, br: bufio.NewReader(src)}, nil
}

// HandshakeError is a Dial whose server answered something other than a valid 101.
type HandshakeError struct {
	Status int
	Header http.Header
	Body   []byte // at most the first 64 KiB
}

func (e *HandshakeError) Error() string {
	return fmt.Sprintf("wsproto: the server answered the upgrade with %d", e.Status)
}

// Dial opens a socket to rawURL (ws:// or wss://) through d, with header (the key, the vendor's headers)
// and never an extension, and returns it with the server's 101 answer. ctx bounds the dial and the
// handshake only: its deadline or its end stops a handshake that waits. A refused handshake is a
// *HandshakeError.
func Dial(ctx context.Context, rawURL string, header http.Header, d *net.Dialer, tlsConfig *tls.Config) (*Conn, *http.Response, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") || u.Host == "" {
		return nil, nil, errors.New("wsproto: the URL is not a ws:// or wss:// URL") // never the URL: it may hold a key
	}
	addr := u.Host
	if u.Port() == "" {
		addr = net.JoinHostPort(u.Hostname(), map[string]string{"ws": "80", "wss": "443"}[u.Scheme])
	}
	if d == nil {
		d = &net.Dialer{}
	}
	nc, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, err
	}
	// ctx's end, its deadline included, stops a handshake that waits. It runs after ctx.Err() is set, so a
	// handshake it stops always reports ctx's error, never a bare i/o timeout.
	tcp := nc // the closure below must not read nc, which becomes the TLS connection
	stop := context.AfterFunc(ctx, func() { _ = tcp.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	// fail closes the connection and returns err, or ctx's error when ctx ended the handshake.
	fail := func(resp *http.Response, err error) (*Conn, *http.Response, error) {
		_ = nc.Close()
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return nil, resp, err
	}
	if u.Scheme == "wss" {
		cfg := &tls.Config{MinVersion: tls.VersionTLS12}
		if tlsConfig != nil {
			cfg = tlsConfig.Clone()
		}
		if cfg.ServerName == "" {
			cfg.ServerName = u.Hostname()
		}
		cfg.NextProtos = []string{"http/1.1"} // the upgrade is HTTP/1.1: never h2
		tc := tls.Client(nc, cfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			return fail(nil, err)
		}
		nc = tc
	}
	keyBytes := make([]byte, 16)
	_, _ = rand.Read(keyBytes)
	key := base64.StdEncoding.EncodeToString(keyBytes)
	req := &http.Request{Method: http.MethodGet, URL: &url.URL{Path: u.Path, RawPath: u.RawPath, RawQuery: u.RawQuery},
		Host: u.Host, Header: http.Header{}, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1}
	for k, vs := range header {
		switch http.CanonicalHeaderKey(k) {
		case "Host", "Connection", "Upgrade", "Content-Length", "Transfer-Encoding",
			"Sec-Websocket-Key", "Sec-Websocket-Version", "Sec-Websocket-Extensions", "Sec-Websocket-Protocol":
			continue
		}
		req.Header[http.CanonicalHeaderKey(k)] = vs
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Key", key)
	req.Header.Set("Sec-WebSocket-Version", "13")
	if err := req.Write(nc); err != nil {
		return fail(nil, err)
	}
	br := bufio.NewReader(nc)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		return fail(nil, err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxRefusal))
		_ = nc.Close()
		return nil, resp, &HandshakeError{Status: resp.StatusCode, Header: resp.Header, Body: body}
	}
	// No extension and no subprotocol was offered, so a 101 that names one is not an answer to this request.
	if !hasToken(resp.Header, "Upgrade", "websocket") || !hasToken(resp.Header, "Connection", "upgrade") ||
		resp.Header.Get("Sec-WebSocket-Accept") != AcceptKey(key) ||
		resp.Header.Get("Sec-WebSocket-Extensions") != "" || resp.Header.Get("Sec-WebSocket-Protocol") != "" {
		_ = nc.Close()
		return nil, resp, fmt.Errorf("%w: the 101 answer is not a websocket upgrade bobr accepts", ErrProtocol)
	}
	if !stop() { // ctx ended as the handshake finished: its deadline may still be set
		return fail(resp, ctx.Err())
	}
	_ = nc.SetDeadline(time.Time{})
	return &Conn{Conn: nc, br: br, client: true}, resp, nil
}

// Conn is one open socket. ReadFrame is for one goroutine; WriteRaw may be called from any.
type Conn struct {
	net.Conn
	WriteIdle time.Duration // the most a write may wait with nothing taken; 0 means 30 s

	br        *bufio.Reader
	client    bool // this side is the client: it masks what it writes and reads only unmasked frames
	wmu       sync.Mutex
	closeSent bool  // a close frame was written; Pipe writes nothing after it
	werr      error // a write failed, maybe in the middle of a frame: nothing more is written
}

// NewConn wraps a connection that is already a socket: client is true on the side that dialed.
func NewConn(c net.Conn, client bool) *Conn {
	return &Conn{Conn: c, br: bufio.NewReader(c), client: client}
}

// closeNotice is the most Close waits for a TLS connection's close notice to go out.
const closeNotice = time.Second

// Close closes the connection. A TLS connection sends its close notice first, for at most closeNotice:
// tls.Conn.Close sets a 5-second write deadline of its own for it, past any set before, so with a side that
// stopped reading it would block that long. Past closeNotice, the connection under the TLS one is closed,
// which ends that write.
func (c *Conn) Close() error {
	tc, ok := c.Conn.(*tls.Conn)
	if !ok {
		return c.Conn.Close()
	}
	t := time.AfterFunc(closeNotice, func() { _ = tc.NetConn().Close() })
	defer t.Stop()
	return tc.Close()
}

// Frame is one frame as read.
type Frame struct {
	Fin     bool
	Opcode  byte
	Masked  bool
	Raw     []byte // the whole frame as it came, header included: what Pipe forwards
	Payload []byte // unmasked
}

// ReadFrame reads one frame of at most max payload bytes (ErrTooBig past it). A frame that breaks the
// rules (an RSV bit, the wrong masking for this side, a reserved opcode, a long or fragmented control
// frame, a close frame with a 1-byte body, a 64-bit length with its top bit set) is ErrProtocol.
func (c *Conn) ReadFrame(max int64) (Frame, error) {
	h := make([]byte, 2, 14)
	if _, err := io.ReadFull(c.br, h); err != nil {
		return Frame{}, err
	}
	f := Frame{Fin: h[0]&0x80 != 0, Opcode: h[0] & 0x0f, Masked: h[1]&0x80 != 0}
	n := uint64(h[1] & 0x7f)
	switch n {
	case 126:
		h = append(h, 0, 0)
		if _, err := io.ReadFull(c.br, h[2:4]); err != nil {
			return Frame{}, err
		}
		n = uint64(binary.BigEndian.Uint16(h[2:4]))
	case 127:
		h = append(h, 0, 0, 0, 0, 0, 0, 0, 0)
		if _, err := io.ReadFull(c.br, h[2:10]); err != nil {
			return Frame{}, err
		}
		n = binary.BigEndian.Uint64(h[2:10])
	}
	switch {
	case h[0]&0x70 != 0, f.Masked == c.client, n>>63 != 0,
		f.Opcode > OpBinary && f.Opcode < OpClose, f.Opcode > OpPong,
		f.Opcode >= OpClose && (n > 125 || !f.Fin), f.Opcode == OpClose && n == 1:
		return Frame{}, ErrProtocol
	case n > uint64(max):
		return Frame{}, ErrTooBig
	}
	hl := len(h)
	if f.Masked {
		h = append(h, 0, 0, 0, 0)
		if _, err := io.ReadFull(c.br, h[hl:]); err != nil {
			return Frame{}, err
		}
	}
	raw := make([]byte, len(h)+int(n))
	copy(raw, h)
	if _, err := io.ReadFull(c.br, raw[len(h):]); err != nil {
		return Frame{}, err
	}
	f.Raw, f.Payload = raw, raw[len(h):]
	if f.Masked {
		mask := h[hl : hl+4]
		f.Payload = append([]byte(nil), f.Payload...)
		for i := range f.Payload {
			f.Payload[i] ^= mask[i%4]
		}
	}
	return f, nil
}

// WriteRaw writes b, a whole frame. It fails when the other side takes nothing for WriteIdle, and after
// a write that failed, which may have cut a frame: the socket is then lost.
func (c *Conn) WriteRaw(b []byte) error {
	_, err := c.send(b, false)
	return err
}

// writePiece is the most one write deadline covers: a large frame goes out in pieces, each with a fresh
// deadline, so WriteIdle cuts off a side that stopped reading, never one that reads slowly.
const writePiece = 64 << 10

// send writes b unless a close was already written (it then reports false, with no error) or a write
// failed (false, with that error); isClose marks b as the close.
func (c *Conn) send(b []byte, isClose bool) (bool, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.werr != nil || c.closeSent {
		return false, c.werr
	}
	c.closeSent = isClose
	idle := c.WriteIdle
	if idle <= 0 {
		idle = defaultIdle
	}
	for len(b) > 0 {
		_ = c.SetWriteDeadline(time.Now().Add(idle))
		n, err := c.Conn.Write(b[:min(len(b), writePiece)])
		if err != nil {
			c.werr = err
			return true, err
		}
		b = b[n:]
	}
	return true, nil
}

// Encode builds one final frame of op with payload, masked with a random key when mask is set (a client's frames).
func Encode(op byte, payload []byte, mask bool) []byte {
	n := len(payload)
	b := make([]byte, 0, 14+n)
	b = append(b, 0x80|op)
	m := byte(0)
	if mask {
		m = 0x80
	}
	switch {
	case n < 126:
		b = append(b, m|byte(n))
	case n <= 0xffff:
		b = binary.BigEndian.AppendUint16(append(b, m|126), uint16(n))
	default:
		b = binary.BigEndian.AppendUint64(append(b, m|127), uint64(n))
	}
	if !mask {
		return append(b, payload...)
	}
	var key [4]byte
	_, _ = rand.Read(key[:])
	b = append(b, key[:]...)
	start := len(b)
	b = append(b, payload...)
	for i := range payload {
		b[start+i] ^= key[i%4]
	}
	return b
}

// CloseFrame builds a close frame with code and reason, the reason cut to 123 bytes of whole characters.
func CloseFrame(code int, reason string, mask bool) []byte {
	for len(reason) > maxCloseText {
		_, size := utf8.DecodeLastRuneInString(reason)
		reason = reason[:len(reason)-size]
	}
	return Encode(OpClose, append(binary.BigEndian.AppendUint16(nil, uint16(code)), reason...), mask)
}

// CloseCode reads a close frame's payload: its code (1005 when it has none) and its reason.
func CloseCode(payload []byte) (int, string) {
	if len(payload) < 2 {
		return CloseNoStatus, ""
	}
	return int(binary.BigEndian.Uint16(payload)), string(payload[2:])
}
