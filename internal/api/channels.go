// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/notify"
)

// The notification channels.

// channelSender is a notifier that also tells the status the channel answered, as notify.Notifier does.
type channelSender interface {
	Send(ctx context.Context, project, channel string, n core.Notification) (int, error)
}

// channelTest is the answer of the channel test route.
type channelTest struct {
	Channel string `json:"channel"`
	OK      bool   `json:"ok"`
	Status  int    `json:"status"` // 0 when the notifier does not tell it
}

// testChannel sends one test notification to a channel of the settings: POST /admin/v1/channels/{name}/test (admin).
// A channel the settings do not have, or a disabled one, answers 404 not_found; settings the notifier cannot read
// are a store error (500 internal, logged); a channel that did not take the notification answers 502
// channel_failed, with a message that holds no URL. It blocks while the notifier tries.
func (a *API) testChannel(w http.ResponseWriter, r *http.Request) {
	project, name := principal(r).Project, r.PathValue("name")
	n := core.Notification{Kind: "test", Title: "bobr test notification",
		Text:     fmt.Sprintf("This is a test from bobr: channel %s of project %s works.", name, project),
		Severity: "info", At: a.p.Clock.Now(), Link: strings.TrimRight(a.p.PublicURL, "/") + "/#/observability/channels"}
	var status int
	var err error
	if s, ok := a.p.Notifier.(channelSender); ok {
		status, err = s.Send(r.Context(), project, name, n)
	} else {
		err = a.p.Notifier.Notify(r.Context(), project, name, n)
	}
	switch {
	case errors.Is(err, core.ErrNotFound):
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, notify.ErrSettings):
		a.writeStoreError(w, FormatAdmin, err)
	case err != nil:
		writeError(w, FormatAdmin, http.StatusBadGateway, "channel_failed", err.Error())
	default:
		writeJSON(w, http.StatusOK, channelTest{Channel: name, OK: true, Status: status})
	}
}
