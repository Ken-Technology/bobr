// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

// The CLI looks for bobr on 127.0.0.1, not localhost, when neither BOBR_URL nor a config file names a server,
// and bobr help says so.
func TestDefaultURLIsIPv4Loopback(t *testing.T) {
	if defaultURL != "http://127.0.0.1:8080" {
		t.Fatalf("defaultURL is %q, want http://127.0.0.1:8080", defaultURL)
	}
	for _, home := range []string{"", t.TempDir()} { // no HOME, and a HOME with no config file
		c, err := connection(func(k string) string { return map[string]string{"HOME": home}[k] })
		if err != nil || c.url != "http://127.0.0.1:8080" {
			t.Errorf("HOME %q: connection = %+v, %v; want http://127.0.0.1:8080", home, c, err)
		}
	}
	stdout, _, code := upCLI(t, map[string]string{}, "help")
	if code != ExitOK || !strings.Contains(stdout, "BOBR_URL (default http://127.0.0.1:8080)") {
		t.Fatalf("bobr help: exit %d, does not name the default http://127.0.0.1:8080:\n%s", code, stdout)
	}
}

// localhostIPv4 dials 127.0.0.1 for the host localhost, in any case, at the same port and on the same network,
// and leaves every other address alone.
func TestLocalhostIPv4Dial(t *testing.T) {
	var got []string
	dial := localhostIPv4(func(_ context.Context, network, addr string) (net.Conn, error) {
		got = append(got, network+" "+addr)
		return nil, errors.New("not dialed")
	}, net.InterfaceAddrs)
	for addr, want := range map[string]string{
		"localhost:8080":   "tcp 127.0.0.1:8080",
		"LOCALHOST:443":    "tcp 127.0.0.1:443",
		"LocalHost:9":      "tcp 127.0.0.1:9",
		"127.0.0.1:8080":   "tcp 127.0.0.1:8080",
		"[::1]:8080":       "tcp [::1]:8080",
		"localhost.:8080":  "tcp localhost.:8080", // only localhost itself
		"localhostx:8080":  "tcp localhostx:8080",
		"a.localhost:8080": "tcp a.localhost:8080",
		"bobr.test:443":    "tcp bobr.test:443",
		"no-port":          "tcp no-port",
	} {
		got = nil
		if _, err := dial(context.Background(), "tcp", addr); err == nil || len(got) != 1 || got[0] != want {
			t.Errorf("dial %s: dialed %q, %v; want once %q", addr, got, err, want)
		}
	}
}

// A request to localhost:PORT goes to 127.0.0.1:PORT though another process holds [::1]:PORT, and the server
// sees the Host header the URL names, localhost:PORT. Over https the TLS server name is localhost too.
func TestTransportLocalhostKeepsHostAndServerName(t *testing.T) {
	needLoopback6(t)
	var mu sync.Mutex
	var hosts []string
	bobr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hosts = append(hosts, r.Host+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer bobr.Close()
	port := strconv.Itoa(bobr.Listener.Addr().(*net.TCPAddr).Port)
	other := holdIPv6Loopback(t, port)

	status, body, err := send(context.Background(), conn{url: "http://localhost:" + port, key: "bobr_k"},
		catalog.Request{Method: "GET", Path: "/admin/v1/me"})
	if err != nil || status != http.StatusOK || string(body) != `{"ok":true}` {
		t.Fatalf("GET http://localhost:%s/admin/v1/me: %d %s %v", port, status, body, err)
	}
	mu.Lock()
	if want := "localhost:" + port + " Bearer bobr_k"; len(hosts) != 1 || hosts[0] != want {
		t.Errorf("bobr received %q, want one request with Host and key %q", hosts, want)
	}
	mu.Unlock()

	// https: the handshake reaches 127.0.0.1 and names localhost. The test certificate does not cover
	// localhost and no root trusts it, so the request fails after the hello.
	var names []string
	tlsBobr := httptest.NewUnstartedServer(http.NotFoundHandler())
	tlsBobr.Config.ErrorLog = log.New(io.Discard, "", 0) // the failed handshake
	tlsBobr.TLS = &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
		mu.Lock()
		names = append(names, h.ServerName)
		mu.Unlock()
		return nil, nil
	}}
	tlsBobr.StartTLS()
	defer tlsBobr.Close()
	tlsPort := strconv.Itoa(tlsBobr.Listener.Addr().(*net.TCPAddr).Port)
	tlsOther := holdIPv6Loopback(t, tlsPort)
	_, _, err = send(context.Background(), conn{url: "https://localhost:" + tlsPort, key: "bobr_k"},
		catalog.Request{Method: "GET", Path: "/admin/v1/me"})
	mu.Lock()
	if len(names) != 1 || names[0] != "localhost" {
		t.Errorf("TLS server names %q (request error %v), want one hello for localhost", names, err)
	}
	mu.Unlock()

	for _, o := range []*otherProcess{other, tlsOther} {
		if got := o.received(); len(got) != 0 {
			t.Errorf("the other process on [::1]:%s received %q", o.port, got)
		}
	}
}

// Every way the CLI reaches bobr goes over the transport that dials 127.0.0.1 for localhost.
func TestCLIClientsUseTransport(t *testing.T) {
	if client.Transport != transport {
		t.Error("the catalog commands' client does not use transport")
	}
	if hc := evalClientOptions(Env{}, conn{url: "http://localhost:1"}).HTTP; hc == nil || hc.Transport != transport {
		t.Error("bobr eval run's client runs do not use transport")
	}
}

// otherProcess is a process that holds [::1]:port and records the connections it accepts.
type otherProcess struct {
	port string
	mu   sync.Mutex
	got  []string
}

func (o *otherProcess) received() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.got...)
}

// holdIPv6Loopback listens on [::1]:port for the rest of the test and records every connection it accepts.
func holdIPv6Loopback(t *testing.T, port string) *otherProcess {
	t.Helper()
	ln, err := net.Listen("tcp", "[::1]:"+port)
	if err != nil {
		t.Fatalf("hold [::1]:%s: %v", port, err)
	}
	o := &otherProcess{port: port}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			o.mu.Lock()
			o.got = append(o.got, c.RemoteAddr().String())
			o.mu.Unlock()
			_ = c.Close()
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return o
}
