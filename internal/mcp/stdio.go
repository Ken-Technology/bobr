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
// A line has no length limit, and a blank line is skipped.
func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer, do Doer) error {
	in := bufio.NewReader(r)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, readErr := in.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			if reply := s.Handle(ctx, do, line, nil); reply.Body != nil {
				if _, err := w.Write(append(reply.Body, '\n')); err != nil {
					return err
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}
