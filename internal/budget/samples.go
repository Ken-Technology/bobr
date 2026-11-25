// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import "slices"

// The samples the hold estimator reads: the last tries' costs at three levels of detail.

const sampleSize = 200 // the last tries kept per key
const minSamples = 5   // below this a level does not answer

// ring keeps the last sampleSize values.
type ring struct {
	vals [sampleSize]float64
	n    int // values held, at most sampleSize
	next int
}

func (r *ring) add(v float64) {
	r.vals[r.next] = v
	r.next = (r.next + 1) % sampleSize
	if r.n < sampleSize {
		r.n++
	}
}

// p95 answers the 95th percentile by nearest rank (the value at rank ceil(0.95 x n) of the
// sorted values), and false when n is below minSamples.
func (r *ring) p95() (float64, bool) {
	if r.n < minSamples {
		return 0, false
	}
	vals := slices.Clone(r.vals[:r.n])
	slices.Sort(vals)
	rank := (95*r.n + 99) / 100 // ceil(0.95 x n), in integers
	return vals[rank-1], true
}

type sampleKey struct{ project, operation, model, vendor string } // "" in a field means that level leaves it out

// levels are the keys of one try, most detailed first: (project, operation, model, vendor),
// (project, model, vendor) and (project, model).
func levels(project, operation, model, vendor string) [3]sampleKey {
	return [3]sampleKey{
		{project, operation, model, vendor},
		{project, "", model, vendor},
		{project, "", model, ""},
	}
}

// samples holds one ring per key at the three levels: (project, operation, model, vendor),
// (project, model, vendor) and (project, model).
type samples struct{ rings map[sampleKey]*ring }

func newSamples() *samples { return &samples{rings: map[sampleKey]*ring{}} }

// add adds v at all three levels, once per ring when an empty name makes two levels the same key.
func (s *samples) add(project, operation, model, vendor string, v float64) {
	ks := levels(project, operation, model, vendor)
	for i, k := range ks {
		if slices.Contains(ks[:i], k) {
			continue
		}
		r := s.rings[k]
		if r == nil {
			r = &ring{}
			s.rings[k] = r
		}
		r.add(v)
	}
}

// p95 answers the p95 of the first level that holds minSamples values or more.
func (s *samples) p95(project, operation, model, vendor string) (float64, bool) {
	for _, k := range levels(project, operation, model, vendor) {
		if r := s.rings[k]; r != nil {
			if v, ok := r.p95(); ok {
				return v, true
			}
		}
	}
	return 0, false
}
