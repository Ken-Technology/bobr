// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/pricing"
)

// Ledger rows from outside the gateway: POST /v1/ledger/calls takes rows another app posts and
// stores them untrusted, priced by bobr; POST /admin/v1/ledger/import takes an admin's NDJSON file
// and stores them trusted, with their own cost. Every row of a request is checked before any is stored.

const (
	ingestMaxBody   = 8 << 20  // POST /v1/ledger/calls
	ingestMaxRows   = 1000     // rows per POST /v1/ledger/calls
	importMaxBody   = 64 << 20 // POST /admin/v1/ledger/import
	importMaxLine   = 1 << 20  // one line of an import, its line end not counted
	importChunk     = 1000     // rows per InsertCalls of an import
	ingestMaxRaw    = 4 << 10  // usage.raw
	ingestMaxText   = 256      // bytes of a text field such as vendor_model, tenant, external_id or run
	ingestMaxErrMsg = 500      // runes of error_message
	ingestMaxUSD    = 1e9      // numeric(18,9) holds less than this
)

// ingestResult is the answer of both routes.
type ingestResult struct {
	Inserted int64 `json:"inserted"`
	Skipped  int64 `json:"skipped"`
}

// ingestCalls is POST /v1/ledger/calls.
func (a *API) ingestCalls(w http.ResponseWriter, r *http.Request) {
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	var body struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := readJSON(w, r, ingestMaxBody, &body); err != nil {
		bad(err.Error())
		return
	}
	switch {
	case len(body.Calls) == 0:
		bad("calls is empty")
		return
	case len(body.Calls) > ingestMaxRows:
		bad(fmt.Sprintf("calls has %d rows; at most 1,000 per request", len(body.Calls)))
		return
	}
	p, now := principal(r), a.p.Clock.Now()
	snap := a.ingestSnapshot(p.Project)
	for i := range body.Calls {
		if err := ingestNormalize(&body.Calls[i], snap.Operations, snap.Models, p.Project, p.Name, false, "ingest", now); err != nil {
			bad(fmt.Sprintf("calls[%d]: %v", i, err))
			return
		}
	}
	n, err := a.p.Store.InsertCalls(r.Context(), body.Calls)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, ingestResult{Inserted: n, Skipped: int64(len(body.Calls)) - n})
}

// importCalls is POST /admin/v1/ledger/import.
func (a *API) importCalls(w http.ResponseWriter, r *http.Request) {
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	p, now := principal(r), a.p.Clock.Now()
	snap := a.ingestSnapshot(p.Project)
	sc := bufio.NewScanner(http.MaxBytesReader(w, r.Body, importMaxBody))
	// ScanLines drops the line end; the buffer holds the longest line allowed and its CRLF.
	sc.Buffer(make([]byte, 0, 64<<10), importMaxLine+2)
	var rows []core.CallRow
	k := 0 // the number of the line being read, blank lines counted
	for sc.Scan() {
		k++
		line := sc.Bytes()
		if len(line) > importMaxLine {
			bad(fmt.Sprintf("line %d: longer than 1 MiB", k))
			return
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		var row core.CallRow
		if err := dec.Decode(&row); err != nil {
			bad(fmt.Sprintf("line %d: %v", k, err))
			return
		}
		if _, err := dec.Token(); err != io.EOF {
			bad(fmt.Sprintf("line %d: more than one JSON value", k))
			return
		}
		if row.ExternalID == "" {
			bad(fmt.Sprintf("line %d: external_id is required", k))
			return
		}
		if err := ingestNormalize(&row, snap.Operations, snap.Models, p.Project, p.Name, true, "import", now); err != nil {
			bad(fmt.Sprintf("line %d: %v", k, err))
			return
		}
		rows = append(rows, row)
	}
	if err := sc.Err(); err != nil {
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			bad("the body is over 64 MiB; bobr ledger import sends a file in batches")
		case errors.Is(err, bufio.ErrTooLong):
			bad(fmt.Sprintf("line %d: longer than 1 MiB", k+1))
		default:
			bad("the body could not be read")
		}
		return
	}
	if len(rows) == 0 {
		bad("the body has no rows")
		return
	}
	// Chunks stored before a failed one stay; their rows are skipped by external_id when the import runs again.
	var inserted int64
	for chunk := range slices.Chunk(rows, importChunk) {
		n, err := a.p.Store.InsertCalls(r.Context(), chunk)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		inserted += n
	}
	writeJSON(w, http.StatusOK, ingestResult{Inserted: inserted, Skipped: int64(len(rows)) - inserted})
}

// normalizeRow checks one posted row and fills what the server owns: the project, caller,
// trusted and source, the ids and defaults a row may leave out, the group and type from the
// registry, the cost of an untrusted row from bobr's price table, and an empty error_message on a
// sensitive row. It returns the first problem as an error whose text names the field, safe to
// answer as a 400 invalid message.
//
// It reads the project's registry snapshot for the row's group, type and price. The two ledger
// routes read the snapshot once per request and call ingestNormalize, which holds the rules.
func (a *API) normalizeRow(row *core.CallRow, project, caller string, trusted bool, source string, now time.Time) error {
	snap := a.ingestSnapshot(project)
	return ingestNormalize(row, snap.Operations, snap.Models, project, caller, trusted, source, now)
}

// ingestSnapshot returns the project's registry snapshot, or an empty one when it cannot be read:
// a row then gets group unsorted and type external, and an untrusted row costs 0 with source none.
func (a *API) ingestSnapshot(project string) *core.Snapshot {
	if a.p.Registry == nil {
		return &core.Snapshot{}
	}
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil || snap == nil {
		return &core.Snapshot{}
	}
	return snap
}

// ingestNormalize is normalizeRow with the project's operations and models already read; either may
// be nil. caller is the name of the key or person posting the row.
func ingestNormalize(row *core.CallRow, ops map[string]core.OperationSpec, models map[string]core.ModelSpec,
	project, caller string, trusted bool, source string, now time.Time) error {
	// The server owns these, whatever the row says.
	row.Project, row.Trusted, row.Source, row.HasCapture = project, trusted, source, false
	// An app cannot claim another caller; an import keeps the caller of each row it carries.
	if !trusted || row.Caller == "" {
		row.Caller = caller
	}

	switch {
	case row.CallID == "":
		row.CallID = core.NewID()
	case !core.ValidID(row.CallID):
		return errors.New("call_id must be a UUID")
	}
	if row.Attempt == 0 {
		row.Attempt = 1
	}
	if row.Attempt < 1 || row.Attempt > 100 {
		return errors.New("attempt must be from 1 to 100")
	}
	switch {
	case row.ID == "" && row.Attempt == 1:
		row.ID = row.CallID
	case row.ID == "":
		row.ID = core.NewID()
	case !core.ValidID(row.ID):
		return errors.New("id must be a UUID")
	}
	if row.StartedAt.IsZero() {
		return errors.New("started_at is required")
	}
	if row.StartedAt.After(now.Add(24 * time.Hour)) {
		return errors.New("started_at is more than 24 hours after the server's clock")
	}

	if row.Operation == "" {
		return errors.New("operation is required")
	}
	if row.Variant == "" {
		row.Variant = core.DefaultVariant
	}
	for _, f := range []struct{ name, v string }{
		{"operation", row.Operation}, {"group", row.Group}, {"model", row.Model}, {"vendor", row.Vendor}, {"variant", row.Variant},
	} {
		if f.v != "" && !core.ValidName(f.v) {
			return fmt.Errorf("%s must be a name: 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit", f.name)
		}
	}
	spec, known := ops[row.Operation]
	if row.Group == "" {
		row.Group = core.UnsortedGroup
		if known && spec.Group != "" {
			row.Group = spec.Group
		}
	}
	switch {
	case row.Type == "" && known && spec.Type != "":
		row.Type = spec.Type
	case row.Type == "":
		row.Type = core.TypeExternal
	case !core.KnownType(row.Type):
		return errors.New("type must be an operation type, such as chat, embedding or external")
	}

	switch row.Status {
	case "ok", "error", "refused":
	default:
		return errors.New("status must be ok, error or refused")
	}
	if _, ok := core.DefaultActions[row.ErrorKind]; row.ErrorKind != "" && !ok {
		var kinds []string
		for _, k := range slices.Sorted(maps.Keys(core.DefaultActions)) {
			kinds = append(kinds, string(k))
		}
		return fmt.Errorf("error_kind must be one of %s", strings.Join(kinds, ", "))
	}
	if row.HTTPStatus < 0 || row.HTTPStatus > 599 {
		return errors.New("http_status must be from 0 to 599")
	}
	switch row.FinishReason {
	case "", "stop", "length", "tool_calls", "content_filter":
	default:
		return errors.New("finish_reason must be stop, length, tool_calls or content_filter")
	}
	if row.Tier < 0 || row.Tier > 100 {
		return errors.New("tier must be from 0 to 100")
	}

	if known && spec.Sensitive {
		row.Sensitive = true // sensitive means never stored, whatever the row says
	}
	switch msg := []rune(row.ErrorMessage); {
	case row.Sensitive:
		row.ErrorMessage = "" // never stored, so its content does not matter
	case strings.IndexByte(row.ErrorMessage, 0) >= 0:
		return errors.New("error_message holds a NUL byte, which the ledger cannot store")
	case len(msg) > ingestMaxErrMsg:
		row.ErrorMessage = string(msg[:ingestMaxErrMsg])
	}

	u := &row.Usage
	for _, f := range []struct {
		name string
		v    int64
	}{
		{"usage.input_tokens", u.InputTokens}, {"usage.cache_read_tokens", u.CacheReadTokens},
		{"usage.cache_write_tokens", u.CacheWriteTokens}, {"usage.cache_write_long_tokens", u.CacheWriteLongTokens},
		{"usage.reasoning_tokens", u.ReasoningTokens}, {"usage.output_tokens", u.OutputTokens},
		{"latency_ms", row.LatencyMS}, {"ttft_ms", row.TTFTMS}, {"model_version", row.ModelVersion}, {"prompt_version", row.PromptVersion},
		{"cache_plan_id", row.CachePlanID},
		{"usage.audio_input_tokens", u.AudioInputTokens}, {"usage.image_input_tokens", u.ImageInputTokens},
		{"usage.audio_output_tokens", u.AudioOutputTokens}, {"usage.image_output_tokens", u.ImageOutputTokens},
	} {
		if f.v < 0 {
			return fmt.Errorf("%s must be >= 0", f.name)
		}
	}
	if !(u.Units >= 0) || math.IsInf(u.Units, 1) {
		return errors.New("usage.units must be >= 0 and finite")
	}
	if row.Dimensions < 0 || row.Dimensions > math.MaxInt32 {
		return errors.New("dimensions must be from 0 to 2147483647")
	}
	switch u.UnitKind {
	case "", "second", "character", "image", "page", "request", "item", "vendor_unit":
	default:
		return errors.New("usage.unit_kind must be second, character, image, page, request, item or vendor_unit")
	}
	if raw := bytes.TrimSpace(u.Raw); string(raw) == "null" {
		u.Raw = nil // "raw": null is not set
	} else if len(raw) > 0 {
		switch {
		case raw[0] != '{':
			return errors.New("usage.raw must be a JSON object")
		case len(u.Raw) > ingestMaxRaw:
			return errors.New("usage.raw is larger than 4 KiB")
		case bytes.Contains(u.Raw, []byte(`\u0000`)):
			return errors.New(`usage.raw holds \u0000, which the ledger cannot store`)
		}
	}
	// adapters: facts as the store keeps them; units_counted takes any boolean.
	if err := core.ValidFacts(u.Facts); err != nil {
		return errors.New("usage." + err.Error())
	}

	if u.VendorCostUSD != nil {
		cost, err := ingestMoney("usage.vendor_cost_usd", *u.VendorCostUSD)
		if err != nil {
			return err
		}
		u.VendorCostUSD = &cost
		row.CostUSD, row.CostSource = cost, core.CostVendorReported // the vendor's cost wins
	}
	cost, err := ingestMoney("cost_usd", row.CostUSD)
	if err != nil {
		return err
	}
	row.CostUSD = cost
	switch row.CostSource {
	case core.CostVendorReported, core.CostPriceTable, core.CostEstimate, core.CostNone, core.CostSubscription:
	case "":
		if row.CostUSD != 0 {
			return errors.New("cost_source is required when cost_usd is not 0: vendor_reported, price_table, estimate, none or subscription")
		}
		row.CostSource = core.CostNone
	default:
		return errors.New("cost_source must be vendor_reported, price_table, estimate, none or subscription")
	}
	if row.SavedUSD, err = ingestMoney("saved_usd", row.SavedUSD); err != nil {
		return err
	}
	if !trusted {
		// An app's cost is checked above but not kept: bobr prices the row, so a call key cannot make up spend.
		if row.CostUSD, row.CostSource, err = ingestPrice(row, models); err != nil {
			return err
		}
	}

	switch row.CacheStatus {
	case "":
		row.CacheStatus = core.CacheOff
	case core.CacheOff, core.CacheHit, core.CacheMiss, core.CachePartial, core.CacheBypass, core.CacheRefresh:
	default:
		return errors.New("cache_status must be off, hit, miss, partial, bypass or refresh")
	}
	for _, f := range []struct {
		name, v string
		ok      []string
	}{
		{"lane", row.Lane, []string{"", core.LaneSync, core.LaneFlex, core.LaneBatch}},
		{"budget_action", row.BudgetAction, []string{"", core.BudgetRerouted, core.BudgetSwitched, core.BudgetOver, core.BudgetBlocked}},
		{"payer", row.Payer, []string{"", core.PayerOperator, core.PayerTenant}},
		{"schema_mode", row.SchemaMode, []string{"", "json_schema", "json_object", "tool"}},
	} {
		if !slices.Contains(f.ok, f.v) {
			return fmt.Errorf("%s must be one of %s", f.name, strings.Join(f.ok[1:], ", "))
		}
	}
	for _, f := range []struct {
		name string
		v    core.ThinkingLevel
	}{{"thinking_asked", row.ThinkingAsked}, {"thinking_sent", row.ThinkingSent}, {"thinking_caller", row.ThinkingCaller}} {
		if f.v != "" && !slices.Contains(core.ThinkingLadder, f.v) {
			levels := make([]string, len(core.ThinkingLadder))
			for i, l := range core.ThinkingLadder {
				levels[i] = string(l)
			}
			return fmt.Errorf("%s must be one of %s", f.name, strings.Join(levels, ", "))
		}
	}

	for _, f := range []struct {
		name, v string
		max     int
	}{
		{"caller", row.Caller, ingestMaxText},
		{"vendor_model", row.VendorModel, ingestMaxText}, {"prompt_name", row.PromptName, ingestMaxText},
		{"tenant", row.Tenant, ingestMaxText}, {"entity", row.Entity, ingestMaxText},
		{"unit_key", row.UnitKey, ingestMaxText}, {"external_id", row.ExternalID, ingestMaxText},
		{"config_hash", row.ConfigHash, 128},
		{"cache_reason", row.CacheReason, ingestMaxText}, {"cache_hit_of", row.CacheHitOf, ingestMaxText},
		{"budget_name", row.BudgetName, ingestMaxText}, {"job_id", row.JobID, ingestMaxText}, {"run", row.Run, ingestMaxText},
		{"experiment", row.Experiment, ingestMaxText}, {"family", row.Family, ingestMaxText},
		{"catalog_model", row.CatalogModel, ingestMaxText}, {"trace_id", row.TraceID, ingestMaxText},
		{"parent_span_id", row.ParentSpanID, ingestMaxText}, {"session_id", row.SessionID, ingestMaxText},
		{"tenant_key_id", row.TenantKeyID, ingestMaxText}, {"privacy", row.Privacy, ingestMaxText},
		{"picked", row.Picked, ingestMaxText},
	} {
		if len(f.v) > f.max {
			return fmt.Errorf("%s is longer than %d bytes", f.name, f.max)
		}
		if strings.IndexFunc(f.v, unicode.IsControl) >= 0 {
			return fmt.Errorf("%s holds a control character", f.name)
		}
	}
	return nil
}

// ingestPrice prices an untrusted row from bobr's price table: the model named by the row's model, and
// its route entry for the row's vendor (and vendor model, when the row sets one), or no entry and so the
// model's own price. The row's cost_usd, cost_source and usage.vendor_cost_usd are not used; the vendor's
// cost stays stored in usage. A model that is not registered, or a row with no usage, costs 0 with source none.
func ingestPrice(row *core.CallRow, models map[string]core.ModelSpec) (float64, core.CostSource, error) {
	model, ok := models[row.Model]
	if !ok {
		return 0, core.CostNone, nil
	}
	u := row.Usage
	u.VendorCostUSD = nil
	usd, source := pricing.Pricer{}.Cost(model, ingestRouteEntry(model, row.Vendor, row.VendorModel), u)
	usd, err := ingestMoney("cost_usd", usd)
	if err != nil {
		return 0, "", errors.New("usage prices to 1,000,000,000 USD or more, which the ledger cannot store")
	}
	return usd, source, nil
}

// ingestRouteEntry returns the model's first route entry for vendor, and for vendorModel when it is set,
// or the zero entry, which prices at the model's own price.
func ingestRouteEntry(model core.ModelSpec, vendor, vendorModel string) core.RouteVendor {
	for _, tier := range model.Route {
		for _, rv := range tier.Vendors {
			if rv.Vendor == vendor && (vendorModel == "" || rv.VendorModel == vendorModel) {
				return rv
			}
		}
	}
	return core.RouteVendor{}
}

// ingestMoney checks an amount in USD and rounds it to the nine decimals the ledger keeps.
func ingestMoney(field string, usd float64) (float64, error) {
	bad := fmt.Errorf("%s must be from 0 to below 1,000,000,000", field)
	if !(usd >= 0 && usd < ingestMaxUSD) { // NaN fails too
		return 0, bad
	}
	if usd = round9(usd); usd >= ingestMaxUSD {
		return 0, bad
	}
	return usd, nil
}
