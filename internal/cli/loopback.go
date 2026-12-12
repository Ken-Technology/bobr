// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"net"
	"net/http"
	"strings"
)

// transport carries every request the CLI sends to bobr: the catalog commands, the local commands, bobr mcp's
// tool calls and the client runs of bobr eval run. It dials 127.0.0.1 for the host localhost (localhostIPv4).
var transport http.RoundTripper = newTransport()

// newTransport is http.DefaultTransport's settings with localhostIPv4 around its dialer.
func newTransport() *http.Transport {
	t := &http.Transport{Proxy: http.ProxyFromEnvironment}
	if dt, ok := http.DefaultTransport.(*http.Transport); ok {
		t = dt.Clone()
	}
	dial := t.DialContext
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	t.DialContext = localhostIPv4(dial, net.InterfaceAddrs)
	return t
}

// dialFunc is the signature of http.Transport's DialContext.
type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// localhostIPv4 wraps dial so that an address whose host is localhost, in any case, is dialed on 127.0.0.1 at
// the same port. localhost resolves to ::1 first on many machines, and any process, of any user, can listen on
// [::1]:port while bobr serves 127.0.0.1:port alone, as the compose stack does: that process would get the
// request and the key in its Authorization header. Only the address dialed changes: the Host header and the
// TLS server name stay localhost.
//
// A machine with no IPv4 loopback dials ::1 instead: the dial to 127.0.0.1 failed as one with no IPv4 loopback
// does (noLoopback4), and addrs, the machine's interface addresses, holds none for 127.0.0.1. The error alone is
// never enough: on Linux "address not available" also means the ephemeral ports ran out, which another local
// user can cause by holding connections to 127.0.0.1:port. A refused connection, or addrs failing, never falls
// back either.
func localhostIPv4(dial dialFunc, addrs func() ([]net.Addr, error)) dialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil || !strings.EqualFold(host, "localhost") {
			return dial(ctx, network, addr)
		}
		c, err := dial(ctx, network, net.JoinHostPort("127.0.0.1", port))
		if err != nil && noLoopback4(err) && !hasLoopback4(addrs) {
			return dial(ctx, network, net.JoinHostPort("::1", port))
		}
		return c, err
	}
}

// hasLoopback4 reports whether one of the addresses addrs lists holds 127.0.0.1. When addrs fails, it reports
// true: without the list, bobr cannot tell, and the dial stays on 127.0.0.1.
func hasLoopback4(addrs func() ([]net.Addr, error)) bool {
	as, err := addrs()
	if err != nil {
		return true
	}
	lo := net.IPv4(127, 0, 0, 1)
	for _, a := range as {
		switch a := a.(type) {
		case *net.IPNet:
			if a.Contains(lo) {
				return true
			}
		case *net.IPAddr:
			if a.IP.Equal(lo) {
				return true
			}
		}
	}
	return false
}
