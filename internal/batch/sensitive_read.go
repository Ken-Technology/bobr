// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import "github.com/Ken-Technology/bobr/internal/core"

// sensitiveRead refuses a read of a sensitive job's answers by anyone but the job's creator: 403 forbidden,
// before any row is read, so nothing is deleted. A sensitive operation has no capture anyone else could read,
// and a sensitive answer is served once, so a read by a read key or a dashboard would take the only copy from
// the app that paid for it. Every other job's answers go to whoever may see the job.
func sensitiveRead(p core.Principal, job *core.BatchJob) error {
	if job.Sensitive && !creator(p, job) {
		return core.Errorf(core.ErrNotCreator, "batch job %s is sensitive: only its creator can read its results", job.ID)
	}
	return nil
}
