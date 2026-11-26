// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ProjectSettings answers a project's trace settings with every default filled: its settings object's
// observability.traces through core.EffectiveTraces; the defaults when the project has no settings object.
func ProjectSettings(ctx context.Context, st core.Store, project string) (core.TraceSettings, error) {
	obj, err := st.GetObject(ctx, project, core.KindSettings, "project")
	if errors.Is(err, core.ErrNotFound) || err == nil && (obj == nil || obj.Deleted) {
		return core.EffectiveTraces(nil), nil
	}
	if err != nil {
		return core.TraceSettings{}, fmt.Errorf("the settings of project %s cannot be read: %w", project, err)
	}
	var spec core.SettingsSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return core.TraceSettings{}, fmt.Errorf("the settings of project %s do not decode: %w", project, err)
	}
	return core.EffectiveTraces(spec.Observability), nil
}

// RetentionBatch is the most rows one retention statement deletes.
const RetentionBatch = 10000

// retentionBudget bounds one round of the retention job. A test shortens it.
var retentionBudget = 60 * time.Second

// RetentionRound is one round of the job observability.traces_retention: DeleteExpiredMedia(now), then
// for each project DeleteTracesBefore(project, now - keep_days, RetentionBatch) until it answers 0,
// while the round has run less than retentionBudget. Each project is its own failure boundary: its
// error is logged at Warn with the project, and the next project goes on. It returns an error only
// when it cannot list the projects.
func RetentionRound(ctx context.Context, st core.Store, now time.Time, log *slog.Logger) error {
	start := time.Now()
	if _, err := st.DeleteExpiredMedia(ctx, now); err != nil {
		log.Warn("trace retention: deleting expired media failed", "error", err)
	}
	projects, err := st.ListProjects(ctx)
	if err != nil {
		return err
	}
	for _, project := range projects {
		if ctx.Err() != nil || time.Since(start) >= retentionBudget {
			return nil
		}
		if err := retainProject(ctx, st, project, now, start); err != nil {
			log.Warn("trace retention: a project failed", "project", project, "error", err)
		}
	}
	return nil
}

// retainProject deletes one project's traces older than its keep_days, until nothing is left or the round's
// budget is spent.
func retainProject(ctx context.Context, st core.Store, project string, now, start time.Time) error {
	ts, err := ProjectSettings(ctx, st, project)
	if err != nil {
		return err
	}
	before := now.Add(-time.Duration(ts.KeepDays) * 24 * time.Hour)
	for time.Since(start) < retentionBudget {
		n, err := st.DeleteTracesBefore(ctx, project, before, RetentionBatch)
		if err != nil || n == 0 {
			return err
		}
	}
	return nil
}
