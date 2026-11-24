// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package job is the A/B report job. It is the one package under internal/ab that imports internal/api.
package job

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/api"
)

// Job is the A/B report job. Task 06 fills Run; task 07 passes its hooks.
func Job(hooks ...ab.ReportHook) api.Job {
	return api.Job{Name: "ab.report", Every: 10 * time.Second,
		Run: func(ctx context.Context, a *api.API) error { return nil }}
}
