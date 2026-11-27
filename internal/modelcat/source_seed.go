// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat/seed"
	"github.com/Ken-Technology/bobr/internal/store"
)

// seedMaxBytes is the most one seed file may hold once gunzipped: the cap of a fetched public catalog.
const seedMaxBytes = maxPublicBody

// seedURL is where a seed batch says it was read: the binary itself.
const seedURL = "embedded:modelsdev.json.gz,litellm.json.gz"

// seedRetryMax is the longest Seed waits after failed seed runs before it tries again.
const seedRetryMax = time.Hour

func init() {
	// The seed runs under modelsdev's lock: it is a snapshot of models.dev and loads only into an empty catalog, so
	// no modelsdev run may fill the catalog between the seed's check and its write.
	registerSource("seed", sourceKind{Public: false, Lock: "modelsdev",
		New: func(s *Service, name string, _ core.CatalogSourceSpec, _ string) (core.SourceReader, error) {
			return seedSource{s: s, name: name}, nil
		}})
}

// seedSource reads the seed the binary embeds (package seed): models.dev's api.json and LiteLLM's model list, as
// `make seed` fetched them when the binary was built. It fetches nothing. Only Seed runs it on its own, and only
// into an empty catalog.
type seedSource struct {
	s    *Service
	name string
}

func (r seedSource) Name() string { return r.name }

// Fetch translates the embedded files into one batch. A catalog that holds a model is not modified: it is never
// seeded again, however the source is run, so a seed older than the catalog never writes over it. It reads the
// catalog under the source's lock, modelsdev's, so two processes never both load the seed, and a modelsdev run
// never writes between the read and the seed's write.
func (r seedSource) Fetch(ctx context.Context, _ core.SourceState) (core.SourceBatch, error) {
	filled, err := r.s.seedFilled(ctx)
	if err != nil {
		return core.SourceBatch{}, err
	}
	if filled {
		return core.SourceBatch{NotModified: true, URL: seedURL}, nil
	}
	return seedBatch(seed.ModelsDev, seed.LiteLLM)
}

// seedBatch is the batch of the two gzipped files: the models.dev parser's batch with the LiteLLM parser's
// folded in (seedFold), each model created by source seed, each price marked as read from models.dev on the day
// `make seed` fetched it (seed.Date). Its SHA-256 is that of the models.dev file followed by the LiteLLM file, as
// embedded.
func seedBatch(modelsDev, liteLLM []byte) (core.SourceBatch, error) {
	md, err := seedGunzip("modelsdev.json.gz", modelsDev)
	if err != nil {
		return core.SourceBatch{}, err
	}
	ll, err := seedGunzip("litellm.json.gz", liteLLM)
	if err != nil {
		return core.SourceBatch{}, err
	}
	mdb, err := modelsDevSource{}.Parse(md)
	if err != nil {
		return core.SourceBatch{}, fmt.Errorf("seed file modelsdev.json.gz: %w", err)
	}
	llb, err := liteLLMSource{}.Parse(ll)
	if err != nil {
		return core.SourceBatch{}, fmt.Errorf("seed file litellm.json.gz: %w", err)
	}
	b := seedFold(mdb, llb)
	where, _ := builtin("modelsdev")
	asOf := strings.TrimSpace(seed.Date)
	for i := range b.Models {
		b.Models[i].Source = "seed"
	}
	for i := range b.Offers {
		if p := &b.Offers[i].Price; !p.IsZero() {
			p.SourceURL, p.AsOf = where.Location, asOf
		}
	}
	sum := sha256.New()
	sum.Write(modelsDev)
	sum.Write(liteLLM)
	b.SHA256, b.URL = hex.EncodeToString(sum.Sum(nil)), seedURL
	return b, nil
}

// seedGunzip gunzips one embedded file, refusing one over seedMaxBytes.
func seedGunzip(name string, gz []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, core.Errorf(core.ErrInvalid, "seed file %s is not gzip: %v", name, err)
	}
	defer zr.Close()
	data, err := io.ReadAll(io.LimitReader(zr, seedMaxBytes+1))
	if err != nil {
		return nil, core.Errorf(core.ErrInvalid, "seed file %s does not gunzip: %v", name, err)
	}
	if len(data) > seedMaxBytes {
		return nil, core.Errorf(core.ErrInvalid, "seed file %s is over %d MB", name, seedMaxBytes>>20)
	}
	return data, nil
}

// seedFold is the models.dev batch with the LiteLLM batch folded in. AttachOnly is one flag for a whole batch, and
// the seed's batch creates identities, so the LiteLLM part only attaches facts here: each LiteLLM offer whose
// provider and provider id are exactly a models.dev offer's fills that offer's empty fields, the ones an
// attach-only LiteLLM run fills on a stored offer (never its price, link, capabilities or source link). Any other
// LiteLLM offer is dropped: the LiteLLM part creates and links nothing.
func seedFold(md, ll core.SourceBatch) core.SourceBatch {
	at := make(map[string]int, len(md.Offers))
	for i, o := range md.Offers {
		if _, ok := at[o.Provider+"/"+o.ProviderModel]; !ok {
			at[o.Provider+"/"+o.ProviderModel] = i
		}
	}
	for _, l := range ll.Offers {
		i, ok := at[l.Provider+"/"+l.ProviderModel]
		if !ok {
			continue
		}
		o := &md.Offers[i]
		o.ContextWindow = cmp.Or(o.ContextWindow, l.ContextWindow)
		o.MaxOutput = cmp.Or(o.MaxOutput, l.MaxOutput)
		o.Quantization = cmp.Or(o.Quantization, l.Quantization)
		o.Status = cmp.Or(o.Status, l.Status)
		o.DeprecatedAt = cmp.Or(o.DeprecatedAt, l.DeprecatedAt)
		o.RetiresAt = cmp.Or(o.RetiresAt, l.RetiresAt)
		o.Successor = cmp.Or(o.Successor, l.Successor)
	}
	md.AttachOnly = false
	return md
}

// seedFilled reports whether the catalog holds any model.
func (s *Service) seedFilled(ctx context.Context) (bool, error) {
	models, _, err := s.store.ListCatalogModels(ctx, core.CatalogQuery{Limit: 1})
	return len(models) > 0, err
}

// Seed loads the embedded seed as source seed when the catalog has no model; otherwise it does nothing. It runs
// the seed as a server source with the guards skipped: the seed is the binary's own snapshot, checked by
// TestSeedParses when it was made, and loads only into an empty catalog, where the price guard would refuse the
// whole seed over one upstream price outside its range. The after-run steps still run, with p as the prober. It
// fetches nothing, so BOBR_CATALOG_OFFLINE does not matter. With no project yet, or the seed source turned off,
// it does nothing. A run another process holds (the seed's, or a modelsdev run's) is not an error; a run that
// fails is, so the job logs it. After n failed runs in a row, Seed waits seedRetry(n) from the last one's start
// before it runs the seed again.
func (s *Service) Seed(ctx context.Context, p core.Prober) error {
	filled, err := s.seedFilled(ctx)
	switch {
	case errors.Is(err, store.ErrNotBuilt):
		s.log.Debug("catalog seed: the catalog store is not built yet")
		return nil
	case err != nil:
		return err
	case filled:
		return nil
	}
	spec, _, err := s.sourceSpec(ctx, "seed")
	switch {
	case errors.Is(err, core.ErrNotFound) && s.cfg.CatalogAdminProject == "":
		s.log.Debug("catalog seed: no project exists yet; the seed waits for the next round")
		return nil
	case err != nil:
		return err
	case spec.Enabled != nil && !*spec.Enabled:
		s.log.Debug("catalog seed: the seed source is turned off")
		return nil
	}
	if wait, err := s.seedWait(ctx, stateName("seed", spec, "")); err != nil || wait {
		return err
	}
	rr, err := s.Run(ctx, "seed", "", RunOptions{SkipGuards: true, Prober: p})
	switch {
	case errors.Is(err, ErrRunning):
		return nil
	case err != nil:
		return err
	case rr.Run.Status == "failed":
		return fmt.Errorf("catalog seed run %d failed: %s", rr.Run.ID, rr.Run.Error)
	}
	return nil
}

// seedRetry is how long Seed waits after failures failed seed runs in a row: 2 minutes after one, doubled after
// each more, at most seedRetryMax.
func seedRetry(failures int) time.Duration {
	return min(time.Minute<<min(failures, 6), seedRetryMax)
}

// seedWait reports whether the seed's last runs failed and its retry wait has not passed since the last one started.
func (s *Service) seedWait(ctx context.Context, state string) (bool, error) {
	st, err := s.store.GetSourceState(ctx, state)
	if err != nil || st.Failures == 0 || st.LastRun == 0 {
		return false, err
	}
	last, err := s.store.GetRun(ctx, st.LastRun)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return false, nil
	case err != nil:
		return false, err
	}
	if s.clock.Now().Before(last.StartedAt.Add(seedRetry(st.Failures))) {
		s.log.Debug("catalog seed: waits after failed runs", "failures", st.Failures, "last_run", last.ID)
		return true, nil
	}
	return false, nil
}
