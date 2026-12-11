// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package wsproto

import (
	"context"
	"errors"
	"sync"
	"time"
)

// The sides of a relayed socket, for PipeResult.
const (
	ByCaller = "caller"
	ByVendor = "vendor"
	ByBobr   = "bobr"
)

// ErrFirstNotText is the error of a caller whose first data message is binary while FirstCallerText is set.
var ErrFirstNotText = errors.New("wsproto: the caller's first message must be text")

// ErrCallerBinary is the error of a caller that sends a binary data message while CallerTextOnly is set.
var ErrCallerBinary = errors.New("wsproto: the caller may send only text messages")

// PipeOptions shape one Pipe.
type PipeOptions struct {
	MaxMessage int64 // the most bytes of one message, either way; 0 means 1 MiB
	// OnMessage is called for each whole data message once it went out, under the pipe's lock: data holds a text
	// message's bytes and is nil for a binary one; size is the message's length. Each direction's calls come in
	// the order of its messages; the two directions' calls interleave in no set order.
	OnMessage func(fromCaller, text bool, data []byte, size int64)
	// FirstCallerText, when set, takes the caller's first data message, which must be text, and returns what
	// the vendor gets instead. Its error, or a binary first message (ErrFirstNotText), closes both sides with 1008.
	FirstCallerText func(msg []byte) ([]byte, error)
	// CallerText, when set, checks each whole text message from the caller that FirstCallerText does not take,
	// before the vendor gets any of it: a fragmented one is held until it is whole, then sent as one frame. Its
	// error closes both sides with 1008.
	CallerText func(msg []byte) error
	// CallerBinary, when set, checks each whole binary message from the caller before the vendor gets any of it:
	// a fragmented one is held until it is whole, then sent as one frame. Its error closes both sides with 1008.
	// OnMessage still gets nil data for a binary message.
	CallerBinary func(msg []byte) error
	// CallerTextOnly refuses a binary data message from the caller (ErrCallerBinary) before the vendor gets any
	// of it: both sides close with 1008.
	CallerTextOnly bool
	CloseWait      time.Duration // how long the closing handshake may take; 0 means 5 s
	WriteIdle      time.Duration // each Conn's WriteIdle; 0 keeps the Conns' own (30 s when they are 0)
}

// PipeResult is how a relayed socket ended.
type PipeResult struct {
	ClosedBy string // ByCaller, ByVendor or ByBobr
	Code     int    // the close code that ended it; 1006 when a connection dropped with no close frame
	Reason   string
	Fault    string // with ByBobr: the side that broke a rule; "" when the context ended or a caller message was refused
	Err      error  // with ByBobr: the rule broken, FirstCallerText's, CallerText's or CallerBinary's error, ErrCallerBinary, or the context's
}

type pipe struct {
	o              PipeOptions
	caller, vendor *Conn
	mu             sync.Mutex // OnMessage calls and the result
	res            PipeResult
	ended          bool
	done           chan struct{} // closed when the result is set
	wg             sync.WaitGroup
}

// Pipe relays caller and vendor until the socket ends, then closes both connections and says how it ended.
// Frames go through as they were read; ctx ending closes both sides with 1001, its reason the cause ctx was
// canceled with (context.Cause) when one was given, else "bobr: the socket's time is up".
func Pipe(ctx context.Context, caller, vendor *Conn, o PipeOptions) PipeResult {
	if o.MaxMessage <= 0 {
		o.MaxMessage = 1 << 20
	}
	if o.CloseWait <= 0 {
		o.CloseWait = 5 * time.Second
	}
	if o.WriteIdle > 0 {
		for _, c := range []*Conn{caller, vendor} {
			c.wmu.Lock()
			c.WriteIdle = o.WriteIdle
			c.wmu.Unlock()
		}
	}
	p := &pipe{o: o, caller: caller, vendor: vendor, done: make(chan struct{})}
	p.wg.Add(2)
	go p.relay(caller, vendor, true)
	go p.relay(vendor, caller, false)
	both := make(chan struct{})
	go func() { p.wg.Wait(); close(both) }()
	// bobr's closes when ctx ends go out on their own goroutines: a side that is not reading must not
	// hold Pipe past CloseWait, after which closing the connections ends the writes.
	var closing sync.WaitGroup
	select {
	case <-ctx.Done():
		reason := "bobr: the socket's time is up"
		if cause := context.Cause(ctx); cause != nil && cause != ctx.Err() {
			reason = cause.Error() // the cause the context was canceled with, such as bobr stopping
		}
		if p.end(PipeResult{ClosedBy: ByBobr, Code: CloseGoingAway, Reason: reason, Err: ctx.Err()}) {
			for _, c := range []*Conn{caller, vendor} {
				closing.Go(func() { p.close(c, CloseGoingAway, reason) })
			}
		}
	case <-p.done:
	case <-both:
	}
	t := time.NewTimer(o.CloseWait)
	select {
	case <-both:
	case <-t.C:
	}
	t.Stop()
	_ = caller.Close()
	_ = vendor.Close()
	<-both
	closing.Wait()
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.res
}

// end sets the result unless one is set, and reports whether it did.
func (p *pipe) end(r PipeResult) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ended {
		return false
	}
	p.res, p.ended = r, true
	close(p.done)
	return true
}

// endedByBobr reports whether bobr ended the socket. bobr then sends each side a close of its own, so a close
// either side sends after that answers bobr's and is not passed on: it could reach the other side ahead of
// bobr's own close, which would then be dropped, and that side would get the wrong code and reason.
func (p *pipe) endedByBobr() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.res.ClosedBy == ByBobr
}

// close sends c a close frame of bobr's own: masked to the vendor, where bobr is the client.
func (p *pipe) close(c *Conn, code int, reason string) {
	_, _ = c.send(CloseFrame(code, reason, c == p.vendor), true)
}

func side(fromCaller bool) (src, dst string) {
	if fromCaller {
		return ByCaller, ByVendor
	}
	return ByVendor, ByCaller
}

// relay copies src's frames to dst until src closes, breaks a rule or drops, or a write to dst fails.
func (p *pipe) relay(src, dst *Conn, fromCaller bool) {
	defer p.wg.Done()
	srcSide, dstSide := side(fromCaller)
	// forward writes b to dst and reports whether it went out (not after bobr closed dst) and whether the
	// relay goes on. A write that fails (dst is gone, or took nothing for WriteIdle) ends the socket as
	// dst's drop: otherwise this direction would stop while the other went on.
	forward := func(b []byte) (sent, ok bool) {
		sent, err := dst.send(b, false)
		if err != nil {
			p.broke(dst, src, dstSide, err)
			return false, false
		}
		return sent, true
	}
	rewrite := fromCaller && p.o.FirstCallerText != nil
	check := fromCaller && p.o.CallerText != nil
	checkBinary := fromCaller && p.o.CallerBinary != nil
	inMessage, text := false, false
	var size int64
	var msg []byte
	for {
		f, err := src.ReadFrame(p.o.MaxMessage)
		if err != nil {
			p.broke(src, dst, srcSide, err)
			return
		}
		switch {
		case f.Opcode == OpClose:
			code, reason := CloseCode(f.Payload)
			if p.end(PipeResult{ClosedBy: srcSide, Code: code, Reason: reason}) || !p.endedByBobr() {
				_, _ = dst.send(f.Raw, true) // dropped when bobr has closed dst already
			}
			return
		case f.Opcode >= OpClose: // ping and pong go end to end
			if _, ok := forward(f.Raw); !ok {
				return
			}
			continue
		case (f.Opcode == OpContinuation) != inMessage:
			p.broke(src, dst, srcSide, ErrProtocol) // a continuation with no message, or a new message inside one
			return
		case fromCaller && p.o.CallerTextOnly && f.Opcode == OpBinary:
			p.refuse(ErrCallerBinary, "bobr: this socket takes only text messages")
			return
		}
		if f.Opcode != OpContinuation {
			text, size, msg = f.Opcode == OpText, 0, nil
		}
		inMessage = !f.Fin
		size += int64(len(f.Payload))
		if size > p.o.MaxMessage {
			p.broke(src, dst, srcSide, ErrTooBig)
			return
		}
		if text && (rewrite || check || p.o.OnMessage != nil) || !text && checkBinary {
			msg = append(msg, f.Payload...)
		}
		out := f.Raw
		switch {
		case rewrite:
			if !text {
				p.refuse(ErrFirstNotText, "bobr: the first message was refused")
				return
			}
			if !f.Fin {
				continue // held until the message is whole
			}
			if msg, err = p.o.FirstCallerText(msg); err != nil {
				p.refuse(err, "bobr: the first message was refused")
				return
			}
			rewrite, size, out = false, int64(len(msg)), Encode(OpText, msg, true)
		case check && text:
			if !f.Fin {
				continue // held until the message is whole
			}
			if err := p.o.CallerText(msg); err != nil {
				p.refuse(err, "bobr: a message was refused")
				return
			}
			if f.Opcode == OpContinuation { // the held fragments go as one frame
				out = Encode(OpText, msg, true)
			}
		case checkBinary && !text:
			if !f.Fin {
				continue // held until the message is whole
			}
			if err := p.o.CallerBinary(msg); err != nil {
				p.refuse(err, "bobr: a message was refused")
				return
			}
			if f.Opcode == OpContinuation { // the held fragments go as one frame
				out = Encode(OpBinary, msg, true)
			}
		}
		sent, ok := forward(out)
		if !ok {
			return
		}
		if f.Fin && sent && p.o.OnMessage != nil { // a message dropped after bobr's close is not counted
			data := msg
			if !text {
				data = nil // held only for CallerBinary
			}
			p.mu.Lock()
			p.o.OnMessage(fromCaller, text, data, size)
			p.mu.Unlock()
		}
	}
}

// broke ends the socket for an error on src: a broken rule (bobr closes src with its code and dst with
// 1001) or a dropped connection, a read or write that failed (dst gets 1011 when the vendor dropped, 1001
// when the caller did).
func (p *pipe) broke(src, dst *Conn, srcSide string, err error) {
	code := 0
	switch {
	case errors.Is(err, ErrProtocol):
		code = CloseProtocolError
	case errors.Is(err, ErrTooBig):
		code = CloseTooBig
	}
	if code != 0 {
		if p.end(PipeResult{ClosedBy: ByBobr, Code: code, Fault: srcSide, Err: err}) {
			p.close(src, code, err.Error())
			p.close(dst, CloseGoingAway, "bobr: the other side broke the protocol")
		}
		return
	}
	if p.end(PipeResult{ClosedBy: srcSide, Code: CloseAbnormal, Err: err}) {
		if srcSide == ByVendor {
			p.close(dst, CloseInternal, "bobr: the vendor's connection dropped")
		} else {
			p.close(dst, CloseGoingAway, "bobr: the caller's connection dropped")
		}
	}
}

// refuse ends the socket because a message of the caller's was refused: both sides get 1008 with reason.
func (p *pipe) refuse(err error, reason string) {
	if p.end(PipeResult{ClosedBy: ByBobr, Code: ClosePolicy, Reason: reason, Err: err}) {
		p.close(p.caller, ClosePolicy, reason)
		p.close(p.vendor, ClosePolicy, reason)
	}
}
