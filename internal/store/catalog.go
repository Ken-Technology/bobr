// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Sources, runs, the shared catalog, listings and review items.

const (
	sourceStateColumns  = `name, etag, last_modified, last_run, last_ok_run, last_ok_at, failures, last_error`
	runColumns          = `id, source, project, started_at, finished_at, status, payload_sha256, counts, error`
	catalogModelColumns = `id, lab, name, family, COALESCE(to_char(release_date, 'YYYY-MM-DD'), ''), knowledge_cutoff, status,
		open_weights, input_modalities, output_modalities, context_window, max_input, max_output, facts, source,
		first_seen_run, last_seen_run, updated_run`
	offerColumns = `provider, provider_model, model_id, linked_by, price, context_window, max_output, capabilities, quantization,
		status, COALESCE(to_char(deprecated_at, 'YYYY-MM-DD'), ''), COALESCE(to_char(retires_at, 'YYYY-MM-DD'), ''), successor,
		source_url, fetched_at, first_seen_run, last_seen_run`
	listingColumns = `project, vendor, vendor_model, base_id, model_id, matched_by, facts, first_seen, last_seen, missed,
		gone_since, gone_reason`
	reviewColumns = `id, project, kind, subject, details, status, opened_at, resolved_at, resolved_by, reason`
)

// catalogPage is the page size of a catalog list: 0 means 50, at most 500.
func catalogPage(limit int) int {
	switch {
	case limit <= 0:
		return 50
	case limit > 500:
		return 500
	}
	return limit
}

// jsonObject is raw as a JSON object for a jsonb column: nil and null are {}.
func jsonObject(raw json.RawMessage) []byte {
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return []byte(`{}`)
	}
	return raw
}

// readObject is a jsonb object as read back: {} is nil, so an empty object and a missing one are the same.
func readObject(raw []byte) json.RawMessage {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "{}" || string(raw) == "null" {
		return nil
	}
	return json.RawMessage(raw)
}

// canonObject re-marshals a JSON object so its keys are sorted and its spacing is compact; {} and null are nil.
func canonObject(raw json.RawMessage) json.RawMessage {
	raw = readObject(raw)
	if raw == nil {
		return nil
	}
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		return raw
	}
	if len(v) == 0 {
		return nil
	}
	out, err := json.Marshal(v)
	if err != nil {
		return raw
	}
	return out
}

func timeOrZero(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.UTC()
}

func timeOrNull(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func scanSourceState(row pgx.Row) (core.SourceState, error) {
	var st core.SourceState
	var okAt *time.Time
	err := row.Scan(&st.Name, &st.ETag, &st.LastModified, &st.LastRun, &st.LastOKRun, &okAt, &st.Failures, &st.LastError)
	st.LastOKAt = timeOrZero(okAt)
	return st, err
}

// GetSourceState returns a source's fetch state; a source never run answers SourceState{Name: name}.
func (s *PG) GetSourceState(ctx context.Context, name string) (core.SourceState, error) {
	st, err := scanSourceState(s.pool.QueryRow(ctx, `SELECT `+sourceStateColumns+` FROM catalog_source_state WHERE name = $1`, name))
	if errors.Is(err, pgx.ErrNoRows) {
		return core.SourceState{Name: name}, nil
	}
	return st, err
}

// PutSourceState writes every column of a source's fetch state.
func (s *PG) PutSourceState(ctx context.Context, st core.SourceState) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO catalog_source_state (`+sourceStateColumns+`) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (name) DO UPDATE SET etag = EXCLUDED.etag, last_modified = EXCLUDED.last_modified, last_run = EXCLUDED.last_run,
		last_ok_run = EXCLUDED.last_ok_run, last_ok_at = EXCLUDED.last_ok_at, failures = EXCLUDED.failures, last_error = EXCLUDED.last_error`,
		st.Name, st.ETag, st.LastModified, st.LastRun, st.LastOKRun, timeOrNull(st.LastOKAt), st.Failures, st.LastError)
	return err
}

func scanRun(row pgx.Row) (core.CatalogRun, error) {
	var r core.CatalogRun
	var finished *time.Time
	var counts []byte
	if err := row.Scan(&r.ID, &r.Source, &r.Project, &r.StartedAt, &finished, &r.Status, &r.PayloadSHA256, &counts, &r.Error); err != nil {
		return r, err
	}
	r.StartedAt, r.FinishedAt = r.StartedAt.UTC(), timeOrZero(finished)
	if err := json.Unmarshal(counts, &r.Counts); err != nil {
		return r, fmt.Errorf("catalog run %d: counts: %w", r.ID, err)
	}
	if len(r.Counts) == 0 {
		r.Counts = nil
	}
	return r, nil
}

// StartRun stores a run with status running and returns it with its id.
func (s *PG) StartRun(ctx context.Context, source, project string, at time.Time) (core.CatalogRun, error) {
	return scanRun(s.pool.QueryRow(ctx, `INSERT INTO catalog_runs (source, project, started_at, status) VALUES ($1, $2, $3, 'running')
		RETURNING `+runColumns, source, project, at))
}

// FinishRun writes a run's end: finished_at, status, payload_sha256, counts and error.
func (s *PG) FinishRun(ctx context.Context, run core.CatalogRun) error {
	counts, err := json.Marshal(run.Counts)
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE catalog_runs SET finished_at = $2, status = $3, payload_sha256 = $4, counts = $5, error = $6
		WHERE id = $1`, run.ID, timeOrNull(run.FinishedAt), run.Status, run.PayloadSHA256, jsonObject(counts), run.Error)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return core.Errorf(core.ErrNotFound, "catalog run %d does not exist", run.ID)
	}
	return nil
}

// ListRuns returns server runs and the project's, of one source when source is set, newest first.
func (s *PG) ListRuns(ctx context.Context, source, project string, beforeID int64, limit int) ([]core.CatalogRun, error) {
	rows, _ := s.pool.Query(ctx, `SELECT `+runColumns+` FROM catalog_runs
		WHERE ($1 = '' OR source = $1) AND project IN ('', $2) AND ($3 <= 0 OR id < $3)
		ORDER BY id DESC LIMIT $4`, source, project, beforeID, catalogPage(limit))
	runs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.CatalogRun, error) { return scanRun(row) })
	if err != nil {
		return nil, err
	}
	if runs == nil {
		runs = []core.CatalogRun{}
	}
	return runs, nil
}

// GetRun returns one run.
func (s *PG) GetRun(ctx context.Context, id int64) (core.CatalogRun, error) {
	r, err := scanRun(s.pool.QueryRow(ctx, `SELECT `+runColumns+` FROM catalog_runs WHERE id = $1`, id))
	if err != nil {
		return core.CatalogRun{}, pgError(err, fmt.Sprintf("catalog run %d does not exist", id), "")
	}
	return r, nil
}

// OldestProject returns the project created first.
func (s *PG) OldestProject(ctx context.Context) (string, error) {
	var name string
	err := s.pool.QueryRow(ctx, `SELECT name FROM projects ORDER BY created_at, name COLLATE "C" LIMIT 1`).Scan(&name)
	if err != nil {
		return "", pgError(err, "no project exists", "")
	}
	return name, nil
}

func scanCatalogModel(row pgx.Row) (core.CatalogModel, error) {
	var m core.CatalogModel
	var facts []byte
	err := row.Scan(&m.ID, &m.Lab, &m.Name, &m.Family, &m.ReleaseDate, &m.KnowledgeCutoff, &m.Status, &m.OpenWeights,
		&m.InputModalities, &m.OutputModalities, &m.ContextWindow, &m.MaxInput, &m.MaxOutput, &facts, &m.Source,
		&m.FirstSeenRun, &m.LastSeenRun, &m.UpdatedRun)
	m.Facts = readObject(facts)
	if len(m.InputModalities) == 0 {
		m.InputModalities = nil
	}
	if len(m.OutputModalities) == 0 {
		m.OutputModalities = nil
	}
	return m, err
}

func scanOffer(row pgx.Row) (core.Offer, error) {
	var o core.Offer
	var price, caps []byte
	err := row.Scan(&o.Provider, &o.ProviderModel, &o.ModelID, &o.LinkedBy, &price, &o.ContextWindow, &o.MaxOutput, &caps,
		&o.Quantization, &o.Status, &o.DeprecatedAt, &o.RetiresAt, &o.Successor, &o.SourceURL, &o.FetchedAt,
		&o.FirstSeenRun, &o.LastSeenRun)
	if err != nil {
		return o, err
	}
	o.FetchedAt = o.FetchedAt.UTC()
	if err := json.Unmarshal(price, &o.Price); err != nil {
		return o, fmt.Errorf("offer %s/%s: price: %w", o.Provider, o.ProviderModel, err)
	}
	if err := json.Unmarshal(caps, &o.Capabilities); err != nil {
		return o, fmt.Errorf("offer %s/%s: capabilities: %w", o.Provider, o.ProviderModel, err)
	}
	return o, nil
}

// GetCatalogModel returns one identity.
func (s *PG) GetCatalogModel(ctx context.Context, id string) (core.CatalogModel, error) {
	m, err := scanCatalogModel(s.pool.QueryRow(ctx, `SELECT `+catalogModelColumns+` FROM catalog_models WHERE id = $1`, id))
	if err != nil {
		return core.CatalogModel{}, pgError(err, fmt.Sprintf("catalog model %s does not exist", id), "")
	}
	return m, nil
}

// likePattern is q as an ILIKE pattern that matches it as a substring: %, _ and \ in it match themselves.
func likePattern(q string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q) + "%"
}

// ListCatalogModels searches identities by id; next is the page's last id when the page is full, else "".
func (s *PG) ListCatalogModels(ctx context.Context, q core.CatalogQuery) (models []core.CatalogModel, next string, err error) {
	limit := catalogPage(q.Limit)
	pattern := ""
	if q.Q != "" {
		pattern = likePattern(q.Q)
	}
	rows, _ := s.pool.Query(ctx, `SELECT `+catalogModelColumns+` FROM catalog_models m
		WHERE ($1 = '' OR m.id ILIKE $1 ESCAPE '\' OR m.name ILIKE $1 ESCAPE '\')
		  AND ($2 = '' OR m.lab = $2) AND ($3 = '' OR m.family = $3) AND ($4 = '' OR m.status = $4)
		  AND ($5 = '' OR EXISTS (SELECT 1 FROM catalog_offers o WHERE o.provider = $5 AND o.model_id = m.id))
		  AND ($6 = '' OR m.id COLLATE "C" > $6)
		ORDER BY m.id COLLATE "C" LIMIT $7`, pattern, q.Lab, q.Family, q.Status, q.Provider, q.Cursor, limit)
	models, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.CatalogModel, error) { return scanCatalogModel(row) })
	if err != nil {
		return nil, "", err
	}
	if models == nil {
		models = []core.CatalogModel{}
	}
	if len(models) == limit {
		next = models[len(models)-1].ID
	}
	return models, next, nil
}

// FamilyMembers returns a catalog family's identities, oldest release first, then by id.
func (s *PG) FamilyMembers(ctx context.Context, family string) ([]core.CatalogModel, error) {
	rows, _ := s.pool.Query(ctx, `SELECT `+catalogModelColumns+` FROM catalog_models WHERE family = $1
		ORDER BY release_date ASC NULLS FIRST, id COLLATE "C"`, family)
	models, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.CatalogModel, error) { return scanCatalogModel(row) })
	if err != nil {
		return nil, err
	}
	if models == nil {
		models = []core.CatalogModel{}
	}
	return models, nil
}

// OffersFor returns the offers of a provider, of an identity, or of both, by provider, then provider id.
func (s *PG) OffersFor(ctx context.Context, provider, modelID string) ([]core.Offer, error) {
	if provider == "" && modelID == "" {
		return nil, core.Errorf(core.ErrInvalid, "OffersFor needs a provider or a model")
	}
	rows, _ := s.pool.Query(ctx, `SELECT `+offerColumns+` FROM catalog_offers
		WHERE ($1 = '' OR provider = $1) AND ($2 = '' OR model_id = $2)
		ORDER BY provider COLLATE "C", provider_model COLLATE "C"`, provider, modelID)
	offers, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.Offer, error) { return scanOffer(row) })
	if err != nil {
		return nil, err
	}
	if offers == nil {
		offers = []core.Offer{}
	}
	return offers, nil
}

// linkRank orders the sources of an offer's link: the higher one wins.
func linkRank(linkedBy string) int {
	switch linkedBy {
	case "person":
		return 4
	case "file":
		return 3
	case "modelsdev":
		return 2
	case "vendor":
		return 1
	}
	return 0
}

// Outranked reports whether a batch's offer next ranks below the stored offer's link: a write of next then keeps
// the stored link and price and only fills what is empty there, as an attach-only source does.
func Outranked(stored, next core.Offer) bool {
	return stored.ModelID != "" && linkRank(stored.LinkedBy) > linkRank(next.LinkedBy)
}

// KeepsPrice reports whether a write of batch b's offer o keeps the price of stored, the stored offer of o's key.
// An attach-only batch keeps it, except where it prices the offers of its own provider (b.PriceProvider, OpenRouter's
// own offers): there it writes o's price, marked source listing, when o has one and no catalog file or person linked
// stored. Another batch keeps it when the stored link outranks o's, or when the stored price is such a listing price
// and o ranks below a catalog file, so models.dev and OpenRouter do not flip it back and forth.
func KeepsPrice(b core.SourceBatch, stored, o core.Offer) bool {
	if b.AttachOnly {
		writes := b.PriceProvider != "" && o.Provider == b.PriceProvider && !o.Price.IsZero() && linkRank(stored.LinkedBy) < linkRank("file")
		return !writes
	}
	return Outranked(stored, o) || stored.Price.Source == "listing" && linkRank(o.LinkedBy) < linkRank("file")
}

// offerKey is an offer's subject without its prefix: "<provider>/<provider_model>".
func offerKey(o core.Offer) string { return o.Provider + "/" + o.ProviderModel }

// The JSON keys a diff compares. A model's id, lab, name, source and runs, and an offer's provider, provider
// id, fetch time and runs, are not facts a source changes.
var (
	modelDiffKeys = []string{"family", "release_date", "knowledge_cutoff", "status", "open_weights", "input_modalities",
		"output_modalities", "context_window", "max_input", "max_output", "facts"}
	offerDiffKeys = []string{"model_id", "linked_by", "context_window", "max_output", "capabilities", "quantization", "status",
		"deprecated_at", "retires_at", "successor", "source_url"}
)

// jsonFields marshals v and returns its top-level keys.
func jsonFields(v any) (map[string]json.RawMessage, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]json.RawMessage
	err = json.Unmarshal(b, &m)
	return m, err
}

var jsonNull = json.RawMessage("null")

// fieldOr is m[k], or null when m has no key k (an empty value the JSON left out).
func fieldOr(m map[string]json.RawMessage, k string) json.RawMessage {
	if v, ok := m[k]; ok {
		return v
	}
	return jsonNull
}

// diffFields appends one change per key whose JSON value differs between before and after, the field named
// prefix + key.
func diffFields(out []core.CatalogChange, runID int64, subject, prefix string, keys []string, before, after map[string]json.RawMessage) []core.CatalogChange {
	for _, k := range keys {
		b, a := fieldOr(before, k), fieldOr(after, k)
		if !bytes.Equal(b, a) {
			out = append(out, core.CatalogChange{RunID: runID, Subject: subject, Field: prefix + k, Before: b, After: a})
		}
	}
	return out
}

// unionKeys is the sorted keys of both maps.
func unionKeys(a, b map[string]json.RawMessage) []string {
	var keys []string
	for k := range a {
		keys = append(keys, k)
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	return keys
}

// diffModel appends the changes from stored to next.
func diffModel(out []core.CatalogChange, runID int64, stored, next core.CatalogModel) ([]core.CatalogChange, error) {
	before, err := jsonFields(stored)
	if err != nil {
		return out, err
	}
	after, err := jsonFields(next)
	if err != nil {
		return out, err
	}
	return diffFields(out, runID, "model:"+next.ID, "", modelDiffKeys, before, after), nil
}

// diffOffer appends the changes from stored to next, the price compared key by key.
func diffOffer(out []core.CatalogChange, runID int64, stored, next core.Offer) ([]core.CatalogChange, error) {
	subject := "offer:" + offerKey(next)
	before, err := jsonFields(stored.Price)
	if err != nil {
		return out, err
	}
	after, err := jsonFields(next.Price)
	if err != nil {
		return out, err
	}
	out = diffFields(out, runID, subject, "price.", unionKeys(before, after), before, after)
	if before, err = jsonFields(stored); err != nil {
		return out, err
	}
	if after, err = jsonFields(next); err != nil {
		return out, err
	}
	return diffFields(out, runID, subject, "", offerDiffKeys, before, after), nil
}

// created is the change of a row a run creates.
func created(runID int64, subject string, row any) (core.CatalogChange, error) {
	b, err := json.Marshal(row)
	return core.CatalogChange{RunID: runID, Subject: subject, Field: "*", Before: jsonNull, After: b}, err
}

// resolveLink decides an offer's link when a stored offer and a batch's offer name one: the higher linked_by
// wins, the batch's on a tie. It returns the link to keep and, when two different linked_by name two
// identities, the conflict.
func resolveLink(stored, next core.Offer) (modelID, linkedBy string, conflict *core.ReviewItem, err error) {
	switch {
	case next.ModelID == "" || (stored.ModelID == next.ModelID && linkRank(stored.LinkedBy) > linkRank(next.LinkedBy)):
		if stored.ModelID == "" {
			return next.ModelID, next.LinkedBy, nil, nil
		}
		return stored.ModelID, stored.LinkedBy, nil, nil
	case stored.ModelID == "" || stored.ModelID == next.ModelID || stored.LinkedBy == next.LinkedBy:
		return next.ModelID, next.LinkedBy, nil, nil
	}
	kept, refused := next, stored
	if linkRank(stored.LinkedBy) > linkRank(next.LinkedBy) {
		kept, refused = stored, next
	}
	details, err := json.Marshal(map[string]string{"kept": kept.ModelID, "kept_by": kept.LinkedBy,
		"refused": refused.ModelID, "refused_by": refused.LinkedBy})
	if err != nil {
		return "", "", nil, err
	}
	return kept.ModelID, kept.LinkedBy, &core.ReviewItem{Kind: "conflict", Subject: "offer:" + offerKey(next), Details: details}, nil
}

// attachModel fills the empty fields of stored that an attach-only source may fill.
func attachModel(stored, b core.CatalogModel) core.CatalogModel {
	next := stored
	next.ReleaseDate = cmp.Or(next.ReleaseDate, b.ReleaseDate)
	next.KnowledgeCutoff = cmp.Or(next.KnowledgeCutoff, b.KnowledgeCutoff)
	next.ContextWindow = cmp.Or(next.ContextWindow, b.ContextWindow)
	next.MaxInput = cmp.Or(next.MaxInput, b.MaxInput)
	next.MaxOutput = cmp.Or(next.MaxOutput, b.MaxOutput)
	return next
}

// attachOffer fills the empty fields of stored that an attach-only source may fill: never the price, the
// link or the capabilities.
func attachOffer(stored, b core.Offer) core.Offer {
	next := stored
	next.ContextWindow = cmp.Or(next.ContextWindow, b.ContextWindow)
	next.MaxOutput = cmp.Or(next.MaxOutput, b.MaxOutput)
	next.Quantization = cmp.Or(next.Quantization, b.Quantization)
	next.Status = cmp.Or(next.Status, b.Status)
	next.DeprecatedAt = cmp.Or(next.DeprecatedAt, b.DeprecatedAt)
	next.RetiresAt = cmp.Or(next.RetiresAt, b.RetiresAt)
	next.Successor = cmp.Or(next.Successor, b.Successor)
	return next
}

// ApplyBatch diffs b against the stored rows and calls check with the diff, inside one transaction that holds
// the catalog's write lock, so two sources never write the catalog at once. A non-nil error from check rolls
// back and is returned with the diff. Then it upserts the batch's rows. Nothing is ever deleted.
func (s *PG) ApplyBatch(ctx context.Context, run core.CatalogRun, b core.SourceBatch, check func(core.CatalogDiff) error) (core.CatalogDiff, error) {
	diff := core.CatalogDiff{Changes: []core.CatalogChange{}}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return diff, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('bobr.lock'), hashtext('catalog.write'))`); err != nil {
		return diff, err
	}

	// The batch's rows, the first of each id kept.
	var models []core.CatalogModel
	seenModel := map[string]bool{}
	for _, m := range b.Models {
		if !seenModel[m.ID] {
			seenModel[m.ID] = true
			m.Facts = canonObject(m.Facts)
			models = append(models, m)
		}
	}
	var offers []core.Offer
	seenOffer := map[string]bool{}
	for _, o := range b.Offers {
		if !seenOffer[offerKey(o)] {
			seenOffer[offerKey(o)] = true
			offers = append(offers, o)
		}
	}

	// The stored rows the batch names.
	ids := make([]string, len(models))
	for i, m := range models {
		ids[i] = m.ID
	}
	rows, _ := tx.Query(ctx, `SELECT `+catalogModelColumns+` FROM catalog_models WHERE id = ANY($1)`, ids)
	storedModels := map[string]core.CatalogModel{}
	if _, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (struct{}, error) {
		m, err := scanCatalogModel(row)
		m.Facts = canonObject(m.Facts)
		storedModels[m.ID] = m
		return struct{}{}, err
	}); err != nil {
		return diff, err
	}
	providers, providerModels := make([]string, len(offers)), make([]string, len(offers))
	for i, o := range offers {
		providers[i], providerModels[i] = o.Provider, o.ProviderModel
	}
	rows, _ = tx.Query(ctx, `SELECT `+offerColumns+` FROM catalog_offers
		WHERE (provider, provider_model) IN (SELECT * FROM unnest($1::text[], $2::text[]))`, providers, providerModels)
	storedOffers := map[string]core.Offer{}
	if _, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (struct{}, error) {
		o, err := scanOffer(row)
		storedOffers[offerKey(o)] = o
		return struct{}{}, err
	}); err != nil {
		return diff, err
	}
	var lastOK int64
	if err := tx.QueryRow(ctx, `SELECT last_ok_run FROM catalog_source_state WHERE name = $1`, run.Source).Scan(&lastOK); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return diff, err
	}

	// The diff, and the rows to write: each with whether it is new or changed.
	type modelWrite struct {
		m       core.CatalogModel
		isNew   bool
		changed bool
	}
	var modelWrites []modelWrite
	var offerWrites []core.Offer
	for _, m := range models {
		stored, ok := storedModels[m.ID]
		switch {
		case !ok && b.AttachOnly:
			diff.Unattached++
			continue
		case !ok:
			m.FirstSeenRun, m.LastSeenRun, m.UpdatedRun = run.ID, run.ID, run.ID
			ch, err := created(run.ID, "model:"+m.ID, m)
			if err != nil {
				return diff, err
			}
			diff.Changes = append(diff.Changes, ch)
			modelWrites = append(modelWrites, modelWrite{m: m, isNew: true})
			continue
		case b.AttachOnly:
			m = attachModel(stored, m)
		default:
			m.Source, m.FirstSeenRun, m.UpdatedRun = stored.Source, stored.FirstSeenRun, stored.UpdatedRun
		}
		n := len(diff.Changes)
		if diff.Changes, err = diffModel(diff.Changes, run.ID, stored, m); err != nil {
			return diff, err
		}
		modelWrites = append(modelWrites, modelWrite{m: m, changed: len(diff.Changes) > n})
	}
	for _, o := range offers {
		stored, ok := storedOffers[offerKey(o)]
		switch {
		case !ok && b.AttachOnly:
			diff.Unattached++
			continue
		case !ok:
			o.FirstSeenRun, o.LastSeenRun, o.FetchedAt = run.ID, run.ID, time.Now().UTC()
			ch, err := created(run.ID, "offer:"+offerKey(o), o)
			if err != nil {
				return diff, err
			}
			diff.Changes = append(diff.Changes, ch)
			offerWrites = append(offerWrites, o)
			continue
		case b.AttachOnly:
			keep, price := KeepsPrice(b, stored, o), o.Price
			o = attachOffer(stored, o)
			if !keep {
				o.Price = price
				o.Price.Source = "listing"
			}
		default:
			keep := KeepsPrice(b, stored, o)
			modelID, linkedBy, conflict, err := resolveLink(stored, o)
			if err != nil {
				return diff, err
			}
			if conflict != nil {
				diff.Conflicts = append(diff.Conflicts, *conflict)
			}
			if Outranked(stored, o) {
				// A source that ranks below the stored link only fills what is empty there, as an attach-only
				// one does: a public price never replaces a person's or a catalog file's.
				o = attachOffer(stored, o)
			} else {
				if linkRank(o.LinkedBy) < linkRank("file") {
					// A public source keeps the facts it leaves empty: models.dev gives no retire date, so it
					// never clears the one LiteLLM filled. A catalog file's offer is what the file says.
					o = attachOffer(o, stored)
				}
				o.ModelID, o.LinkedBy, o.FirstSeenRun = modelID, linkedBy, stored.FirstSeenRun
				if keep {
					o.Price = stored.Price // OpenRouter's listing price, which only a catalog file or a person replaces
				}
			}
		}
		if diff.Changes, err = diffOffer(diff.Changes, run.ID, stored, o); err != nil {
			return diff, err
		}
		offerWrites = append(offerWrites, o)
	}
	slices.SortStableFunc(diff.Changes, func(x, y core.CatalogChange) int {
		return cmp.Or(strings.Compare(x.Subject, y.Subject), strings.Compare(x.Field, y.Field))
	})

	// Missing: the rows the source's last good run saw that this batch does not name.
	if lastOK > 0 {
		rows, _ := tx.Query(ctx, `SELECT id FROM catalog_models WHERE last_seen_run = $1 AND NOT (id = ANY($2)) ORDER BY id COLLATE "C"`, lastOK, ids)
		missingModels, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return diff, err
		}
		for _, id := range missingModels {
			diff.Missing = append(diff.Missing, "model:"+id)
		}
		rows, _ = tx.Query(ctx, `SELECT provider || '/' || provider_model FROM catalog_offers WHERE last_seen_run = $1
			AND (provider, provider_model) NOT IN (SELECT * FROM unnest($2::text[], $3::text[]))
			ORDER BY provider COLLATE "C", provider_model COLLATE "C"`, lastOK, providers, providerModels)
		missingOffers, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return diff, err
		}
		for _, k := range missingOffers {
			diff.Missing = append(diff.Missing, "offer:"+k)
		}
	}
	if check != nil {
		if err := check(diff); err != nil {
			return diff, err
		}
	}

	batch := &pgx.Batch{}
	for _, w := range modelWrites {
		m := w.m
		updated := m.UpdatedRun
		if w.isNew || w.changed {
			updated = run.ID
		}
		batch.Queue(`INSERT INTO catalog_models (id, lab, name, family, release_date, knowledge_cutoff, status, open_weights,
			input_modalities, output_modalities, context_window, max_input, max_output, facts, source, first_seen_run,
			last_seen_run, updated_run)
			VALUES ($1, $2, $3, $4, NULLIF($5, '')::date, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $16, $17)
			ON CONFLICT (id) DO UPDATE SET family = EXCLUDED.family, release_date = EXCLUDED.release_date,
			knowledge_cutoff = EXCLUDED.knowledge_cutoff, status = EXCLUDED.status, open_weights = EXCLUDED.open_weights,
			input_modalities = EXCLUDED.input_modalities, output_modalities = EXCLUDED.output_modalities,
			context_window = EXCLUDED.context_window, max_input = EXCLUDED.max_input, max_output = EXCLUDED.max_output,
			facts = EXCLUDED.facts, last_seen_run = $16, updated_run = EXCLUDED.updated_run`,
			m.ID, m.Lab, m.Name, m.Family, m.ReleaseDate, m.KnowledgeCutoff, m.Status, m.OpenWeights,
			nonNil(m.InputModalities), nonNil(m.OutputModalities), m.ContextWindow, m.MaxInput, m.MaxOutput,
			jsonObject(m.Facts), m.Source, run.ID, updated)
	}
	for _, o := range offerWrites {
		price, err := json.Marshal(o.Price)
		if err != nil {
			return diff, err
		}
		caps, err := json.Marshal(o.Capabilities)
		if err != nil {
			return diff, err
		}
		batch.Queue(`INSERT INTO catalog_offers (provider, provider_model, model_id, linked_by, price, context_window, max_output,
			capabilities, quantization, status, deprecated_at, retires_at, successor, source_url, fetched_at, first_seen_run,
			last_seen_run)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NULLIF($11, '')::date, NULLIF($12, '')::date, $13, $14, now(), $15, $15)
			ON CONFLICT (provider, provider_model) DO UPDATE SET model_id = EXCLUDED.model_id, linked_by = EXCLUDED.linked_by,
			price = EXCLUDED.price, context_window = EXCLUDED.context_window, max_output = EXCLUDED.max_output,
			capabilities = EXCLUDED.capabilities, quantization = EXCLUDED.quantization, status = EXCLUDED.status,
			deprecated_at = EXCLUDED.deprecated_at, retires_at = EXCLUDED.retires_at, successor = EXCLUDED.successor,
			source_url = EXCLUDED.source_url, fetched_at = now(), last_seen_run = $15`,
			o.Provider, o.ProviderModel, o.ModelID, o.LinkedBy, price, o.ContextWindow, o.MaxOutput, caps, o.Quantization,
			o.Status, o.DeprecatedAt, o.RetiresAt, o.Successor, o.SourceURL, run.ID)
	}
	if batch.Len() > 0 {
		if err := tx.SendBatch(ctx, batch).Close(); err != nil {
			return diff, err
		}
	}
	return diff, tx.Commit(ctx)
}

// nonNil is s, or an empty slice for a text[] column that takes no null.
func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func scanListing(row pgx.Row) (core.Listing, error) {
	var l core.Listing
	var facts []byte
	var gone *time.Time
	err := row.Scan(&l.Project, &l.Vendor, &l.VendorModel, &l.BaseID, &l.ModelID, &l.MatchedBy, &facts, &l.FirstSeen,
		&l.LastSeen, &l.Missed, &gone, &l.GoneReason)
	l.Facts = readObject(facts)
	l.FirstSeen, l.LastSeen, l.GoneSince = l.FirstSeen.UTC(), l.LastSeen.UTC(), timeOrZero(gone)
	return l, err
}

// PutListings stores what one vendor of a project lists now. Every other id of that vendor counts one more
// list that left it out; one left out twice in a row is marked gone, reason listing, and returned. That replaces
// a ledger mark, which keeps its time: the vendor no longer lists the id, so only a list that has it again clears
// it. An id listed again that a listing had marked gone is back.
func (s *PG) PutListings(ctx context.Context, project, vendor string, listed []core.Listing, at time.Time) (gone []core.Listing, err error) {
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		batch := &pgx.Batch{}
		ids := make([]string, 0, len(listed))
		for _, l := range listed {
			ids = append(ids, l.VendorModel)
			batch.Queue(`INSERT INTO vendor_listings (project, vendor, vendor_model, base_id, model_id, matched_by, facts,
				first_seen, last_seen, missed, gone_reason)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8, 0, '')
				ON CONFLICT (project, vendor, vendor_model) DO UPDATE SET base_id = EXCLUDED.base_id,
				model_id = EXCLUDED.model_id, matched_by = EXCLUDED.matched_by, facts = EXCLUDED.facts,
				last_seen = EXCLUDED.last_seen, missed = 0,
				gone_since = CASE WHEN vendor_listings.gone_reason = 'listing' THEN NULL ELSE vendor_listings.gone_since END,
				gone_reason = CASE WHEN vendor_listings.gone_reason = 'listing' THEN '' ELSE vendor_listings.gone_reason END`,
				project, vendor, l.VendorModel, l.BaseID, l.ModelID, l.MatchedBy, jsonObject(l.Facts), at)
		}
		batch.Queue(`UPDATE vendor_listings SET missed = missed + 1 WHERE project = $1 AND vendor = $2 AND NOT (vendor_model = ANY($3))`,
			project, vendor, ids)
		if err := tx.SendBatch(ctx, batch).Close(); err != nil {
			return err
		}
		rows, _ := tx.Query(ctx, `UPDATE vendor_listings SET gone_since = COALESCE(gone_since, $4), gone_reason = 'listing'
			WHERE project = $1 AND vendor = $2 AND NOT (vendor_model = ANY($3)) AND missed >= 2
			  AND (gone_since IS NULL OR gone_reason = 'ledger')
			RETURNING `+listingColumns, project, vendor, ids, at)
		var err error
		gone, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.Listing, error) { return scanListing(row) })
		return err
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(gone, func(a, b core.Listing) int { return strings.Compare(a.VendorModel, b.VendorModel) })
	return gone, nil
}

// ListListings returns the project's listings, of one vendor when vendor is set, by vendor, then vendor model.
func (s *PG) ListListings(ctx context.Context, project, vendor string) ([]core.Listing, error) {
	rows, _ := s.pool.Query(ctx, `SELECT `+listingColumns+` FROM vendor_listings WHERE project = $1 AND ($2 = '' OR vendor = $2)
		ORDER BY vendor COLLATE "C", vendor_model COLLATE "C"`, project, vendor)
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.Listing, error) { return scanListing(row) })
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []core.Listing{}
	}
	return out, nil
}

func scanReview(row pgx.Row) (core.ReviewItem, error) {
	var it core.ReviewItem
	var details []byte
	var resolved *time.Time
	err := row.Scan(&it.ID, &it.Project, &it.Kind, &it.Subject, &details, &it.Status, &it.OpenedAt, &resolved, &it.ResolvedBy, &it.Reason)
	it.Details = readObject(details)
	it.OpenedAt, it.ResolvedAt = it.OpenedAt.UTC(), timeOrZero(resolved)
	return it, err
}

// AddReview opens a review item. When an open item with that project, kind and subject exists, it returns that
// item and false. An unmatched item a person rejected stays rejected: AddReview of the same project, kind and
// subject opens nothing and returns the rejected item and false. Every other kind opens again after a rejection.
func (s *PG) AddReview(ctx context.Context, it core.ReviewItem) (core.ReviewItem, bool, error) {
	at := it.OpenedAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	for try := 0; try < 3; try++ {
		got, err := scanReview(s.pool.QueryRow(ctx, `INSERT INTO review_items (project, kind, subject, details, status, opened_at)
			SELECT $1::text, $2::text, $3::text, $4::jsonb, 'open', $5::timestamptz
			WHERE $2::text <> 'unmatched' OR NOT EXISTS (SELECT 1 FROM review_items r
				WHERE r.project = $1 AND r.kind = $2 AND r.subject = $3 AND r.status = 'rejected')
			ON CONFLICT (project, kind, subject) WHERE status = 'open' DO NOTHING
			RETURNING `+reviewColumns, it.Project, it.Kind, it.Subject, jsonObject(it.Details), at))
		if err == nil {
			return got, true, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return core.ReviewItem{}, false, err
		}
		got, err = scanReview(s.pool.QueryRow(ctx, `SELECT `+reviewColumns+` FROM review_items
			WHERE project = $1 AND kind = $2 AND subject = $3 AND (status = 'open' OR (kind = 'unmatched' AND status = 'rejected'))
			ORDER BY status = 'open' DESC, id DESC LIMIT 1`, it.Project, it.Kind, it.Subject))
		if err == nil {
			return got, false, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return core.ReviewItem{}, false, err
		}
		// The open item was resolved between the two statements: try again.
	}
	return core.ReviewItem{}, false, fmt.Errorf("review item %s %s: the open item kept changing; try again", it.Kind, it.Subject)
}
