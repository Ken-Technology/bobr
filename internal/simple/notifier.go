// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package simple

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Notifier is a server with no notification channels: it sends nothing, and every call answers
// that the channel does not exist.
type Notifier struct{}

var _ core.Notifier = Notifier{}

// Notify answers an error wrapping core.ErrNotFound that names the channel.
func (Notifier) Notify(_ context.Context, _, channel string, _ core.Notification) error {
	return core.Errorf(core.ErrNotFound, "channel %s does not exist: this server has no notification channels", channel)
}
