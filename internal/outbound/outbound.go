// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package outbound builds the HTTP client for every request bobr makes to an
// address that came from the registry: a vendor's base URL, a change webhook.
package outbound

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

// metadataV6 is the cloud metadata service's IPv6 address.
var metadataV6 = netip.MustParseAddr("fd00:ec2::254")

// NewClient returns the client. It never follows a redirect: the caller gets
// the 3xx answer itself, so a vendor cannot send bobr's key somewhere else.
// Every connection it opens is checked against Allowed at dial time, after
// DNS, so a name that resolves to a refused address is refused too. It has no
// overall timeout: each request's context holds its deadline.
func NewClient(denyPrivate bool) *http.Client {
	d := &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return fmt.Errorf("outbound: %q is not an address", address)
			}
			if !Allowed(ap.Addr(), denyPrivate) {
				return fmt.Errorf("outbound: %s is not an address bobr may call", ap.Addr())
			}
			return nil
		},
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = d.DialContext
	t.MaxIdleConnsPerHost = 64
	return &http.Client{
		Transport:     t,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Allowed reports whether bobr may open a connection to ip. Link-local
// addresses (169.254.0.0/16, fe80::/10), fd00:ec2::254 and the unspecified
// address are never allowed: they reach the machine's own cloud metadata.
// Loopback and private ranges are allowed unless denyPrivate is set.
func Allowed(ip netip.Addr, denyPrivate bool) bool {
	ip = ip.Unmap()
	switch {
	case !ip.IsValid(), ip.IsUnspecified(), ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast(), ip == metadataV6:
		return false
	case denyPrivate && (ip.IsLoopback() || ip.IsPrivate()):
		return false
	}
	return true
}
