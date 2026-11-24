// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
)

// jobDef is one background loop of the budgets, as a file registers it.
type jobDef struct {
	name       string
	every      time.Duration
	perProcess bool
	fn         func(ctx context.Context, s *Service, a *api.API) error
}

// jobDefs are the registered loops, in the order the files' init funcs ran.
var jobDefs []jobDef

// register adds a background loop; each file calls it from its own init().
func register(name string, every time.Duration, perProcess bool, fn func(ctx context.Context, s *Service, a *api.API) error) {
	jobDefs = append(jobDefs, jobDef{name: name, every: every, perProcess: perProcess, fn: fn})
}

// Jobs returns one api.Job per registered loop, named "budget."+name, in name order;
// none with a nil store. Each Run calls fn with this service and recovers a panic into an
// error that names the job.
func (s *Service) Jobs() []api.Job {
	if s.store == nil {
		return nil
	}
	defs := slices.SortedFunc(slices.Values(jobDefs), func(a, b jobDef) int { return cmp.Compare(a.name, b.name) })
	jobs := make([]api.Job, 0, len(defs))
	for _, d := range defs {
		name := "budget." + d.name
		jobs = append(jobs, api.Job{Name: name, Every: d.every, PerProcess: d.perProcess,
			Run: func(ctx context.Context, a *api.API) (err error) {
				defer func() {
					if r := recover(); r != nil {
						err = fmt.Errorf("job %s panicked: %v", name, r)
					}
				}()
				return d.fn(ctx, s, a)
			}})
	}
	return jobs
}
