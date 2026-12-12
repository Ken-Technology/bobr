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

// localhostIPv4 dials ::1 only when the machine has no IPv4 loopback: the dial to 127.0.0.1 failed as one with
// no IPv4 loopback does, and no interface address holds 127.0.0.1. Such an error with an IPv4 loopback present,
// as "address not available" is on Linux when the ephemeral ports ran out, a refused connection, any other error,
// or an interface list that cannot be read ends the dial there: the key never goes to whatever holds [::1]:port.
func TestLocalhostIPv4FallsBackOnlyWithoutIPv4Loopback(t *testing.T) {
	withLoopback4 := func() ([]net.Addr, error) {
		return []net.Addr{
			&net.IPNet{IP: net.IPv4(127, 0, 0, 1), Mask: net.CIDRMask(8, 32)},
			&net.IPNet{IP: net.IPv6loopback, Mask: net.CIDRMask(128, 128)},
		}, nil
	}
	withoutLoopback4 := func() ([]net.Addr, error) {
		return []net.Addr{
			&net.IPNet{IP: net.IPv6loopback, Mask: net.CIDRMask(128, 128)},
			&net.IPNet{IP: net.IPv4(192, 0, 2, 10), Mask: net.CIDRMask(24, 32)},
		}, nil
	}
	unreadable := func() ([]net.Addr, error) { return nil, errors.New("route ip+net: netlinkrib: permission denied") }
	both := []string{"127.0.0.1:8080", "[::1]:8080"}
	only4 := []string{"127.0.0.1:8080"}
	for _, c := range []struct {
		name  string
		errno syscall.Errno
		addrs func() ([]net.Addr, error)
		want  []string
	}{
		{"no ipv4 loopback", syscall.ENETUNREACH, withoutLoopback4, both},
		{"no ipv4 loopback", syscall.EADDRNOTAVAIL, withoutLoopback4, both},
		{"no ipv4 loopback", syscall.EAFNOSUPPORT, withoutLoopback4, both},
		{"no ipv4 loopback", syscall.ECONNREFUSED, withoutLoopback4, only4},
		{"no ipv4 loopback", syscall.ETIMEDOUT, withoutLoopback4, only4},
		{"ipv4 loopback present", syscall.ENETUNREACH, withLoopback4, only4},
		{"ipv4 loopback present", syscall.EADDRNOTAVAIL, withLoopback4, only4}, // ephemeral ports ran out
		{"ipv4 loopback present", syscall.EAFNOSUPPORT, withLoopback4, only4},
		{"ipv4 loopback present", syscall.ECONNREFUSED, withLoopback4, only4},
		{"interfaces unreadable", syscall.EADDRNOTAVAIL, unreadable, only4},
	} {
		var got []string
		dial := localhostIPv4(func(_ context.Context, network, addr string) (net.Conn, error) {
			got = append(got, addr)
			return nil, &net.OpError{Op: "dial", Net: network, Err: os.NewSyscallError("connect", c.errno)}
		}, c.addrs)
		_, err := dial(context.Background(), "tcp", "localhost:8080")
		if !errors.Is(err, c.errno) || !slices.Equal(got, c.want) {
			t.Errorf("%s, %v on 127.0.0.1: dialed %q, error %v; want %q", c.name, c.errno, got, err, c.want)
		}
	}
}
