// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// sensitiveRead refuses a read of a sensitive job's answers by anyone but the job's creator: 403 forbidden,
// before any row is read, so nothing is deleted. A job is sensitive when its operation was at the create
// (job.Sensitive), and also when it holds a row marked sensitive: one added or planned after its operation, tenant
// or project turned sensitive, whose text a read deletes as well. A sensitive operation has no capture anyone else
// could read, and a sensitive answer is served once, so a read by a read key or a dashboard would take the only
// copy from the app that paid for it. Every other job's answers go to whoever may see the job.
func sensitiveRead(ctx context.Context, st core.Store, p core.Principal, job *core.BatchJob) error {
	if creator(p, job) {
		return nil
	}
	sensitive := job.Sensitive
	if !sensitive {
		var err error
		if sensitive, err = st.BatchSensitiveRows(ctx, job.Project, job.ID); err != nil {
			return err
		}
	}
	if sensitive {
		return notCreatorRead(job)
	}
	return nil
}

// notCreatorRead is the error of a read of a sensitive job's answers by anyone but its creator.
func notCreatorRead(job *core.BatchJob) error {
	return core.Errorf(core.ErrNotCreator, "batch job %s is sensitive: only its creator can read its results", job.ID)
}
