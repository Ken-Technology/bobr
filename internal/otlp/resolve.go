// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Model and operation resolution: what an app's instrumentation calls the model and the provider becomes
// bobr's model, vendor and vendor model, so ledger.Normalize prices the row from bobr's own price table;
// the operation and the group come from the span, the registry and the settings. Ingest reads the registry
// and never writes it.

const (
	// maxNewOperations is how many operation names the registry does not hold one project may use in a UTC day.
	maxNewOperations = 1000
	// overflowOperation is the operation of a span past that cap, so a bad app cannot flood the dashboard.
	overflowOperation = "unsorted.overflow"
)

// resolve fills the row's model, vendor, vendor model, operation and group from the mapped span. It marks
// the row sensitive when the registry says the operation is, as the gateway decides it.
func (in *Ingester) resolve(snap *core.Snapshot, m *mapped, row *core.CallRow) {
	raw, provider := m.str(FieldModel), m.str(FieldProvider)
	vendors := vendorsFor(snap, provider)
	if model, vendor, ok := modelFor(snap, raw, vendors); ok {
		row.Model, row.Vendor, row.VendorModel = model, vendor, raw
	} else {
		// nameOf(raw) is the bobr model when the registry has that name; else the row costs 0, source none.
		row.Model, row.VendorModel = nameOf(raw), raw
		row.Vendor = nameOf(provider)
		if len(vendors) == 1 {
			row.Vendor = vendors[0]
		}
	}

	var attrs []string
	if o := snap.Settings.Observability; o != nil && len(o.Ingest.OperationAttributes) > 0 {
		attrs = o.Ingest.OperationAttributes
	}
	op := operationName(m, attrs)
	known := knownOperation(snap, op)
	if !known && !opsFor(in).admit(row.Project, op, in.clock.Now()) {
		op = overflowOperation
	}
	row.Operation = op

	// A known operation and the overflow leave the group empty: ledger.Normalize gives the registry's group,
	// or unsorted. An unknown operation takes bobr.group when it is a valid name.
	if g := m.str(FieldGroup); !known && op != overflowOperation && core.ValidName(g) {
		row.Group = g
	}
	if sensitiveOperation(snap, op) {
		row.Sensitive = true
	}
}

// vendorsFor lists, sorted by name, the registered vendors an instrumentation's provider name means:
// a vendor whose name equals it, whose otel_provider equals it, or, when otel_provider is empty, whose
// adapter equals it. Comparisons ignore case. A provider with a '.' ("openai.chat", as the Vercel AI SDK
// writes it) is also tried as the part before its first '.'.
func vendorsFor(snap *core.Snapshot, provider string) []string {
	provider = strings.TrimSpace(provider)
	if provider == "" {
		return nil
	}
	names := []string{provider}
	if before, _, ok := strings.Cut(provider, "."); ok && before != "" {
		names = append(names, before)
	}
	means := func(name string, v core.VendorSpec) bool {
		for _, p := range names {
			if strings.EqualFold(name, p) {
				return true
			}
			if v.OTelProvider != "" {
				if strings.EqualFold(v.OTelProvider, p) {
					return true
				}
			} else if v.Adapter != "" && strings.EqualFold(v.Adapter, p) {
				return true
			}
		}
		return false
	}
	var out []string
	for _, name := range slices.Sorted(maps.Keys(snap.Vendors)) {
		if means(name, snap.Vendors[name]) {
			out = append(out, name)
		}
	}
	return out
}

// modelFor finds the bobr model for a vendor model id: the first route entry, over models sorted by
// name, tiers in order and vendors in order, whose VendorModel equals raw and whose Vendor is one of
// vendors (any vendor when vendors is empty). ok is false when none does.
func modelFor(snap *core.Snapshot, raw string, vendors []string) (model, vendor string, ok bool) {
	if raw == "" {
		return "", "", false
	}
	for _, name := range slices.Sorted(maps.Keys(snap.Models)) {
		for _, tier := range snap.Models[name].Route {
			for _, rv := range tier.Vendors {
				if rv.VendorModel == raw && (len(vendors) == 0 || slices.Contains(vendors, rv.Vendor)) {
					return name, rv.Vendor, true
				}
			}
		}
	}
	return "", "", false
}

// knownOperation reports whether the registry holds op, counting one the snapshot skipped because this
// binary cannot read it.
func knownOperation(snap *core.Snapshot, op string) bool {
	if _, ok := snap.Operations[op]; ok {
		return true
	}
	return slices.Contains(snap.SkippedNames[core.KindOperation], op)
}

// sensitiveOperation reports whether a call of op is sensitive as registry.ResolveFrom decides it: the
// operation is sensitive, or it, a group, an override or the settings object is stored in a form this
// binary cannot read (any of them may have made the call sensitive or turned capture off).
func sensitiveOperation(snap *core.Snapshot, op string) bool {
	return snap.Operations[op].Sensitive ||
		slices.Contains(snap.SkippedNames[core.KindOperation], op) ||
		len(snap.SkippedNames[core.KindGroup]) > 0 || len(snap.SkippedNames[core.KindOverride]) > 0 ||
		len(snap.SkippedNames[core.KindSettings]) > 0
}

// newOps counts, per project and UTC day, the unknown operation names this process has let through.
// It lives in memory: a restart starts the day's count again, and two processes each allow maxNewOperations.
type newOps struct {
	mu   sync.Mutex
	day  string                         // the UTC date the sets are for, "2026-11-24"
	seen map[string]map[string]struct{} // project -> names
}

// admit reports whether an unknown name may be used: it was seen today already, or fewer than
// maxNewOperations names were. A new day empties the sets.
func (n *newOps) admit(project, name string, now time.Time) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if day := now.UTC().Format(time.DateOnly); day != n.day || n.seen == nil {
		n.day, n.seen = day, map[string]map[string]struct{}{}
	}
	names := n.seen[project]
	if _, ok := names[name]; ok {
		return true
	}
	if len(names) >= maxNewOperations {
		return false
	}
	if names == nil {
		names = map[string]struct{}{}
		n.seen[project] = names
	}
	names[name] = struct{}{}
	return true
}

// opsByIngester holds one *newOps per *Ingester, so two servers in one process do not share counts.
var opsByIngester sync.Map

// opsFor is the ingester's count of new operation names.
func opsFor(in *Ingester) *newOps {
	if n, ok := opsByIngester.Load(in); ok {
		return n.(*newOps)
	}
	n, _ := opsByIngester.LoadOrStore(in, &newOps{})
	return n.(*newOps)
}
