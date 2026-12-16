// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// lockWait is how long a write waits for the project's inbox lock; a test shortens it.
var lockWait = 2 * time.Second

const lockPoll = 20 * time.Millisecond

// lock takes project's inbox lock, which every inbox write holds from its first read to its last store call.
// Without it two requests could both read an item as open and both write the registry, and the second's move would
// answer conflict while its write stayed. It is the store's lock, so it holds across processes, and it is not
// reentrant: a caller that holds it must not call another method that takes it. It tries for up to lockWait, then
// answers core.ErrConflict.
func (s *Service) lock(ctx context.Context, project string) (unlock func(), err error) {
	wait := time.NewTimer(lockWait)
	defer wait.Stop()
	tick := time.NewTicker(lockPoll)
	defer tick.Stop()
	for {
		unlock, ok, err := s.d.Store.TryLock(ctx, core.InboxLock(project))
		if err != nil {
			return nil, err
		}
		if ok {
			return unlock, nil
		}
		select {
		case <-tick.C:
		case <-wait.C:
			return nil, core.Errorf(core.ErrConflict, "busy: another inbox change on project %s is still running; try again", project)
		case <-ctx.Done():
			return nil, core.Errorf(core.ErrConflict, "busy: the request ended while it waited for the inbox lock")
		}
	}
}
