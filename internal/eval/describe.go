// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// What a run ran. Start resolves each candidate once, as the first call of a case with no tenant, entity or unit
// resolves, and keeps what it found on the candidate (core.CandidateRan), so a run's page says what each side ran
// without reading a call. A run started before this has none.

// describeCandidates sets each candidate's Ran on x's run. It never fails the start: a candidate that does not
// resolve gets Ran.Error. A rescore generates nothing: every answer it scores is its parent's, so each candidate
// keeps what the parent recorded for it (parentRan).
func (s *Service) describeCandidates(ctx context.Context, x *Exec) {
	for i := range x.Run.Candidates {
		if x.parent != nil {
			x.Run.Candidates[i].Ran = parentRan(x.parent, x.Run.Candidates[i].Raw)
			continue
		}
		x.Run.Candidates[i].Ran = describe(ctx, x, x.Run.Candidates[i])
	}
}

// parentRan answers what parent recorded for its candidate raw, copied; when it recorded none (a run started before
// runs kept it), the answers recorded in parent, with no claim about the model or prompt that made them.
func parentRan(parent *core.EvalRun, raw string) *core.CandidateRan {
	for _, c := range parent.Candidates {
		if c.Raw == raw && c.Ran != nil {
			ran := *c.Ran
			ran.Vendors = slices.Clone(c.Ran.Vendors)
			return &ran
		}
	}
	return &core.CandidateRan{Source: core.RanRecorded, RecordedRun: parent.ID}
}

// describe answers what candidate c of x's run runs; nil for a kind it does not know. A gateway candidate resolves
// through the gateway generator's own resolved, a file: candidate after asSettings turns it into its settings
// candidate, as its generator does, so the config hash it keeps is the one the results of a case with no tenant,
// entity or unit carry.
func describe(ctx context.Context, x *Exec, c core.Candidate) *core.CandidateRan {
	switch c.Kind {
	case core.CandidateRecorded:
		return &core.CandidateRan{Source: core.RanRecorded}
	case core.CandidateRecordedRun:
		return &core.CandidateRan{Source: core.RanRecorded, RecordedRun: c.RecordedRun}
	case core.CandidateRunner:
		return &core.CandidateRan{Source: core.RanRunner, Runner: c.Runner, Model: c.Model}
	case core.CandidateVariant, core.CandidateStable, core.CandidateSettings, core.CandidateFile:
	default:
		return nil
	}
	ran := &core.CandidateRan{Source: core.RanGateway}
	if x.Run.Specs.Suite != nil {
		ran.Operation = x.Run.Specs.Suite.Operation
	}
	it := &Item{Candidate: c}
	if c.Kind == core.CandidateFile {
		_, sit, _, err := asSettings(ctx, x, it)
		if err != nil {
			ran.Error = core.FirstLine(err.Error(), 0)
			return ran
		}
		it = sit
	}
	rs, err := gatewayGenerator{}.resolved(ctx, x, it)
	if err != nil {
		ran.Error = core.FirstLine(err.Error(), 0)
		return ran
	}
	ran.Operation, ran.Variant = rs.Operation, rs.Variant
	ran.Model, ran.ModelVersion = rs.ModelName, rs.ModelVersion
	ran.Vendors = routeVendors(rs.Model.Route)
	ran.Thinking, ran.ThinkingSent = rs.Settings.Thinking, thinkingSent(rs, it.Candidate.Override)
	ran.MaxTokens, ran.Temperature = rs.Settings.MaxTokens, rs.Settings.Temperature
	if p := rs.Prompt; p != nil {
		ran.Prompt, ran.PromptVersion, ran.PromptLabel = p.Name, p.Version, p.Label
	}
	ran.ConfigHash = rs.ConfigHash
	return ran
}

// routeVendors answers the vendors of route, tier by tier, each once.
func routeVendors(route []core.Tier) []string {
	var out []string
	for _, t := range route {
		for _, v := range t.Vendors {
			if !slices.Contains(out, v.Vendor) {
				out = append(out, v.Vendor)
			}
		}
	}
	return out
}

// thinkingSent answers the level the first entry of rs's route sends for the level its settings ask, as the
// pipeline maps it (core.RouteVendor.Shape), the candidate's override winning over the entry's own reasoning; the
// model's capabilities map it on an empty route. The step down for a max tokens budget (ThinkingWithin) is left
// out.
func thinkingSent(rs *core.Resolved, override *core.Settings) core.ThinkingLevel {
	caps, asked := rs.Model.Capabilities, rs.Settings.Thinking
	if len(rs.Model.Route) > 0 && len(rs.Model.Route[0].Vendors) > 0 {
		rv := rs.Model.Route[0].Vendors[0].Overridden(override)
		caps, asked = rv.CapabilitiesOf(caps), rv.ThinkingFor(asked)
	}
	return core.MapThinking(caps, asked)
}
