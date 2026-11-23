// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package outbound_test

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/outbound"
)

func TestAllowed(t *testing.T) {
	for _, c := range []struct {
		ip            string
		allow, strict bool // allowed by default, and with private addresses denied
	}{
		{"8.8.8.8", true, true},
		{"2001:4860:4860::8888", true, true},
		{"127.0.0.1", true, false},
		{"::1", true, false},
		{"10.1.2.3", true, false},
		{"172.16.0.9", true, false},
		{"192.168.1.1", true, false},
		{"fd12:3456::1", true, false},
		{"::ffff:10.0.0.1", true, false},
		{"169.254.169.254", false, false},
		{"::ffff:169.254.169.254", false, false},
		{"fe80::1", false, false},
		{"fd00:ec2::254", false, false},
		{"0.0.0.0", false, false},
		{"::", false, false},
	} {
		ip := netip.MustParseAddr(c.ip)
		if got := outbound.Allowed(ip, false); got != c.allow {
			t.Errorf("Allowed(%s, false) = %v, want %v", c.ip, got, c.allow)
		}
		if got := outbound.Allowed(ip, true); got != c.strict {
			t.Errorf("Allowed(%s, true) = %v, want %v", c.ip, got, c.strict)
		}
	}
	if outbound.Allowed(netip.Addr{}, false) {
		t.Error("the zero address is allowed")
	}
}

// A vendor that answers with a redirect gets no second request: bobr's key never follows it.
func TestClientDoesNotFollowRedirects(t *testing.T) {
	var elsewhere int
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere++ }))
	defer target.Close()
	vendor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/steal", http.StatusTemporaryRedirect)
	}))
	defer vendor.Close()

	req, _ := http.NewRequest(http.MethodPost, vendor.URL, strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer sk-secret")
	resp, err := outbound.NewClient(false).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTemporaryRedirect || elsewhere != 0 {
		t.Fatalf("status %d, %d requests reached the redirect target", resp.StatusCode, elsewhere)
	}
}

// The address is checked when the connection opens, so a loopback vendor works by default and is refused under deny.
func TestClientRefusesAtDialTime(t *testing.T) {
	vendor := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer vendor.Close()
	resp, err := outbound.NewClient(false).Get(vendor.URL)
	if err != nil {
		t.Fatalf("loopback with private addresses allowed: %v", err)
	}
	resp.Body.Close()
	if _, err := outbound.NewClient(true).Get(vendor.URL); err == nil || !strings.Contains(err.Error(), "may call") {
		t.Fatalf("loopback with private addresses denied: %v", err)
	}
	// A name is checked after it resolves: localhost is loopback.
	if _, err := outbound.NewClient(true).Get(strings.Replace(vendor.URL, "127.0.0.1", "localhost", 1)); err == nil {
		t.Fatal("localhost was reached with private addresses denied")
	}
	if _, err := outbound.NewClient(false).Get("http://169.254.169.254/latest/meta-data/"); err == nil || !strings.Contains(err.Error(), "may call") {
		t.Fatalf("the metadata address: %v", err)
	}
}
