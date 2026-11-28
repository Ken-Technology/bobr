// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/notify"
)

// postChannelTest calls the channel test route of a for channel name.
func postChannelTest(a *API, name string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/admin/v1/channels/"+name+"/test", nil)
	r.SetPathValue("name", name)
	w := httptest.NewRecorder()
	a.testChannel(w, r)
	return w
}

// notifyOnly is a notifier with Notify and no Send: it does not tell the status.
type notifyOnly struct{ got, links []string }

func (n *notifyOnly) Notify(_ context.Context, _, channel string, sent core.Notification) error {
	n.got, n.links = append(n.got, channel), append(n.links, sent.Link)
	return nil
}

// A notifier that does not tell the status answers ok with status 0.
func TestChannelTestNotifyOnly(t *testing.T) {
	n := &notifyOnly{}
	w := postChannelTest(New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, Notifier: n}), "ops")
	var got channelTest
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK ||
		got != (channelTest{Channel: "ops", OK: true, Status: 0}) || len(n.got) != 1 || n.got[0] != "ops" {
		t.Fatalf("%d %s, sent to %v; want 200 ok with status 0, one send to ops", w.Code, w.Body, n.got)
	}
}

// With BOBR_PUBLIC_URL set, the test notification links to the Channels page under it, as an alert's does.
func TestChannelTestLinkPublicURL(t *testing.T) {
	for base, want := range map[string]string{
		"https://bobr.example.com/": "https://bobr.example.com/#/observability/channels",
		"https://example.com/bobr":  "https://example.com/bobr/#/observability/channels",
		"":                          "/#/observability/channels",
	} {
		n := &notifyOnly{}
		postChannelTest(New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, Notifier: n, PublicURL: base}), "ops")
		if len(n.links) != 1 || n.links[0] != want {
			t.Errorf("public URL %q: links %q, want one %q", base, n.links, want)
		}
	}
}

// settingsDown is a store whose settings read fails as a database does.
type settingsDown struct{ core.Store }

func (settingsDown) GetObject(context.Context, string, core.Kind, string) (*core.Object, error) {
	return nil, errors.New("failed to connect to host=db.internal user=bobr database=bobr")
}

// Settings the notifier cannot read are a store error: 500 internal with the details in the server log, not
// 502 channel_failed with the database's text.
func TestChannelTestSettingsUnreadable(t *testing.T) {
	var log bytes.Buffer
	n := notify.New(settingsDown{}, nil, nil, slog.New(slog.DiscardHandler))
	w := postChannelTest(New(Parts{Log: slog.New(slog.NewJSONHandler(&log, nil)), Clock: fixedClock{}, Notifier: n}), "ops")
	var e struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || w.Code != http.StatusInternalServerError || e.Error.Code != "internal" {
		t.Fatalf("%d %s, want 500 internal", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "db.internal") {
		t.Fatalf("the answer shows the store's error: %s", w.Body)
	}
	if !strings.Contains(log.String(), "db.internal") {
		t.Fatalf("the server log does not have the store's error: %s", log.String())
	}
}
