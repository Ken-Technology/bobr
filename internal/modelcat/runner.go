// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// RunOptions changes one run.
type RunOptions struct {
	DryRun     bool        // diff and guard, write nothing; the run ends dry_run
	SkipGuards bool        // write even when a guard trips (accepting a guard review item)
	Prober     core.Prober // what the planner probes with; nil: no probe can pass
	limited    bool        // Sync: answer *LimitedError, under the source's lock, when the source ran less than a minute ago
	// settle, set by AcceptGuard, runs after a run that ends ok or not_modified, with the batch the run read, while
	// the run still holds the source's run lock and before its after-run steps: the run settles the source's held
	// prices there (settleHeld).
	settle func(ctx context.Context, rr *RunResult, batch core.SourceBatch) error
}

// RunResult is one run and what its after-run steps did.
type RunResult struct {
	Run     core.CatalogRun
	Moves   []core.Move
	Notices []core.Notice
	prevOK  int64 // the source's last ok run before this one, read when the run started; 0: none
}

// ErrRunning is what Run answers when another process runs the source.
var ErrRunning = errors.New("the source is running in another process")

// sourceKind is one kind of source.
type sourceKind struct {
	Public bool   // fetched from the internet: never while BOBR_CATALOG_OFFLINE is set
	Lock   string // the source whose lock a run takes; "" for its own
	New    func(s *Service, name string, spec core.CatalogSourceSpec, project string) (core.SourceReader, error)
}

// sourceKinds are the registered kinds of source, by kind.
var sourceKinds = map[string]sourceKind{}

// registerSource adds a kind of source. Call it from init(); a second registration of one kind panics.
// The runner refuses a whole batch over one row validateBatch finds wrong, as a catalog file wants: a public
// source drops the upstream rows it cannot translate before it answers, so one odd row does not fail every run.
func registerSource(kind string, k sourceKind) {
	if _, ok := sourceKinds[kind]; ok {
		panic("modelcat: registerSource called twice for " + kind)
	}
	sourceKinds[kind] = k
}

// guardInput is what a guard reads; guardProblem one thing it found wrong.
type guardInput struct {
	Source string // the source's name
	Kind   string
	Public bool
	Batch  core.SourceBatch
	Diff   core.CatalogDiff
	LastOK core.CatalogRun       // the source's last good run; ID 0 when there is none
	Stored map[string]core.Offer // stored offers of the batch's providers, by "<provider>/<provider_model>"
}

type guardProblem struct {
	Subject string // what it is about: offer:demo-a/swift-3, source:demo
	Text    string // one plain sentence
	Warn    bool   // it opens its review item, and the run still writes
}

type guard struct {
	order int
	name  string
	check func(in guardInput) []guardProblem
}

// guards are the registered guards, by order.
var guards []guard

// registerGuard adds a guard: it reads a server source's batch and diff before the write, and any problem it
// finds stops the write, except a Warn one. Call it from init(); a second guard with one name panics.
func registerGuard(order int, name string, check func(in guardInput) []guardProblem) {
	for _, g := range guards {
		if g.name == name {
			panic("modelcat: registerGuard called twice for " + name)
		}
	}
	guards = append(guards, guard{order: order, name: name, check: check})
	slices.SortStableFunc(guards, func(a, b guard) int { return a.order - b.order })
}

type afterRunStep struct {
	order int
	name  string
	f     func(ctx context.Context, s *Service, project string, rr *RunResult, opts RunOptions) error
}

// afterRuns are the registered after-run steps, by order.
var afterRuns []afterRunStep

// registerAfterRun adds a step that runs after every ok run that is not a dry run, once for each project the
// run touched. Call it from init(); a second step with one name panics.
func registerAfterRun(order int, name string, f func(ctx context.Context, s *Service, project string, rr *RunResult, opts RunOptions) error) {
	for _, st := range afterRuns {
		if st.name == name {
			panic("modelcat: registerAfterRun called twice for " + name)
		}
	}
	afterRuns = append(afterRuns, afterRunStep{order: order, name: name, f: f})
	slices.SortStableFunc(afterRuns, func(a, b afterRunStep) int { return a.order - b.order })
}

// errGuarded and errDryRun stop ApplyBatch before it writes.
var (
	errGuarded = errors.New("a guard refused the batch")
	errDryRun  = errors.New("dry run")
)

// foundProblem is a guard's problem and the guard that found it.
type foundProblem struct {
	guard string
	guardProblem
}

// Run runs one source now: name is a built-in source, a file source's object name, or "vendors" (with project).
// It answers ErrRunning when another process runs that source. A source that fails is a run that ends failed,
// not an error.
func (s *Service) Run(ctx context.Context, name, project string, opts RunOptions) (RunResult, error) {
	spec, _, err := s.sourceSpec(ctx, name)
	if err != nil {
		return RunResult{}, err
	}
	kind, registered := sourceKinds[spec.Kind]
	vendors := spec.Kind == "vendors"
	switch {
	case isPublic(spec.Kind) && s.cfg.CatalogOffline:
		return RunResult{}, core.Errorf(core.ErrInvalid, "catalog source %s is public and BOBR_CATALOG_OFFLINE is set", name)
	case spec.Enabled != nil && !*spec.Enabled:
		return RunResult{}, core.Errorf(core.ErrInvalid, "catalog source %s is disabled", name)
	case !registered:
		return RunResult{}, core.Errorf(core.ErrNotFound, "catalog source %s is not built yet", name)
	case vendors && project == "":
		return RunResult{}, core.Errorf(core.ErrInvalid, "catalog source %s lists one project's vendors: name the project", name)
	}
	runProject := ""
	if vendors {
		runProject = project
	}
	reader, err := kind.New(s, name, spec, runProject)
	if err != nil {
		return RunResult{}, err
	}
	state := stateName(name, spec, project)
	unlock, ok, err := s.store.TryLock(ctx, "catalog.source:"+cmp.Or(kind.Lock, state))
	if err != nil {
		return RunResult{}, err
	}
	if !ok {
		return RunResult{}, ErrRunning
	}
	defer unlock()

	prev, err := s.store.GetSourceState(ctx, state)
	if err != nil {
		return RunResult{}, err
	}
	if opts.limited {
		// Sync checked before it took the lock; another sync may have run the source since.
		if err := s.limited(ctx, name, prev); err != nil {
			return RunResult{}, err
		}
	}
	run, err := s.store.StartRun(ctx, name, runProject, s.clock.Now())
	if err != nil {
		return RunResult{}, err
	}
	// The run's end is written even when the caller has gone.
	wctx := context.WithoutCancel(ctx)
	rr := RunResult{Run: run, prevOK: prev.LastOKRun}
	st := prev
	st.LastRun = run.ID

	// A source that fails is a run that ends failed: an answer, not an error.
	batch, fetchErr := reader.Fetch(ctx, prev)
	if fetchErr == nil {
		fetchErr = validateBatch(&batch)
	}
	switch {
	case fetchErr != nil:
		s.fail(&rr, &st, fetchErr)
	case batch.NotModified:
		rr.Run.Status = "not_modified"
		st.LastOKAt, st.Failures, st.LastError = s.clock.Now(), 0, ""
		if batch.ETag != "" {
			st.ETag, st.LastModified = batch.ETag, batch.LastModified
		}
	case vendors:
		err = s.applyListings(ctx, &rr, &st, project, batch, opts)
	default:
		err = s.applyCatalog(ctx, &rr, &st, name, spec.Kind, prev, batch, opts)
	}
	if err != nil {
		// The store failed: the run ends failed with what it says, and the error goes back too.
		s.fail(&rr, &st, err)
	}
	rr.Run.FinishedAt, rr.Run.PayloadSHA256 = s.clock.Now(), batch.SHA256
	// An error text holds what a source quoted, such as a value a parser cut in the middle of a character.
	rr.Run.Error, st.LastError = dbText(rr.Run.Error), dbText(st.LastError)
	if ferr := s.store.FinishRun(wctx, rr.Run); ferr != nil {
		return rr, ferr
	}
	// Every run that fetched counts as the source's last run, a dry run too, so a source is fetched at most
	// once a minute however it is asked.
	if serr := s.store.PutSourceState(wctx, st); serr != nil {
		return rr, serr
	}
	s.log.Info("catalog run", "run", rr.Run.ID, "source", name, "project", runProject, "status", rr.Run.Status,
		"counts", rr.Run.Counts, "error", rr.Run.Error)
	if err != nil {
		return rr, err
	}
	if opts.settle != nil && (rr.Run.Status == "ok" || rr.Run.Status == "not_modified") {
		if serr := opts.settle(wctx, &rr, batch); serr != nil {
			return rr, serr
		}
	}
	if rr.Run.Status == "ok" && !opts.DryRun {
		s.afterRun(ctx, &rr, runProject, opts)
	}
	return rr, nil
}

// dbText is text a Postgres text column takes: invalid UTF-8 becomes "?" and NUL bytes are dropped.
func dbText(text string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(text, "?"), "\x00", "")
}

// errorText is an error text as a run or a state keeps it: dbText, cut to 4000 bytes.
func errorText(text string) string {
	text = dbText(text)
	if len(text) > 4000 {
		text = strings.ToValidUTF8(text[:4000], "") // the cut may split a character
	}
	return text
}

// fail ends a run failed with err's text, and counts the failure in the source's state.
func (s *Service) fail(rr *RunResult, st *core.SourceState, err error) {
	text := errorText(err.Error())
	rr.Run.Status, rr.Run.Error = "failed", text
	st.Failures++
	st.LastError = text
}

// succeed records an ok run in the source's state.
func (s *Service) succeed(rr *RunResult, st *core.SourceState, batch core.SourceBatch) {
	rr.Run.Status = "ok"
	st.LastOKRun, st.LastOKAt, st.Failures, st.LastError = rr.Run.ID, s.clock.Now(), 0, ""
	st.ETag, st.LastModified = batch.ETag, batch.LastModified
}

// applyCatalog diffs, guards and writes a server source's batch.
func (s *Service) applyCatalog(ctx context.Context, rr *RunResult, st *core.SourceState, name, kind string, prev core.SourceState,
	batch core.SourceBatch, opts RunOptions) error {
	stored := map[string]core.Offer{}
	var providers []string
	for _, o := range batch.Offers {
		if !slices.Contains(providers, o.Provider) {
			providers = append(providers, o.Provider)
		}
	}
	slices.Sort(providers)
	for _, p := range providers {
		offers, err := s.store.OffersFor(ctx, p, "")
		if err != nil {
			return err
		}
		for _, o := range offers {
			stored[o.Provider+"/"+o.ProviderModel] = o
		}
	}
	var lastOK core.CatalogRun
	if prev.LastOKRun > 0 {
		run, err := s.store.GetRun(ctx, prev.LastOKRun)
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			return err
		}
		lastOK = run
	}
	var problems, warnings []foundProblem
	// The price guards first, on the batch as read: under the share, each refused price is held and the run writes
	// the rest; over it, the batch is written whole or not at all, and the same guards below hold the run.
	var held map[string]*heldPrice
	refused, writes := 0, 0
	write := batch
	if !opts.SkipGuards {
		in := guardInput{Source: name, Kind: kind, Public: isPublic(kind), Batch: batch, LastOK: lastOK, Stored: stored}
		var n int
		held, n = holdPrices(in)
		switch {
		case heldShare(len(held), n):
			refused, writes, held = len(held), n, nil
		case len(held) > 0:
			write = keepHeld(batch, held)
		}
	}
	var moved string
	diff, err := s.store.ApplyBatch(ctx, rr.Run, write, func(d core.CatalogDiff) error {
		if moved = heldMoved(d, held); moved != "" {
			return errHeldMoved
		}
		if !opts.SkipGuards {
			in := guardInput{Source: name, Kind: kind, Public: isPublic(kind), Batch: write, Diff: d, LastOK: lastOK, Stored: stored}
			for _, g := range guards {
				for _, p := range g.check(in) {
					if p.Warn {
						warnings = append(warnings, foundProblem{guard: g.name, guardProblem: p})
					} else {
						problems = append(problems, foundProblem{guard: g.name, guardProblem: p})
					}
				}
			}
			if len(problems) > 0 {
				// The run is held whole: the prices it would have held are among its problems, as before.
				for _, h := range heldList(held) {
					problems = append(problems, h.Problems...)
				}
				return errGuarded
			}
		}
		if opts.DryRun {
			return errDryRun
		}
		return nil
	})
	if errors.Is(err, errHeldMoved) {
		// Rare: another source or a person wrote the offer's price meanwhile. The next run reads it again.
		s.fail(rr, st, fmt.Errorf("the stored price of offer %s changed while the run read it; the next run reads it again", moved))
		return nil
	}
	if err != nil && !errors.Is(err, errGuarded) && !errors.Is(err, errDryRun) {
		return err
	}
	rr.Run.Counts = catalogCounts(batch, diff)
	if len(problems) > 0 {
		rr.Run.Status = "guarded"
		return s.guarded(ctx, rr, name, problems, refused, writes)
	}
	if len(held) > 0 {
		rr.Run.Counts["prices_held"] = len(held)
	}
	if opts.DryRun {
		rr.Run.Status = "dry_run"
		return nil
	}
	if err := s.recordHistory(ctx, rr.Run, diff); err != nil {
		s.log.Warn("catalog history not recorded", "run", rr.Run.ID, "source", name, "err", err)
	}
	for _, c := range diff.Conflicts {
		c.OpenedAt = s.clock.Now()
		if _, _, err := s.store.AddReview(ctx, c); err != nil {
			return err
		}
	}
	if _, err := s.openGuardItems(ctx, rr.Run.ID, name, "kept", warnings); err != nil {
		return err
	}
	fresh, err := s.openHeldItems(ctx, rr.Run.ID, name, held)
	if err != nil {
		return err
	}
	if !opts.SkipGuards {
		if err := s.closeGuardItems(ctx, rr.Run.ID, name, warnings, held); err != nil {
			return err
		}
	}
	s.succeed(rr, st, batch)
	if fresh {
		s.heldNotice(ctx, rr, name, held)
	}
	return nil
}

// catalogCounts counts a server run: the batch's rows, the created and changed subjects, the missing ones and,
// for an attach-only batch, the rows it names that do not exist; and, set by applyCatalog, prices_held: the offers
// whose price the run held.
func catalogCounts(batch core.SourceBatch, diff core.CatalogDiff) map[string]int {
	counts := map[string]int{"models": len(batch.Models), "offers": len(batch.Offers), "models_created": 0, "models_changed": 0,
		"offers_created": 0, "offers_changed": 0, "missing": len(diff.Missing), "unattached": diff.Unattached}
	changed := map[string]bool{}
	for _, c := range diff.Changes {
		kind, _, _ := strings.Cut(c.Subject, ":")
		switch {
		case c.Field == "*":
			counts[kind+"s_created"]++
		case !changed[c.Subject]:
			changed[c.Subject] = true
			counts[kind+"s_changed"]++
		}
	}
	return counts
}

// openGuardItems opens one guard review item per problem of run runID of source name, with scope "run" (the problem
// held the run) or "kept" (a warning: the run wrote, keeping a stored price), and returns their texts.
func (s *Service) openGuardItems(ctx context.Context, runID int64, name, scope string, problems []foundProblem) ([]string, error) {
	texts := make([]string, 0, len(problems))
	for _, p := range problems {
		texts = append(texts, p.Text)
		details, err := json.Marshal(map[string]any{"run_id": runID, "source": name, "guard": p.guard, "text": p.Text, "scope": scope})
		if err != nil {
			return nil, err
		}
		if _, _, err := s.store.AddReview(ctx, core.ReviewItem{Kind: "guard", Subject: name + ":" + p.Subject, Details: details,
			OpenedAt: s.clock.Now()}); err != nil {
			return nil, err
		}
	}
	return texts, nil
}

// guarded opens one guard review item per problem and sends one catalog.guarded notice to the catalog admin
// project. Nothing else is written. refused > 0: the price guards refused that many of the written offer prices,
// more than the share, which held the whole run.
func (s *Service) guarded(ctx context.Context, rr *RunResult, name string, problems []foundProblem, refused, written int) error {
	texts, err := s.openGuardItems(ctx, rr.Run.ID, name, "run", problems)
	if err != nil {
		return err
	}
	rr.Run.Error = fmt.Sprintf("%d guard problems: %s", len(texts), strings.Join(texts, "; "))
	admin, err := s.AdminProject(ctx)
	if err != nil {
		s.log.Warn("catalog.guarded notice not sent: no catalog admin project", "run", rr.Run.ID, "err", err)
		return nil
	}
	d := map[string]any{"run_id": rr.Run.ID, "source": name, "problems": texts}
	if refused > 0 {
		d["refused"], d["written"] = refused, written
	}
	data, err := json.Marshal(d)
	if err != nil {
		return err
	}
	s.notify(ctx, rr, core.Notice{Project: admin, Type: "catalog.guarded", Subject: "source:" + name, Data: data})
	return nil
}

// notify stores a notice and adds it to the run's result. A failure is logged, and the run goes on.
func (s *Service) notify(ctx context.Context, rr *RunResult, n core.Notice) {
	got, err := s.Notify(ctx, n)
	switch {
	case errors.Is(err, store.ErrNotBuilt):
		s.log.Debug("catalog notice not stored: notices are not built yet", "type", n.Type, "subject", n.Subject)
	case err != nil:
		s.log.Warn("catalog notice not stored", "type", n.Type, "subject", n.Subject, "err", err)
	default:
		rr.Notices = append(rr.Notices, got)
	}
}

// unmatchedID is one listed id no rule matched.
type unmatchedID struct{ vendor, id, reason string }

// applyListings matches what each vendor with a catalog block lists, stores the project's listings (an unbound
// vendor's matched to nothing), opens one unmatched review item per id of a bound vendor no rule matched, and
// records each tried vendor's own state.
func (s *Service) applyListings(ctx context.Context, rr *RunResult, st *core.SourceState, project string, batch core.SourceBatch, opts RunOptions) error {
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return err
	}
	now := s.clock.Now()
	counts := map[string]int{"listings": 0, "matched": 0, "unmatched": 0, "gone": 0, "failed_vendors": len(batch.Failed)}
	for _, vendor := range slices.Sorted(maps.Keys(batch.Listed)) {
		if _, failed := batch.Failed[vendor]; failed {
			continue
		}
		spec, ok := snap.Vendors[vendor]
		if !ok {
			continue
		}
		// A vendor with no catalog block is listed for its ids alone: they are stored matched to nothing, count
		// in neither matched nor unmatched, and open no review item.
		bound := spec.Catalog != nil
		var vc core.VendorCatalog
		offers := map[string]core.Offer{}
		if bound {
			vc = *spec.Catalog
		}
		if vc.Provider != "" {
			list, err := s.store.OffersFor(ctx, vc.Provider, "")
			if err != nil {
				return err
			}
			for _, o := range list {
				offers[o.ProviderModel] = o
			}
		}
		var listings []core.Listing
		var unmatched []unmatchedID
		for _, l := range batch.Listed[vendor] {
			listing := core.Listing{Project: project, Vendor: vendor, VendorModel: l.ID, Facts: listedFacts(l)}
			if l.BaseID != l.ID {
				listing.BaseID = l.BaseID
			}
			counts["listings"]++
			if bound {
				identity, by, reason, err := s.match(ctx, vendor, vc, l, offers)
				if err != nil {
					return err
				}
				listing.ModelID, listing.MatchedBy = identity, by
				if identity == "" {
					counts["unmatched"]++
					unmatched = append(unmatched, unmatchedID{vendor, l.ID, reason})
				} else {
					counts["matched"]++
				}
			}
			listings = append(listings, listing)
		}
		if opts.DryRun {
			continue
		}
		gone, err := s.store.PutListings(ctx, project, vendor, listings, now)
		if err != nil {
			return err
		}
		counts["gone"] += len(gone)
		for _, u := range unmatched {
			details, err := json.Marshal(map[string]string{"vendor": u.vendor, "id": u.id, "reason": u.reason})
			if err != nil {
				return err
			}
			if _, _, err := s.store.AddReview(ctx, core.ReviewItem{Project: project, Kind: "unmatched", Subject: u.vendor + "/" + u.id,
				Details: details, OpenedAt: now}); err != nil {
				return err
			}
		}
	}
	rr.Run.Counts = counts
	var failed []string
	for _, vendor := range slices.Sorted(maps.Keys(batch.Failed)) {
		failed = append(failed, vendor+": "+batch.Failed[vendor])
	}
	rr.Run.Error = strings.Join(failed, "; ")
	if !opts.DryRun {
		if err := s.putVendorStates(ctx, project, rr.Run.ID, batch); err != nil {
			return err
		}
	}
	// A vendor with no catalog block that fails is in the run's error and its own state, and fails no run: only
	// a run in which a bound vendor failed and none listed does.
	boundListed, boundFailed := 0, 0
	for vendor := range batch.Listed {
		if snap.Vendors[vendor].Catalog != nil {
			boundListed++
		}
	}
	for vendor := range batch.Failed {
		if snap.Vendors[vendor].Catalog != nil {
			boundFailed++
		}
	}
	switch {
	case opts.DryRun:
		rr.Run.Status = "dry_run"
	case boundFailed > 0 && boundListed == 0:
		s.fail(rr, st, errors.New(rr.Run.Error))
	default:
		s.succeed(rr, st, batch)
	}
	return nil
}

// putVendorStates records in each tried vendor's own state, VendorStateName, how its list went in run runID: a
// good list, or one more failure in a row and its error.
func (s *Service) putVendorStates(ctx context.Context, project string, runID int64, batch core.SourceBatch) error {
	names := slices.Concat(slices.Collect(maps.Keys(batch.Listed)), slices.Collect(maps.Keys(batch.Failed)))
	slices.Sort(names)
	for _, vendor := range slices.Compact(names) {
		st, err := s.store.GetSourceState(ctx, VendorStateName(project, vendor))
		if err != nil {
			return err
		}
		st.LastRun = runID
		if text, failed := batch.Failed[vendor]; failed {
			st.Failures, st.LastError = st.Failures+1, errorText(text)
		} else {
			st.LastOKRun, st.LastOKAt, st.Failures, st.LastError = runID, s.clock.Now(), 0, ""
		}
		if err := s.store.PutSourceState(ctx, st); err != nil {
			return err
		}
	}
	return nil
}

// listedFacts is a listed entry's lifecycle fields as a JSON object, empty ones left out; nil when all are.
func listedFacts(l core.ListedModel) json.RawMessage {
	facts := map[string]string{}
	for k, v := range map[string]string{"status": l.Status, "deprecated_at": l.DeprecatedAt, "retires_at": l.RetiresAt, "successor": l.Successor} {
		if v != "" {
			facts[k] = v
		}
	}
	if len(facts) == 0 {
		return nil
	}
	b, _ := json.Marshal(facts)
	return b
}

// The after-run lock: how long a project's after-run pass waits for another pass of that project, and how often it
// tries. A server source's run and a project's vendors run take different source locks, so they can end at once;
// their steps read and write the same models and inbox items, so a project's passes run one at a time.
var (
	afterRunWait = 10 * time.Minute
	afterRunPoll = 200 * time.Millisecond
)

// lockAfterRun takes project's after-run lock, catalog.after-run:<project>. It is the store's lock, so it holds
// across processes. It tries every afterRunPoll for up to afterRunWait and answers a nil unlock when the wait ran
// out; it answers an error when the lock cannot be taken at all (the context ended, the store failed).
func (s *Service) lockAfterRun(ctx context.Context, project string) (unlock func(), err error) {
	wait := time.NewTimer(afterRunWait)
	defer wait.Stop()
	tick := time.NewTicker(afterRunPoll)
	defer tick.Stop()
	for {
		unlock, ok, err := s.store.TryLock(ctx, "catalog.after-run:"+project)
		switch {
		case err != nil:
			return nil, err
		case ok:
			return unlock, nil
		}
		select {
		case <-tick.C:
		case <-wait.C:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// afterRun runs every after-run step, by order, for each project the run touched: every project for a server
// source, its own for vendors. Each project's steps run under its after-run lock (afterRunProject). A step's error
// is logged, and the others go on.
func (s *Service) afterRun(ctx context.Context, rr *RunResult, project string, opts RunOptions) {
	if len(afterRuns) == 0 {
		return
	}
	projects := []string{project}
	if project == "" {
		var err error
		if projects, err = s.store.ListProjects(ctx); err != nil {
			s.log.Warn("catalog after-run steps skipped: projects not listed", "run", rr.Run.ID, "err", err)
			return
		}
	}
	for _, p := range projects {
		s.afterRunProject(ctx, rr, p, opts)
	}
}

// afterRunProject runs every step, by order, for project p under p's after-run lock. A pass that waited afterRunWait
// goes on without the lock, logged: a run's price items are read from that run only, so a skipped pass would lose
// them. A step's error is logged, and the others go on.
func (s *Service) afterRunProject(ctx context.Context, rr *RunResult, p string, opts RunOptions) {
	unlock, err := s.lockAfterRun(ctx, p)
	switch {
	case err != nil:
		s.log.Warn("catalog after-run steps skipped: the project's after-run lock was not taken", "project", p, "run", rr.Run.ID, "err", err)
		return
	case unlock == nil:
		s.log.Warn("catalog after-run steps go on without the lock: another pass held it too long", "project", p, "run", rr.Run.ID,
			"waited", afterRunWait)
	default:
		defer unlock()
	}
	for _, step := range afterRuns {
		if err := step.f(ctx, s, p, rr, opts); err != nil {
			s.log.Warn("catalog after-run step failed", "step", step.name, "project", p, "run", rr.Run.ID, "err", err)
		}
	}
}

// validateBatch checks what a source translated before anything reads it: identities, names, dates, prices and
// lengths. A batch that fails is a failed run, so a source filters out the rows it cannot use first.
func validateBatch(b *core.SourceBatch) error {
	var problems []string
	add := func(format string, args ...any) {
		if len(problems) < 20 {
			problems = append(problems, fmt.Sprintf(format, args...))
		}
	}
	date := func(subject, field, v string) {
		if v == "" {
			return
		}
		if _, err := time.Parse(time.DateOnly, v); err != nil {
			add("%s: %s must be YYYY-MM-DD, got %q", subject, field, v)
		}
	}
	for i := range b.Models {
		m := &b.Models[i]
		if !core.ValidIdentity(m.ID) {
			add("model %q: the id is not an identity <lab>/<model>", m.ID)
			continue
		}
		m.Lab, m.Name, _ = strings.Cut(m.ID, "/")
		if m.Family != "" && !core.ValidIdentity(m.Family) {
			add("model:%s: family %q is not <lab>/<line>", m.ID, m.Family)
		}
		if m.Status == "" {
			m.Status = "ga"
		}
		if !slices.Contains(modelStatuses, m.Status) {
			add("model:%s: status %q is not ga, preview, deprecated or retired", m.ID, m.Status)
		}
		date("model:"+m.ID, "release_date", m.ReleaseDate)
		if len(m.KnowledgeCutoff) > 10 {
			add("model:%s: knowledge_cutoff %q is not YYYY-MM or YYYY-MM-DD", m.ID, m.KnowledgeCutoff)
		}
		if m.ContextWindow < 0 || m.MaxInput < 0 || m.MaxOutput < 0 {
			add("model:%s: a limit is below 0", m.ID)
		}
	}
	for _, o := range b.Offers {
		subject := "offer:" + o.Provider + "/" + o.ProviderModel
		if !core.ValidName(o.Provider) || !plainID(o.ProviderModel) {
			add("%s: the provider or its id is not valid", subject)
			continue
		}
		if o.ModelID != "" && !core.ValidIdentity(o.ModelID) {
			add("%s: model_id %q is not an identity", subject, o.ModelID)
		}
		if o.Successor != "" && !plainID(o.Successor) {
			add("%s: successor %q is not valid", subject, o.Successor)
		}
		if o.Status != "" && !slices.Contains(modelStatuses, o.Status) {
			add("%s: status %q is not ga, preview, deprecated or retired", subject, o.Status)
		}
		date(subject, "deprecated_at", o.DeprecatedAt)
		date(subject, "retires_at", o.RetiresAt)
		for k, v := range map[string]float64{"input": o.Price.Input, "output": o.Price.Output, "cache_read": o.Price.CacheRead,
			"cache_write": o.Price.CacheWrite, "cache_write_long": o.Price.CacheWriteLong, "reasoning": o.Price.Reasoning, "per_unit": o.Price.PerUnit} {
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
				add("%s: price.%s must be a finite number of at least 0", subject, k)
			}
		}
		if len(o.SourceURL) > maxURLBytes || len(o.Price.SourceURL) > maxURLBytes {
			add("%s: a source URL is longer than %d bytes", subject, maxURLBytes)
		}
	}
	if len(problems) > 0 {
		return core.Errorf(core.ErrInvalid, "the batch is not valid: %s", strings.Join(problems, "; "))
	}
	return nil
}
