// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	RegisterStartCheck(refCheck)
}

// refCheck refuses a run that names an object that does not exist: a call suite's operation (in the live snapshot),
// the run's dataset (a backfill or online run reads calls, not its dataset), the judge of each judge and pairwise
// scorer and every judge the run copied (a calibration run's own), and each of those judges' rubric and models. A
// model name exists as a model or a family. The store's reference rule keeps most of these out of the registry;
// this covers what it does not (an operation a suite may name before it exists, and a dataset, which is not a
// registry object) and an object the store holds but this binary cannot decode, which counts as missing. One error
// names every missing object.
func refCheck(ctx context.Context, x *Exec, _ core.Principal) error {
	s, run := x.Svc, x.Run
	var missing []string
	add := func(kind core.Kind, name string) {
		if m := string(kind) + " " + name; !slices.Contains(missing, m) {
			missing = append(missing, m)
		}
	}
	// live answers the decoded spec of a live object, or nil when there is none or it does not decode.
	live := func(kind core.Kind, name string) (any, error) {
		obj, err := s.store.GetObject(ctx, run.Project, kind, name)
		if errors.Is(err, core.ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		spec, err := core.DecodeSpec(kind, obj.Spec)
		if err != nil {
			return nil, nil
		}
		return spec, nil
	}

	suite := run.Specs.Suite
	var judges []string
	if suite != nil {
		snap, err := s.registry.Snapshot(run.Project)
		if err != nil {
			return err
		}
		// A calibration run's suite names no operation, and a trace or session suite has none.
		if _, ok := snap.Operations[suite.Operation]; !ok && suite.Operation != "" && !traceSubject(suite.Subject) {
			add(core.KindOperation, suite.Operation)
		}
		for _, sc := range suite.Scorers {
			if sc.Type == core.ScorerJudge || sc.Type == core.ScorerPairwise {
				judges = append(judges, sc.Judge)
			}
		}
	}
	if run.Dataset != "" && run.Kind != core.RunKindBackfill && run.Kind != core.RunKindOnline {
		if _, err := s.store.GetDataset(ctx, run.Project, run.Dataset); errors.Is(err, core.ErrNotFound) {
			add(core.KindDataset, run.Dataset)
		} else if err != nil {
			return err
		}
	}

	judges = append(judges, slices.Sorted(maps.Keys(run.Specs.Judges))...)
	seen := map[string]bool{}
	for _, name := range judges {
		if seen[name] {
			continue
		}
		seen[name] = true
		spec, err := live(core.KindJudge, name)
		if err != nil {
			return err
		}
		if spec == nil {
			add(core.KindJudge, name)
			continue
		}
		j := spec.(*core.JudgeSpec)
		if rubric, err := live(core.KindRubric, j.Rubric); err != nil {
			return err
		} else if rubric == nil {
			add(core.KindRubric, j.Rubric)
		}
		models := j.Panel
		if j.Model != "" {
			models = append([]string{j.Model}, models...)
		}
		for _, m := range models {
			model, err := live(core.KindModel, m)
			if err == nil && model == nil {
				model, err = live(core.KindFamily, m)
			}
			if err != nil {
				return err
			}
			if model == nil {
				add(core.KindModel, m)
			}
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return core.Errorf(core.ErrInvalid, "this run names objects that do not exist: %s", strings.Join(missing, "; "))
}
