// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
)

// ServeStdio reads one JSON-RPC message per line from r and writes each answer as one line to w, one
// message at a time. It returns nil when r ends, ctx's error when ctx is done, or a read or write error.
// A line has no length limit, and a blank line is skipped. Lines are read on a goroutine so that ctx ends
// the serving even while r blocks; that goroutine stays in its read of r until r returns.
func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer, do Doer) error {
	type read struct {
		line []byte
		err  error
	}
	lines := make(chan read)
	done := make(chan struct{})
	defer close(done)
	go func() {
		in := bufio.NewReader(r)
		for {
			line, err := in.ReadBytes('\n')
			select {
			case lines <- read{line, err}:
			case <-done:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var next read
		select {
		case <-ctx.Done():
			return ctx.Err()
		case next = <-lines:
		}
		if len(bytes.TrimSpace(next.line)) > 0 {
			if reply := s.Handle(ctx, do, next.line, nil); reply.Body != nil {
				if _, err := w.Write(append(reply.Body, '\n')); err != nil {
					return err
				}
			}
		}
		if errors.Is(next.err, io.EOF) {
			return nil
		}
		if next.err != nil {
			return next.err
		}
	}
}
