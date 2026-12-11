// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package outbound builds the HTTP client for every request bobr makes to an
// address that came from the registry: a vendor's base URL, a change webhook.
package outbound

import (
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

var (
	metadataV6     = netip.MustParseAddr("fd00:ec2::254")   // the cloud metadata service's IPv6 address
	metadataAliyun = netip.MustParseAddr("100.100.100.200") // Alibaba Cloud's metadata service
	sharedSpace    = netip.MustParsePrefix("100.64.0.0/10") // carrier-grade NAT, and the addresses of Tailscale and other overlay networks
)

// NewClient returns the client. It never follows a redirect: the caller gets
// the 3xx answer itself, so a vendor cannot send bobr's key somewhere else.
// It never uses a proxy from the environment (HTTP_PROXY, HTTPS_PROXY): a
// proxy would fetch whatever address the URL names, past the check below.
// Every connection it opens is checked against Allowed at dial time, after
// DNS, so a name that resolves to a refused address is refused too, and the
// refusal is logged at Warn on the default logger. It has no overall timeout:
// each request's context holds its deadline.
func NewClient(denyPrivate bool) *http.Client {
	d := NewDialer(denyPrivate)
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.DialContext = d.DialContext
	t.MaxIdleConnsPerHost = 64
	return &http.Client{
		Transport:     t,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// NewDialer returns the dialer NewClient uses: a 30-second connect timeout, TCP keep-alive, and the Allowed
// check at dial time, after DNS. The realtime relay dials vendor sockets with it.
func NewDialer(denyPrivate bool) *net.Dialer {
	return &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return fmt.Errorf("outbound: %q is not an address", address)
			}
			if !Allowed(ap.Addr(), denyPrivate) {
				slog.Warn("outbound: refused to connect to an address bobr may not call", "address", ap.Addr().String())
				return fmt.Errorf("outbound: %s is not an address bobr may call", ap.Addr())
			}
			return nil
		},
	}
}

// Allowed reports whether bobr may open a connection to ip. Link-local
// addresses (169.254.0.0/16, fe80::/10), fd00:ec2::254, 100.100.100.200 and
// the unspecified address are never allowed: they reach the machine's own
// cloud metadata. Loopback, private ranges and 100.64.0.0/10 are allowed
// unless denyPrivate is set.
func Allowed(ip netip.Addr, denyPrivate bool) bool {
	ip = ip.Unmap()
	switch {
	case !ip.IsValid(), ip.IsUnspecified(), ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast(), ip == metadataV6, ip == metadataAliyun:
		return false
	case denyPrivate && (ip.IsLoopback() || ip.IsPrivate() || sharedSpace.Contains(ip)):
		return false
	}
	return true
}
