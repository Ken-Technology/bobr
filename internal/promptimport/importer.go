// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptimport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/langfuse"
)

// Target is bobr's admin API as the importer needs it. The CLI implements it.
type Target interface {
	// Changes returns every change row of prompt name, newest first.
	Changes(ctx context.Context, name string) ([]core.Change, error)
	// Get returns the object's version and spec, found false when it does not exist.
	Get(ctx context.Context, kind core.Kind, name string) (version int64, spec json.RawMessage, found bool, err error)
	// Put writes spec with reason, and with origin when it is not nil. expected is the version it replaces (0: must
	// not exist). It returns the object's version after the write, whether it changed (false for no_change), and
	// whether the change bobr answered carries the origin's date and author back: a bobr older than origins ignores
	// them and writes the version with none. It answers ErrOriginRefused when bobr refuses the origin, and
	// ErrOriginTime when bobr refuses its time, having written nothing.
	Put(ctx context.Context, kind core.Kind, name string, spec any, expected *int64, reason string, origin *Origin) (version int64, changed, originKept bool, err error)
	// SetOrigin sets the origin of a change written with none. It answers ErrOriginRefused when bobr refuses it,
	// ErrOriginTime when bobr refuses its time, ErrOriginSet when the change has one already, and ErrOriginUnsupported
	// when bobr has no route for it.
	SetOrigin(ctx context.Context, changeID int64, o Origin) error
}

// Origin is when and by whom a version was first made, in the tool it came from.
type Origin struct {
	At time.Time
	By string
}

// ErrOriginRefused is what a Target answers when bobr refuses an origin: setting one needs an admin key.
var ErrOriginRefused = errors.New("bobr refused the origin: it needs an admin key")

// ErrOriginTime is what a Target answers when bobr refuses an origin's time as after its now: the clock of Langfuse
// or of the CLI is ahead of bobr's, and the version was made just before the import.
var ErrOriginTime = errors.New("bobr refused the origin's time: it is after bobr's now")

// ErrOriginSet is what a Target answers when the change it stamps has an origin already: another import stamped
// it first.
var ErrOriginSet = errors.New("the change has an origin already")

// ErrOriginUnsupported is what a Target answers when bobr has no route to stamp an origin: it is older than origins.
var ErrOriginUnsupported = errors.New("bobr does not take origins: it is older than this CLI")

// originRefused is the warning of an import whose origins bobr refused.
const originRefused = "origins not kept: setting a version's original date and author needs an admin key"

// originUnsupported is the warning of an import whose bobr takes no origins.
const originUnsupported = "origins not kept: this bobr is older than origins; upgrade it, then run the import again to stamp them"

// originFloor is the earliest origin bobr takes: an origin must be after it, and not after now.
var originFloor = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// maxOriginBy is the most bytes bobr takes in an origin's author.
const maxOriginBy = 256

// versionOrigin is the origin of a Langfuse version: its createdAt, by "langfuse:" + createdBy ("langfuse" when it
// names nobody), with control characters dropped and cut to 256 bytes. nil when the version has no createdAt bobr
// takes. The time is cut to the microsecond bobr keeps, so the check here is the check bobr makes.
func versionOrigin(p *langfuse.Prompt) *Origin {
	if p.CreatedAt == nil {
		return nil
	}
	at := p.CreatedAt.UTC().Truncate(time.Microsecond)
	if !at.After(originFloor) || at.After(time.Now()) {
		return nil
	}
	by := "langfuse"
	if who := strings.TrimSpace(p.CreatedBy); who != "" {
		by += ":" + who
	}
	by = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, by)
	for len(by) > maxOriginBy {
		_, size := utf8.DecodeLastRuneInString(by)
		by = by[:len(by)-size]
	}
	return &Origin{At: at, By: by}
}

// Options are the choices of one import.
type Options struct {
	Renames map[string]string // Langfuse name -> bobr name
	Reason  string            // added to every reason, in parentheses
	DryRun  bool
}

// Summary is what an import read and wrote, or would write under DryRun.
type Summary struct {
	PromptsRead      int             `json:"prompts_read"`
	VersionsImported int             `json:"versions_imported"`
	LabelsMoved      int             `json:"labels_moved"`
	OriginsStamped   int             `json:"origins_stamped"` // versions whose change got an origin in this run, written with one or stamped
	Renames          []Rename        `json:"renames"`
	Warnings         []string        `json:"warnings"`
	Prompts          []PromptSummary `json:"prompts"`
	DryRun           bool            `json:"dry_run"`
}

// Rename is a Langfuse name that has another name in bobr.
type Rename struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// PromptSummary is one prompt of an import, in the order it was written.
type PromptSummary struct {
	Langfuse string           `json:"langfuse"`
	Name     string           `json:"name"`
	Versions []VersionSummary `json:"versions"`
	Labels   []LabelMove      `json:"labels"` // the labels moved, by label
}

// VersionSummary maps one Langfuse version to its bobr version. Imported is false when the version was
// there already (written by an earlier run, or equal to the version before it).
type VersionSummary struct {
	Langfuse int64 `json:"langfuse"`
	Bobr     int64 `json:"bobr"`
	Imported bool  `json:"imported"`
}

// LabelMove is one label set to a bobr version.
type LabelMove struct {
	Label   string `json:"label"`
	Version int64  `json:"version"`
}

// Import reads everything from src, converts and checks it, then writes it to dst. On an error during
// the writes it returns what it wrote so far with the error. The summary is never nil.
func Import(ctx context.Context, src *Client, dst Target, opts Options) (*Summary, error) {
	sum := &Summary{Renames: []Rename{}, Warnings: []string{}, Prompts: []PromptSummary{}, DryRun: opts.DryRun}
	all, err := src.ReadAll(ctx)
	if err != nil {
		return sum, err
	}
	sum.PromptsRead = len(all)
	bobr, err := BobrNames(slices.Collect(maps.Keys(all)), opts.Renames)
	if err != nil {
		return sum, err
	}
	for _, lf := range slices.Sorted(maps.Keys(all)) {
		if bobr[lf] != lf {
			sum.Renames = append(sum.Renames, Rename{From: lf, To: bobr[lf]})
		}
	}
	order, err := Order(all, bobr)
	if err != nil {
		return sum, err
	}
	warnings, err := check(all, bobr, order)
	if err != nil {
		return sum, err
	}
	sum.Warnings = warnings

	im := &importer{dst: dst, opts: opts, bobr: bobr, mapped: map[string]map[int64]int64{}, sum: sum}
	for _, lf := range order {
		if err := im.prompt(ctx, lf, all[lf]); err != nil {
			return sum, err
		}
	}
	return sum, nil
}

// check converts every version before anything is written, with a stand-in for each pinned include, so a
// bad template, label or spec stops the import with nothing written. It returns the label warnings.
func check(all map[string][]*langfuse.Prompt, bobr map[string]string, order []string) ([]string, error) {
	warnings := []string{}
	for _, lf := range order {
		for _, p := range all[lf] {
			_, w := Labels(p)
			warnings = append(warnings, w...)
			spec, err := ToSpec(p, func(d Dep) (string, error) {
				if d.Version == 0 {
					l, err := includeLabel(p, d)
					return include(bobr[d.Name], l), err
				}
				if !slices.ContainsFunc(all[d.Name], func(c *langfuse.Prompt) bool { return c.Version == d.Version }) {
					return "", notImported(p, d)
				}
				return include(bobr[d.Name], "v1"), nil
			})
			if err != nil {
				return nil, err
			}
			if err := checkSpec(p, spec); err != nil {
				return nil, err
			}
		}
	}
	return warnings, nil
}

// checkSpec validates spec as the server does.
func checkSpec(p *langfuse.Prompt, spec core.PromptSpec) error {
	raw, err := json.Marshal(spec)
	if err == nil {
		_, err = core.DecodeSpec(core.KindPrompt, raw)
	}
	if err != nil {
		return fmt.Errorf("Langfuse prompt %s v%d does not convert to a bobr prompt: %v", p.Name, p.Version, err)
	}
	return nil
}

// include is the bobr include of prompt name at ref: a label, or v and a version.
func include(name, ref string) string { return "{{> " + name + "@" + ref + "}}" }

func notImported(p *langfuse.Prompt, d Dep) error {
	return fmt.Errorf("Langfuse prompt %s v%d includes %s version %d, which was not imported", p.Name, p.Version, d.Name, d.Version)
}

// importer writes one import's prompts, in order.
type importer struct {
	dst    Target
	opts   Options
	bobr   map[string]string
	mapped map[string]map[int64]int64 // Langfuse name -> Langfuse version -> bobr version
	sum    *Summary
	// noOrigins is set once bobr refused an origin, or showed it takes none: the rest of the run sends none.
	noOrigins bool
}

// stopOrigins stops this run's origins and warns once, with warning.
func (im *importer) stopOrigins(warning string) {
	if !im.noOrigins {
		im.noOrigins = true
		im.sum.Warnings = append(im.sum.Warnings, warning)
	}
}

// originTooNew warns that bobr refused the origin of Langfuse version p as after its now.
func (im *importer) originTooNew(p *langfuse.Prompt, o Origin) {
	im.sum.Warnings = append(im.sum.Warnings, fmt.Sprintf("origin of Langfuse prompt %s v%d not kept: bobr's clock is behind its date %s",
		p.Name, p.Version, o.At.Format(time.RFC3339Nano)))
}

// putVersion writes Langfuse version p with its origin. When bobr refuses the origin, it writes the version with
// none and sends no origin for the rest of the run. When bobr refuses the origin's time, it writes the version with
// none and warns. A version counts as stamped only when bobr's answer carries its origin back: a bobr older than
// origins writes it with none, and the run warns once and sends no more.
func (im *importer) putVersion(ctx context.Context, p *langfuse.Prompt, name string, spec any, reason string, o *Origin) (int64, bool, error) {
	if im.noOrigins {
		o = nil
	}
	v, changed, kept, err := im.dst.Put(ctx, core.KindPrompt, name, spec, nil, reason, o)
	switch {
	case o != nil && errors.Is(err, ErrOriginRefused):
		im.stopOrigins(originRefused)
		v, changed, _, err = im.dst.Put(ctx, core.KindPrompt, name, spec, nil, reason, nil)
		return v, changed, err
	case o != nil && errors.Is(err, ErrOriginTime):
		im.originTooNew(p, *o)
		v, changed, _, err = im.dst.Put(ctx, core.KindPrompt, name, spec, nil, reason, nil)
		return v, changed, err
	}
	switch {
	case err != nil || !changed || o == nil:
	case kept:
		im.sum.OriginsStamped++
	default:
		im.stopOrigins(originUnsupported)
	}
	return v, changed, err
}

// stamp sets the origin of Langfuse version p on the change an earlier run wrote it in, when that change has none.
// A dry run only counts it. A change another import stamped first is left as it is, and counts nothing.
func (im *importer) stamp(ctx context.Context, p *langfuse.Prompt, c core.Change, o *Origin) error {
	if o == nil || c.ID == 0 || c.OriginAt != nil || im.noOrigins {
		return nil
	}
	if im.opts.DryRun {
		im.sum.OriginsStamped++
		return nil
	}
	err := im.dst.SetOrigin(ctx, c.ID, *o)
	switch {
	case errors.Is(err, ErrOriginRefused):
		im.stopOrigins(originRefused)
		return nil
	case errors.Is(err, ErrOriginUnsupported):
		im.stopOrigins(originUnsupported)
		return nil
	case errors.Is(err, ErrOriginSet):
		return nil
	case errors.Is(err, ErrOriginTime):
		im.originTooNew(p, *o)
		return nil
	case err != nil:
		return err
	}
	im.sum.OriginsStamped++
	return nil
}

// prompt writes one prompt's versions in order, then its labels.
func (im *importer) prompt(ctx context.Context, lf string, versions []*langfuse.Prompt) error {
	name := im.bobr[lf]
	changes, err := im.dst.Changes(ctx, name)
	if err != nil {
		return err
	}
	live := sinceDelete(changes)
	marks := markedChanges(lf, live)
	mapped := markers(lf, live)
	im.mapped[lf] = map[int64]int64{}
	ps := PromptSummary{Langfuse: lf, Name: name, Versions: []VersionSummary{}, Labels: []LabelMove{}}
	var newest int64 // the newest bobr version, a delete's included, for numbering a dry run
	for _, c := range changes {
		newest = max(newest, c.Version)
	}
	// A dry run follows bobr's live spec, so a version equal to it is a no_change, as the write would be.
	var cur json.RawMessage
	var curBobr int64
	if len(live) > 0 {
		cur, curBobr = live[0].After, live[0].Version
	}

	var prev []byte // the previous Langfuse version's spec, as JSON
	var prevBobr int64
	for _, p := range versions {
		spec, err := ToSpec(p, func(d Dep) (string, error) {
			if d.Version == 0 {
				l, err := includeLabel(p, d)
				return include(im.bobr[d.Name], l), err
			}
			v, ok := im.mapped[d.Name][d.Version]
			if !ok {
				return "", notImported(p, d)
			}
			return include(im.bobr[d.Name], "v"+strconv.FormatInt(v, 10)), nil
		})
		if err != nil {
			return err
		}
		raw, _ := json.Marshal(spec)
		vs := VersionSummary{Langfuse: p.Version}
		marked, isMarked := mapped[p.Version]
		past, isPast := passed(p.Version, mapped, live, raw)
		switch {
		case isMarked:
			vs.Bobr = marked
			// Only a change that holds this version's content takes its origin: a prompt recreated in Langfuse, or
			// read from another project, has a version of the same number with other text, and an origin is set once.
			if !sameJSON(marks[p.Version].After, raw) {
				break
			}
			if err := im.stamp(ctx, p, marks[p.Version], versionOrigin(p)); err != nil {
				im.sum.Prompts = append(im.sum.Prompts, ps)
				return err
			}
		case prev != nil && bytes.Equal(raw, prev):
			vs.Bobr = prevBobr
		case isPast:
			vs.Bobr = past
		case im.opts.DryRun && sameJSON(raw, cur):
			vs.Bobr = curBobr
		case im.opts.DryRun:
			newest++
			vs.Bobr, vs.Imported = newest, true
			cur, curBobr = raw, newest
			if versionOrigin(p) != nil {
				im.sum.OriginsStamped++
			}
		default:
			v, changed, err := im.putVersion(ctx, p, name, spec, Reason(lf, p.Version, p.CommitMessage, im.opts.Reason), versionOrigin(p))
			if err != nil {
				im.sum.Prompts = append(im.sum.Prompts, ps)
				return err
			}
			vs.Bobr, vs.Imported = v, changed
		}
		if vs.Imported {
			im.sum.VersionsImported++
		}
		prev, prevBobr = raw, vs.Bobr
		im.mapped[lf][p.Version] = vs.Bobr
		ps.Versions = append(ps.Versions, vs)
	}

	err = im.labels(ctx, lf, name, versions, &ps)
	im.sum.Prompts = append(im.sum.Prompts, ps)
	return err
}

// sinceDelete is changes, newest first, down to the newest delete: what was written before the prompt was
// deleted is gone, so a rerun imports those versions again.
func sinceDelete(changes []core.Change) []core.Change {
	for i, c := range changes {
		if len(c.After) == 0 || string(c.After) == "null" {
			return changes[:i]
		}
	}
	return changes
}

// passed reports whether an earlier run went past Langfuse version n without writing it, and the bobr version
// it mapped n to. bobr answers no_change for content it already holds, which leaves no change row
// and so no marker. When a later Langfuse version carries a marker, that run got past n, and n then equaled
// bobr's live content: the newest change before the later version's. Writing n again would put old content
// on top of the newer versions.
func passed(n int64, mapped map[int64]int64, live []core.Change, raw []byte) (int64, bool) {
	var next int64 // the oldest bobr version a later Langfuse version is mapped to
	for lv, bv := range mapped {
		if lv > n && (next == 0 || bv < next) {
			next = bv
		}
	}
	if next == 0 {
		return 0, false
	}
	for _, c := range live {
		if c.Version < next {
			return c.Version, sameJSON(c.After, raw)
		}
	}
	return 0, false
}

// sameJSON reports whether a and b hold the same JSON value, as bobr compares a spec with the stored one.
func sameJSON(a, b []byte) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

// markedChanges maps each Langfuse version of lf that a change of the prompt names in its reason to that change:
// the reason starts with Marker(lf, N), then ends or goes on with ":" or " ". The newest change wins. Only the
// changes since the newest delete count.
func markedChanges(lf string, changes []core.Change) map[int64]core.Change {
	prefix := clean("langfuse import " + lf + " v")
	out := map[int64]core.Change{}
	for _, c := range sinceDelete(changes) {
		if !strings.HasPrefix(c.Reason, prefix) {
			continue
		}
		rest := c.Reason[len(prefix):]
		end := strings.IndexFunc(rest, func(r rune) bool { return r < '0' || r > '9' })
		if end < 0 {
			end = len(rest)
		}
		if end == 0 || (end < len(rest) && rest[end] != ':' && rest[end] != ' ') {
			continue
		}
		n, err := strconv.ParseInt(rest[:end], 10, 64)
		if err != nil || strconv.FormatInt(n, 10) != rest[:end] {
			continue
		}
		if _, ok := out[n]; !ok {
			out[n] = c
		}
	}
	return out
}

// markers is markedChanges' bobr versions: Langfuse version -> bobr version.
func markers(lf string, changes []core.Change) map[int64]int64 {
	out := map[int64]int64{}
	for n, c := range markedChanges(lf, changes) {
		out[n] = c.Version
	}
	return out
}

// labels moves each label of the prompt's Langfuse versions to the mapped bobr version (a label on two
// versions: the newer wins), merged into the prompt_labels object found. Nothing to change is no write.
func (im *importer) labels(ctx context.Context, lf, name string, versions []*langfuse.Prompt, ps *PromptSummary) error {
	want := map[string]int64{}
	for _, p := range versions {
		ls, _ := Labels(p)
		for _, l := range ls {
			want[l] = im.mapped[lf][p.Version]
		}
	}
	if len(want) == 0 {
		return nil
	}
	version, raw, found, err := im.dst.Get(ctx, core.KindPromptLabels, name)
	if err != nil {
		return err
	}
	var spec core.PromptLabelsSpec
	if found {
		if err := json.Unmarshal(raw, &spec); err != nil {
			return fmt.Errorf("cannot read the labels of prompt %s in bobr: %v", name, err)
		}
	}
	if spec.Labels == nil {
		spec.Labels = map[string]int64{}
	}
	var moves []LabelMove
	for _, l := range slices.Sorted(maps.Keys(want)) {
		if cur, ok := spec.Labels[l]; !ok || cur != want[l] {
			spec.Labels[l] = want[l]
			moves = append(moves, LabelMove{Label: l, Version: want[l]})
		}
	}
	if len(moves) == 0 {
		return nil
	}
	if !im.opts.DryRun {
		if !found {
			version = 0
		}
		_, changed, _, err := im.dst.Put(ctx, core.KindPromptLabels, name, spec, &version, withReason("langfuse import "+lf+" labels", im.opts.Reason), nil)
		if err != nil {
			return err
		}
		if !changed {
			return nil
		}
	}
	ps.Labels = moves
	im.sum.LabelsMoved += len(moves)
	return nil
}
