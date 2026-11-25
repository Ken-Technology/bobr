// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"net"
	"net/url"
	"strings"
)

// The loop guard: a span of a call that went through bobr's gateway is skipped, because the gateway already
// wrote that call's rows. An app that traces its vendor client pointed at bobr would count each call twice.

// fromGateway reports whether a span is one bobr's gateway already recorded: it carries bobr.call_id,
// or its server.address (without a port, lowercased) is the host of the public URL or one of hosts.
func (in *Ingester) fromGateway(s *Span, hosts []string) bool {
	if _, ok := s.Attrs[attrBobrCallID]; ok {
		return true
	}
	addr := hostOf(s.Attrs[attrServerAddress])
	if addr == "" {
		return false
	}
	if addr == in.publicHost {
		return true
	}
	for _, h := range hosts {
		if hostOf(h) == addr {
			return true
		}
	}
	return false
}

// publicHost is the host of a public URL, as hostOf writes it; "" when the URL has none.
func publicHost(publicURL string) string {
	u, err := url.Parse(strings.TrimSpace(publicURL))
	if err != nil {
		return ""
	}
	return hostOf(u.Host)
}

// hostOf is a host without its port or IPv6 brackets, lowercased and without a trailing dot.
func hostOf(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.TrimSuffix(strings.Trim(h, "[]"), ".")
}
