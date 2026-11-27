// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/changehook"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/outbound"
)

// fakeStore answers the settings objects, secrets and projects a test sets; every other core.Store method panics.
type fakeStore struct {
	core.Store
	mu       sync.Mutex
	settings map[string]core.SettingsSpec // project: its settings object; absent means none
	secrets  map[string]string            // project + "/" + name: the value, which fakeBox opens as is
	projects []string
}

func newFakeStore() *fakeStore {
	return &fakeStore{settings: map[string]core.SettingsSpec{}, secrets: map[string]string{}}
}

func (s *fakeStore) GetObject(_ context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	spec, ok := s.settings[project]
	if kind != core.KindSettings || name != "project" || !ok {
		return nil, core.Errorf(core.ErrNotFound, "%s/%s does not exist", kind, name)
	}
	b, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	return &core.Object{Project: project, Kind: kind, Name: name, Spec: b}, nil
}

func (s *fakeStore) GetSecret(_ context.Context, project, name string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.secrets[project+"/"+name]
	if !ok {
		return nil, core.Errorf(core.ErrNotFound, "secret %s does not exist", name)
	}
	return []byte(v), nil
}

func (s *fakeStore) ListProjects(context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.projects...), nil
}

// channels sets the channels of project's settings, with healthChannel.
func (s *fakeStore) channels(project, healthChannel string, channels map[string]core.ChannelSpec) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings[project] = core.SettingsSpec{Observability: &core.ObservabilitySettings{Channels: channels, HealthChannel: healthChannel}}
}

func (s *fakeStore) secret(project, name, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.secrets[project+"/"+name] = value
}

// fakeBox opens a sealed value as itself.
type fakeBox struct{}

func (fakeBox) Seal(plain, _ []byte) ([]byte, error)  { return plain, nil }
func (fakeBox) Open(sealed, _ []byte) ([]byte, error) { return sealed, nil }

// received is one request a receiver got.
type received struct {
	Path   string
	Header http.Header
	Body   []byte
}

// receiver is a local HTTP server that answers each request with the next status of its list (the last one
// once the list runs out) and keeps what it got.
type receiver struct {
	*httptest.Server
	mu       sync.Mutex
	statuses []int
	got      []received
}

func newReceiver(t *testing.T, statuses ...int) *receiver {
	t.Helper()
	r := &receiver{statuses: statuses}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		status := http.StatusOK
		if n := len(r.got); n < len(r.statuses) {
			status = r.statuses[n]
		} else if len(r.statuses) > 0 {
			status = r.statuses[len(r.statuses)-1]
		}
		r.got = append(r.got, received{Path: req.URL.Path, Header: req.Header.Clone(), Body: body})
		r.mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *receiver) requests() []received {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]received(nil), r.got...)
}

// newTestNotifier is a Notifier on st whose sleep records each wait and returns at once.
func newTestNotifier(st core.Store) (*Notifier, *[]time.Duration) {
	c := New(st, fakeBox{}, outbound.NewClient(false), slog.New(slog.DiscardHandler))
	var waited []time.Duration
	c.sleep = func(ctx context.Context, d time.Duration) error {
		waited = append(waited, d)
		return ctx.Err()
	}
	return c, &waited
}

var testNote = core.Notification{Kind: "alert", Title: "Error rate high", Text: "error_rate is 0.6, over 0.5",
	Severity: "warning", At: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC), Link: "/#/observability/alerts/a1",
	Data: json.RawMessage(`{"state":"firing","alert":"a1"}`)}

// A webhook gets the whole notification as JSON, signed with the HMAC-SHA256 of exactly the bytes sent.
func TestWebhookSigned(t *testing.T) {
	recv := newReceiver(t)
	st := newFakeStore()
	st.channels("demo", "", map[string]core.ChannelSpec{"hook": {Type: core.ChannelWebhook, URL: recv.URL + "/hook/alerts", SecretRef: "hook-secret"}})
	st.secret("demo", "hook-secret", "hook-key")
	c, _ := newTestNotifier(st)

	status, err := c.Send(context.Background(), "demo", "hook", testNote)
	if err != nil || status != http.StatusOK {
		t.Fatalf("Send: %d %v", status, err)
	}
	got := recv.requests()
	if len(got) != 1 {
		t.Fatalf("the receiver got %d requests, want 1", len(got))
	}
	r := got[0]
	if r.Path != "/hook/alerts" || r.Header.Get("Content-Type") != "application/json" {
		t.Errorf("path %q, content type %q", r.Path, r.Header.Get("Content-Type"))
	}
	if want := changehook.Sign([]byte("hook-key"), r.Body); r.Header.Get(core.HeaderSignature) != want {
		t.Errorf("signature %q, want %q", r.Header.Get(core.HeaderSignature), want)
	}
	var n core.Notification
	if err := json.Unmarshal(r.Body, &n); err != nil {
		t.Fatalf("body %s: %v", r.Body, err)
	}
	if n.Kind != "alert" || n.Title != testNote.Title || n.Text != testNote.Text || n.Severity != "warning" ||
		!n.At.Equal(testNote.At) || n.Link != testNote.Link || string(n.Data) != string(testNote.Data) {
		t.Errorf("body %s", r.Body)
	}
}

// A webhook with only url_ref posts to the URL its secret holds, unsigned when it names no secret.
func TestWebhookURLFromSecret(t *testing.T) {
	recv := newReceiver(t)
	st := newFakeStore()
	st.channels("demo", "", map[string]core.ChannelSpec{"hook": {Type: core.ChannelWebhook, URLRef: "hook-url"}})
	st.secret("demo", "hook-url", recv.URL+"/from-secret\n")
	c, _ := newTestNotifier(st)

	if status, err := c.Send(context.Background(), "demo", "hook", testNote); err != nil || status != http.StatusOK {
		t.Fatalf("Send: %d %v", status, err)
	}
	got := recv.requests()
	if len(got) != 1 || got[0].Path != "/from-secret" || got[0].Header.Get(core.HeaderSignature) != "" {
		t.Fatalf("requests %+v", got)
	}
}

// A Slack channel posts {"text": "*<title>*\n<text>"} to the URL in its url_ref secret, unsigned.
func TestSlack(t *testing.T) {
	recv := newReceiver(t)
	st := newFakeStore()
	st.channels("demo", "", map[string]core.ChannelSpec{"team": {Type: core.ChannelSlack, URLRef: "slack-url"}})
	st.secret("demo", "slack-url", recv.URL+"/services/T000/B000/xyz")
	c, _ := newTestNotifier(st)

	if err := c.Notify(context.Background(), "demo", "team", testNote); err != nil {
		t.Fatal(err)
	}
	got := recv.requests()
	if len(got) != 1 {
		t.Fatalf("the receiver got %d requests, want 1", len(got))
	}
	var body map[string]any
	if err := json.Unmarshal(got[0].Body, &body); err != nil {
		t.Fatal(err)
	}
	if len(body) != 1 || body["text"] != "*Error rate high*\nerror_rate is 0.6, over 0.5" {
		t.Errorf("body %s", got[0].Body)
	}
	if got[0].Path != "/services/T000/B000/xyz" || got[0].Header.Get(core.HeaderSignature) != "" ||
		got[0].Header.Get("Content-Type") != "application/json" {
		t.Errorf("path %q, headers %v", got[0].Path, got[0].Header)
	}
}

// An unknown channel, a project with no settings object and a disabled channel each answer an error wrapping
// core.ErrNotFound that names the channel, and send nothing.
func TestChannelMissingOrDisabled(t *testing.T) {
	recv := newReceiver(t)
	st := newFakeStore()
	st.channels("demo", "", map[string]core.ChannelSpec{
		"hook": {Type: core.ChannelWebhook, URL: recv.URL},
		"off":  {Type: core.ChannelWebhook, URL: recv.URL, Disabled: true},
	})
	st.settings["bare"] = core.SettingsSpec{}
	c, _ := newTestNotifier(st)

	for _, tc := range []struct{ project, channel, want string }{
		{"demo", "nope", "channel nope does not exist in the settings of project demo"},
		{"empty", "hook", "channel hook does not exist in the settings of project empty"},
		{"bare", "hook", "channel hook does not exist in the settings of project bare"},
		{"demo", "off", "channel off is disabled"},
	} {
		_, err := c.Send(context.Background(), tc.project, tc.channel, testNote)
		if !errors.Is(err, core.ErrNotFound) || err.Error() != tc.want {
			t.Errorf("%s/%s: %v, want %q wrapping ErrNotFound", tc.project, tc.channel, err, tc.want)
		}
	}
	if n := len(recv.requests()); n != 0 {
		t.Errorf("the receiver got %d requests, want 0", n)
	}
	if m := c.Metrics(); len(m) != 0 {
		t.Errorf("a missing or disabled channel counted: %+v", m)
	}
}

// A 5xx is tried again after 1 and then 4 seconds; a 4xx other than 429 stops at once; a network error is
// tried three times.
func TestRetries(t *testing.T) {
	ctx := context.Background()
	setup := func(url string) (*Notifier, *[]time.Duration) {
		st := newFakeStore()
		st.channels("demo", "", map[string]core.ChannelSpec{"hook": {Type: core.ChannelWebhook, URL: url}})
		return newTestNotifier(st)
	}

	recv := newReceiver(t, 503, 503, 200)
	c, waited := setup(recv.URL)
	if status, err := c.Send(ctx, "demo", "hook", testNote); err != nil || status != 200 {
		t.Fatalf("503, 503, 200: %d %v", status, err)
	}
	if n := len(recv.requests()); n != 3 || len(*waited) != 2 || (*waited)[0] != time.Second || (*waited)[1] != 4*time.Second {
		t.Fatalf("503, 503, 200: %d requests, waits %v; want 3 and [1s 4s]", n, *waited)
	}

	recv = newReceiver(t, 503)
	c, _ = setup(recv.URL)
	if _, err := c.Send(ctx, "demo", "hook", testNote); err == nil || err.Error() != "channel hook: answered HTTP 503 after 3 tries" {
		t.Fatalf("503 three times: %v", err)
	}
	if n := len(recv.requests()); n != 3 {
		t.Fatalf("503 three times: %d requests, want 3", n)
	}

	recv = newReceiver(t, 429, 200)
	c, _ = setup(recv.URL)
	if _, err := c.Send(ctx, "demo", "hook", testNote); err != nil || len(recv.requests()) != 2 {
		t.Fatalf("429, 200: %v, %d requests", err, len(recv.requests()))
	}

	recv = newReceiver(t, 400)
	c, waited = setup(recv.URL)
	status, err := c.Send(ctx, "demo", "hook", testNote)
	if err == nil || errors.Is(err, core.ErrNotFound) || err.Error() != "channel hook: answered HTTP 400" || status != 400 {
		t.Fatalf("400: %d %v", status, err)
	}
	if n := len(recv.requests()); n != 1 || len(*waited) != 0 {
		t.Fatalf("400: %d requests, waits %v; want 1 and none", n, *waited)
	}

	closed := newReceiver(t)
	closed.Close()
	c, waited = setup(closed.URL)
	_, err = c.Send(ctx, "demo", "hook", testNote)
	if err == nil || err.Error() != "channel hook: connection refused after 3 tries" || len(*waited) != 2 {
		t.Fatalf("closed receiver: %v, waits %v", err, *waited)
	}

	// A context that ends during a wait stops the tries.
	recv = newReceiver(t, 503)
	c, _ = setup(recv.URL)
	cctx, cancel := context.WithCancel(ctx)
	c.sleep = func(context.Context, time.Duration) error { cancel(); return context.Canceled }
	if _, err := c.Send(cctx, "demo", "hook", testNote); err == nil || err.Error() != "channel hook: answered HTTP 503 after 1 try" {
		t.Fatalf("canceled during the wait: %v", err)
	}
	if n := len(recv.requests()); n != 1 {
		t.Fatalf("canceled during the wait: %d requests, want 1", n)
	}
}

// core.NotifyTimeout, the bound a caller allows one Notify, holds every try and the waits between them.
func TestNotifyTimeoutCoversTries(t *testing.T) {
	if all := tries*tryTimeout + waits[0] + waits[1]; all >= core.NotifyTimeout {
		t.Fatalf("three tries and their waits take up to %v, not under core.NotifyTimeout %v", all, core.NotifyTimeout)
	}
}

// Each try has its own 10-second timeout.
func TestTryTimeout(t *testing.T) {
	if tryTimeout != 10*time.Second || tries != 3 || waits != [2]time.Duration{time.Second, 4 * time.Second} {
		t.Fatalf("limits: timeout %v, tries %d, waits %v", tryTimeout, tries, waits)
	}
	c, _ := newTestNotifier(newFakeStore())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var deadline time.Time
	c.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		deadline, _ = r.Context().Deadline()
		return nil, context.DeadlineExceeded
	})}
	start := time.Now()
	if _, err := c.try(ctx, post{target: "http://127.0.0.1:1/x", header: http.Header{}}); err == nil {
		t.Fatal("try: no error")
	}
	if d := deadline.Sub(start); d < 9*time.Second || d > 11*time.Second {
		t.Fatalf("a try's deadline is %v away, want 10s", d)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// No error shows a channel's URL or the token in it.
func TestErrorsHideURL(t *testing.T) {
	const secretURL = "http://127.0.0.1:1/services/T000/B000/secret-token" // nothing listens on port 1
	st := newFakeStore()
	st.channels("demo", "", map[string]core.ChannelSpec{
		"team": {Type: core.ChannelSlack, URLRef: "slack-url"},
		"hook": {Type: core.ChannelWebhook, URL: "http://127.0.0.1:1/hook?token=secret-token"},
	})
	st.secret("demo", "slack-url", secretURL)
	c, _ := newTestNotifier(st)
	for _, channel := range []string{"team", "hook"} {
		_, err := c.Send(context.Background(), "demo", channel, testNote)
		if err == nil {
			t.Fatalf("%s: no error", channel)
		}
		if msg := err.Error(); strings.Contains(msg, "secret-token") || strings.Contains(msg, "/services/") || strings.Contains(msg, "http://") ||
			strings.Contains(msg, "127.0.0.1") {
			t.Errorf("%s: the error shows the URL: %s", channel, msg)
		}
	}
}

// A network error is in fixed words: a dial, lookup or handshake error names the host and port of a URL that
// can be a secret.
func TestNetErrorWords(t *testing.T) {
	const target = "https://hooks.internal.example:8443/services/secret-token"
	addr := &net.TCPAddr{IP: net.IPv4(10, 1, 2, 3), Port: 8443}
	dial := func(err error) error {
		return &url.Error{Op: "Post", URL: target, Err: &net.OpError{Op: "dial", Net: "tcp", Addr: addr, Err: err}}
	}
	for _, c := range []struct {
		err  error
		want string
	}{
		{dial(&os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}), "connection refused"},
		{dial(&net.DNSError{Err: "no such host", Name: "hooks.internal.example", IsNotFound: true}), "name not found"},
		{dial(&net.DNSError{Err: "i/o timeout", Name: "hooks.internal.example", IsTimeout: true}), "timed out"},
		{&url.Error{Op: "Post", URL: target, Err: context.DeadlineExceeded}, "timed out"},
		{&url.Error{Op: "Post", URL: target, Err: context.Canceled}, "canceled"},
		{&url.Error{Op: "Post", URL: target, Err: &tls.CertificateVerificationError{
			Err: x509.HostnameError{Certificate: &x509.Certificate{}, Host: "hooks.internal.example"}}}, "TLS failed"},
		{&url.Error{Op: "Post", URL: target, Err: &net.OpError{Op: "remote error", Err: errors.New("tls: handshake failure")}}, "TLS failed"},
		{dial(errors.New("outbound: 10.1.2.3 is not an address bobr may call")), "network error"},
	} {
		got := netError(c.err).Error()
		if got != c.want {
			t.Errorf("%v: %q, want %q", c.err, got, c.want)
		}
	}
}

// A try that got no answer keeps the status the try before it got.
func TestSendKeepsLastStatus(t *testing.T) {
	st := newFakeStore()
	st.channels("demo", "", map[string]core.ChannelSpec{"hook": {Type: core.ChannelWebhook, URL: "http://127.0.0.1:1/hook"}})
	c, _ := newTestNotifier(st)
	tries := 0
	c.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		tries++
		if tries == 1 {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}}
	})}
	status, err := c.Send(context.Background(), "demo", "hook", testNote)
	if err == nil || err.Error() != "channel hook: connection refused after 3 tries" || status != http.StatusServiceUnavailable || tries != 3 {
		t.Fatalf("503 then no answer twice: %d %v (%d tries); want 503 and connection refused after 3 tries", status, err, tries)
	}
}

// settingsDown is a store whose settings read fails as a database does.
type settingsDown struct{ *fakeStore }

func (settingsDown) GetObject(context.Context, string, core.Kind, string) (*core.Object, error) {
	return nil, errors.New("failed to connect to host=db.internal user=bobr")
}

// Settings that cannot be read are not the channel's failure: the error wraps ErrSettings, not ErrNotFound, and
// nothing is counted.
func TestSendSettingsUnreadable(t *testing.T) {
	c, _ := newTestNotifier(settingsDown{newFakeStore()})
	_, err := c.Send(context.Background(), "demo", "hook", testNote)
	if !errors.Is(err, ErrSettings) || errors.Is(err, core.ErrNotFound) {
		t.Fatalf("%v, want an error wrapping ErrSettings", err)
	}
	if m := c.Metrics(); len(m) != 0 {
		t.Fatalf("counted %+v", m)
	}
}

// A channel URL outbound.Allowed refuses is never called, and a secret that cannot be read is named.
func TestURLRefused(t *testing.T) {
	st := newFakeStore()
	st.channels("demo", "", map[string]core.ChannelSpec{
		"meta":   {Type: core.ChannelWebhook, URL: "http://169.254.169.254/latest"},
		"meta6":  {Type: core.ChannelWebhook, URLRef: "v6"},
		"ftp":    {Type: core.ChannelWebhook, URL: "ftp://example.com/x"},
		"user":   {Type: core.ChannelWebhook, URL: "http://u:p@example.com/x"},
		"nosec":  {Type: core.ChannelSlack, URLRef: "missing"},
		"nosign": {Type: core.ChannelWebhook, URL: "http://127.0.0.1:1/x", SecretRef: "missing"},
	})
	st.secret("demo", "v6", "http://[fd00:ec2::254]/latest")
	c, _ := newTestNotifier(st)
	var dialed bool
	c.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		dialed = true
		return nil, errors.New("dialed")
	})}
	for _, channel := range []string{"meta", "meta6", "ftp", "user"} {
		_, err := c.Send(context.Background(), "demo", channel, testNote)
		if err == nil || err.Error() != "channel "+channel+": the URL is not an address bobr may call" || errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s: %v", channel, err)
		}
	}
	for channel, want := range map[string]string{"nosec": "channel nosec: secret missing cannot be read", "nosign": "channel nosign: secret missing cannot be read"} {
		if _, err := c.Send(context.Background(), "demo", channel, testNote); err == nil || err.Error() != want || errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s: %v, want %q not wrapping ErrNotFound", channel, err, want)
		}
	}
	if dialed {
		t.Error("a refused URL was called")
	}
}

// bobr_notify_total counts each notification once, as sent or failed; a missing channel counts nothing.
func TestNotifyCounts(t *testing.T) {
	ok, bad := newReceiver(t), newReceiver(t, 500)
	st := newFakeStore()
	st.channels("demo", "", map[string]core.ChannelSpec{
		"ok":  {Type: core.ChannelWebhook, URL: ok.URL},
		"bad": {Type: core.ChannelWebhook, URL: bad.URL},
	})
	c, _ := newTestNotifier(st)
	ctx := context.Background()
	_ = c.Notify(ctx, "demo", "ok", testNote)
	_ = c.Notify(ctx, "demo", "bad", testNote)
	_ = c.Notify(ctx, "demo", "nope", testNote)

	got := map[string]float64{}
	for _, m := range c.Metrics() {
		if m.Name != "bobr_notify_total" || m.Type != "counter" || m.Help != "Notifications sent to each channel, by outcome" || len(m.Labels) != 3 {
			t.Fatalf("metric %+v", m)
		}
		got[m.Labels["project"]+"/"+m.Labels["channel"]+"/"+m.Labels["outcome"]] = m.Value
	}
	if len(got) != 2 || got["demo/ok/sent"] != 1 || got["demo/bad/failed"] != 1 {
		t.Fatalf("counts %v, want demo/ok/sent 1 and demo/bad/failed 1", got)
	}
}
