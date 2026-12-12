// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package cli

import (
	"context"
	"errors"
	"net"
	"os"
	"slices"
	"syscall"
	"testing"
)

// localhostIPv4 dials ::1 only when the machine has no IPv4 loopback. A refused connection on 127.0.0.1, or
// any other error, ends the dial there: the key never goes to whatever holds [::1]:port.
func TestLocalhostIPv4FallsBackOnlyWithoutIPv4Loopback(t *testing.T) {
	for _, c := range []struct {
		errno syscall.Errno
		want  []string
	}{
		{syscall.ENETUNREACH, []string{"127.0.0.1:8080", "[::1]:8080"}},
		{syscall.EADDRNOTAVAIL, []string{"127.0.0.1:8080", "[::1]:8080"}},
		{syscall.EAFNOSUPPORT, []string{"127.0.0.1:8080", "[::1]:8080"}},
		{syscall.ECONNREFUSED, []string{"127.0.0.1:8080"}},
		{syscall.ETIMEDOUT, []string{"127.0.0.1:8080"}},
	} {
		var got []string
		dial := localhostIPv4(func(_ context.Context, network, addr string) (net.Conn, error) {
			got = append(got, addr)
			return nil, &net.OpError{Op: "dial", Net: network, Err: os.NewSyscallError("connect", c.errno)}
		})
		_, err := dial(context.Background(), "tcp", "localhost:8080")
		if !errors.Is(err, c.errno) || !slices.Equal(got, c.want) {
			t.Errorf("%v on 127.0.0.1: dialed %q, error %v; want %q", c.errno, got, err, c.want)
		}
	}
}
