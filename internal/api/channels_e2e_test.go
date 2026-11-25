// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/changehook"
	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// channelReceiver is a local receiver that answers status and keeps each request's path, headers and body.
type channelReceiver struct {
	*httptest.Server
	mu     sync.Mutex
	status int
	got    []channelHit
}

type channelHit struct {
	path   string
	header http.Header
	body   []byte
}

func newChannelReceiver(t *testing.T, status int) *channelReceiver {
	t.Helper()
	r := &channelReceiver{status: status}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.got = append(r.got, channelHit{path: req.URL.Path, header: req.Header.Clone(), body: body})
		r.mu.Unlock()
		w.WriteHeader(r.status)
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *channelReceiver) hits() []channelHit {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]channelHit(nil), r.got...)
}

// channelSecret stores secret name with value through PUT /admin/v1/secrets/{name}.
func channelSecret(t *testing.T, srv *servertest.Server, name, value string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"value": value})
	if resp, b := srv.Do(t, "PUT", "/admin/v1/secrets/"+name, string(body), core.HeaderReason, "test"); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("secret %s: %d %s", name, resp.StatusCode, b)
	}
}

// channelSettingsChanges counts the changes of the settings object.
func channelSettingsChanges(t *testing.T, srv *servertest.Server) int {
	t.Helper()
	changes, err := srv.Store.ListChanges(context.Background(), srv.Project, core.KindSettings, "project", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	return len(changes)
}

// bobr channel set writes a signed webhook channel in one audited change, list shows it, and test sends it a
// notification of kind test signed with the secret.
func TestChannelCLI(t *testing.T) {
	srv := servertest.Start(t)
	recv := newChannelReceiver(t, http.StatusOK)
	channelSecret(t, srv, "hook-secret", "hook-key")

	before := channelSettingsChanges(t, srv)
	srv.MustCLI(t, "channel", "set", "hook", "--type", "webhook", "--url", recv.URL+"/hook", "--secret", "hook-secret", "--reason", "test")
	if n := channelSettingsChanges(t, srv) - before; n != 1 {
		t.Fatalf("channel set wrote %d changes of the settings, want 1", n)
	}

	var obj struct {
		Spec core.SettingsSpec `json:"spec"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "channel", "list", "--json")), &obj); err != nil {
		t.Fatal(err)
	}
	if obj.Spec.Observability == nil || obj.Spec.Observability.Channels["hook"] !=
		(core.ChannelSpec{Type: core.ChannelWebhook, URL: recv.URL + "/hook", SecretRef: "hook-secret"}) {
		t.Fatalf("channel list --json: %+v", obj.Spec.Observability)
	}
	table := srv.MustCLI(t, "channel", "list")
	if !strings.HasPrefix(table, "NAME") || !strings.Contains(table, "SIGNED BY") ||
		!strings.Contains(table, recv.URL+"/hook") || !strings.Contains(table, "hook-secret") ||
		!strings.HasSuffix(table, "health notifications: not set\n") {
		t.Fatalf("channel list: %q", table)
	}

	out := srv.MustCLI(t, "channel", "test", "hook", "--json")
	var ans map[string]any
	if err := json.Unmarshal([]byte(out), &ans); err != nil || ans["ok"] != true || ans["status"] != float64(200) || ans["channel"] != "hook" {
		t.Fatalf("channel test --json: %s", out)
	}
	hits := recv.hits()
	if len(hits) != 1 || hits[0].path != "/hook" {
		t.Fatalf("the receiver got %+v, want one POST at /hook", hits)
	}
	if want := changehook.Sign([]byte("hook-key"), hits[0].body); hits[0].header.Get(core.HeaderSignature) != want {
		t.Errorf("signature %q, want %q", hits[0].header.Get(core.HeaderSignature), want)
	}
	var n core.Notification
	if err := json.Unmarshal(hits[0].body, &n); err != nil || n.Kind != "test" || n.Title != "bobr test notification" ||
		n.Text != "This is a test from bobr: channel hook of project demo works." || n.Severity != "info" ||
		n.Link != "/#/observability/channels" || n.At.IsZero() {
		t.Fatalf("notification %s: %v", hits[0].body, err)
	}
	if out := srv.MustCLI(t, "channel", "test", "hook"); out != "sent to hook: HTTP 200\n" {
		t.Fatalf("channel test: %q", out)
	}
	if got := len(recv.hits()); got != 2 {
		t.Fatalf("the receiver got %d posts, want 2", got)
	}
}

// A Slack channel takes its URL from a secret and gets {"text": ...}; bad flags exit 2 and send nothing.
func TestChannelSlackCLI(t *testing.T) {
	srv := servertest.Start(t)
	recv := newChannelReceiver(t, http.StatusOK)
	channelSecret(t, srv, "slack-url", recv.URL+"/slack")

	srv.MustCLI(t, "channel", "set", "team", "--type", "slack", "--url-secret", "slack-url", "--reason", "t")
	if out := srv.MustCLI(t, "channel", "list"); !strings.Contains(out, "secret slack-url") {
		t.Fatalf("channel list: %q", out)
	}
	srv.MustCLI(t, "channel", "test", "team")
	hits := recv.hits()
	if len(hits) != 1 || hits[0].path != "/slack" || hits[0].header.Get(core.HeaderSignature) != "" {
		t.Fatalf("the receiver got %+v", hits)
	}
	var body map[string]any
	if err := json.Unmarshal(hits[0].body, &body); err != nil || len(body) != 1 ||
		body["text"] != "*bobr test notification*\nThis is a test from bobr: channel team of project demo works." {
		t.Fatalf("slack body %s: %v", hits[0].body, err)
	}

	before := channelSettingsChanges(t, srv)
	for _, args := range [][]string{
		{"channel", "set", "x", "--type", "slack", "--url", "http://a", "--reason", "t"},
		{"channel", "set", "x", "--type", "email", "--url", "http://a", "--reason", "t"},
		{"channel", "set", "x", "--type", "webhook", "--reason", "t"},
	} {
		if _, stderr, code := srv.CLI(t, args...); code != cli.ExitUsage {
			t.Errorf("bobr %s: exit %d, stderr %q; want 2", strings.Join(args, " "), code, stderr)
		}
	}
	if n := channelSettingsChanges(t, srv) - before; n != 0 {
		t.Errorf("refused flags wrote %d changes", n)
	}
}

// The test route answers 404 for an unknown channel, 502 channel_failed with no URL for a failing one, and 403
// for a read key.
func TestChannelTestRoute(t *testing.T) {
	srv := servertest.Start(t)
	failing := newChannelReceiver(t, http.StatusInternalServerError)
	srv.MustCLI(t, "channel", "set", "broken", "--type", "webhook", "--url", failing.URL+"/token-in-path", "--reason", "t")

	resp, body := srv.Do(t, "POST", "/admin/v1/channels/nope/test", "")
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(string(body), `"not_found"`) ||
		!strings.Contains(string(body), "channel nope does not exist in the settings of project demo") {
		t.Fatalf("unknown channel: %d %s", resp.StatusCode, body)
	}

	resp, body = srv.Do(t, "POST", "/admin/v1/channels/broken/test", "")
	var e struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if err := json.Unmarshal(body, &e); err != nil || resp.StatusCode != http.StatusBadGateway || e.Error.Code != "channel_failed" ||
		e.Error.Message != "channel broken: answered HTTP 500 after 3 tries" {
		t.Fatalf("failing channel: %d %s", resp.StatusCode, body)
	}
	if strings.Contains(string(body), failing.URL) || strings.Contains(string(body), "token-in-path") {
		t.Fatalf("the answer shows the URL: %s", body)
	}
	if n := len(failing.hits()); n != 3 {
		t.Fatalf("the failing receiver got %d posts, want 3", n)
	}

	reader, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	if resp, body := srv.Do(t, "POST", "/admin/v1/channels/broken/test", "", rolesAs(reader)...); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("read key: %d %s", resp.StatusCode, body)
	}
}

// A channel an alert sends to cannot be deleted until the alert goes.
func TestChannelDeleteNamedByAlert(t *testing.T) {
	srv := servertest.Start(t)
	srv.MustCLI(t, "channel", "set", "hook", "--type", "webhook", "--url", "http://127.0.0.1:9/hook", "--reason", "t")
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/alert/a1",
		`{"spec":{"measure":"error_rate","window":"5m","condition":{"op":">","value":0.5},"notify":["hook"]}}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("alert a1: %d %s", resp.StatusCode, body)
	}

	if _, stderr, code := srv.CLI(t, "channel", "delete", "hook", "--reason", "t"); code != cli.ExitAPI || !strings.Contains(stderr, "a1") {
		t.Fatalf("channel delete while alert a1 names it: exit %d, stderr %q; want 5 naming a1", code, stderr)
	}
	if resp, body := srv.Do(t, "DELETE", "/admin/v1/objects/alert/a1", "", core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete alert a1: %d %s", resp.StatusCode, body)
	}
	srv.MustCLI(t, "channel", "delete", "hook", "--reason", "t")
	if out := srv.MustCLI(t, "channel", "list"); strings.Contains(out, "hook") {
		t.Fatalf("channel list after the delete: %q", out)
	}
}
