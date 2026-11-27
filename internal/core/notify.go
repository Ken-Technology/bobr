// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"encoding/json"
	"time"
)

// Notification is one message to a person, sent to a channel the project's settings name.
// It never holds a prompt, an answer or any other text a call carried.
type Notification struct {
	Kind     string          `json:"kind"` // what sent it: "alert", "budget", "cache", "catalog", "batch", "ab", "test", ...
	Title    string          `json:"title"`
	Text     string          `json:"text"`     // plain words, what happened and what to look at
	Severity string          `json:"severity"` // "info", "warning" or "critical"
	At       time.Time       `json:"at"`
	Link     string          `json:"link,omitempty"` // the app page to open, when there is one
	Data     json.RawMessage `json:"data,omitempty"` // the sender's own fields, as JSON
}

// NotifyTimeout is the most one Notify takes with the notifier's own tries (three of 10 seconds,
// 1 and then 4 seconds apart), plus a margin. A caller that bounds a send allows at least this,
// or it cuts the channel's tries short.
const NotifyTimeout = 40 * time.Second

// Notifier sends one notification to a channel of a project. A channel the project does not
// have answers an error that wraps ErrNotFound: keep the notification and do not resend it.
// Notify may block while it delivers, up to NotifyTimeout; call it from a job or a queue, never
// on the call path.
type Notifier interface {
	Notify(ctx context.Context, project, channel string, n Notification) error
}
