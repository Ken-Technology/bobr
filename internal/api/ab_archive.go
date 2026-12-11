// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// The A/B archive: experiments run before bobr, or in another tool, imported to read. No route here starts, routes
// or assigns anything, and nothing on the call path or in the registry snapshot reads the archive.

const abArchiveIDRule = "external_id is required: 1 to 256 bytes of plain text"

// abArchiveTextMax is the most bytes of an experiment's title and of its hypothesis: free text, held to plain text
// and to the length of an audited write's X-Bobr-Reason. A list row carries the title, so this also bounds a row.
const abArchiveTextMax = maxAuditField

// importABArchive is POST /admin/v1/ab/archive/import: NDJSON lines of type experiment, readout and assignment.
func (a *API) importABArchive(w http.ResponseWriter, r *http.Request) {
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	p := principal(r)
	dryRun, err := queryBool(r, "dry_run")
	if err != nil {
		bad(err.Error())
		return
	}
	var in core.ABArchiveImport
	names, ids := map[string]int{}, map[string]int{} // an experiment line's name and external_id, to its line
	refs := map[string]int{}                         // each experiment a readout or an assignment names, to its first line
	sc := bufio.NewScanner(http.MaxBytesReader(w, r.Body, importMaxBody))
	// ScanLines drops the line end; the buffer holds the longest line allowed and its CRLF.
	sc.Buffer(make([]byte, 0, 64<<10), importMaxLine+2)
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
		if msg := abArchiveLine(line, k, &in, names, ids, refs); msg != "" {
			bad(fmt.Sprintf("line %d: %s", k, msg))
			return
		}
	}
	if err := sc.Err(); err != nil {
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			bad("the body is over 64 MiB; bobr ab archive import sends a file in batches")
		case errors.Is(err, bufio.ErrTooLong):
			bad(fmt.Sprintf("line %d: longer than 1 MiB", k+1))
		default:
			bad("the body could not be read")
		}
		return
	}
	if len(in.Experiments)+len(in.Readouts)+len(in.Assignments) == 0 {
		bad("the body has no lines")
		return
	}
	unknown, err := a.abArchiveUnknown(r, p.Project, names, refs)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if len(unknown) > 0 && !dryRun {
		bad(fmt.Sprintf("line %d: experiment %s is not archived, and no experiment line of this body has that name", refs[unknown[0]], unknown[0]))
		return
	}
	res, err := a.p.Store.ImportABArchive(r.Context(), p.Project, p.Name, in, dryRun)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	res.UnknownExperiments = unknown
	writeJSON(w, http.StatusOK, res)
}

// abArchiveUnknown answers the experiments refs names that neither the body (names) nor the archive holds, in the
// order of the line that first names each.
func (a *API) abArchiveUnknown(r *http.Request, project string, names, refs map[string]int) ([]string, error) {
	var ask []string
	for e := range refs {
		if _, ok := names[e]; !ok {
			ask = append(ask, e)
		}
	}
	if len(ask) == 0 {
		return nil, nil
	}
	held, err := a.p.Store.ArchivedExperimentNames(r.Context(), project, ask)
	if err != nil {
		return nil, err
	}
	ask = slices.DeleteFunc(ask, func(e string) bool { return slices.Contains(held, e) })
	slices.SortFunc(ask, func(x, y string) int { return refs[x] - refs[y] })
	return ask, nil
}

// abArchiveLine reads line k of an import into in and answers its problem, or "".
func abArchiveLine(line []byte, k int, in *core.ABArchiveImport, names, ids, refs map[string]int) string {
	if msg := jsonbLine(line); msg != "" {
		return msg
	}
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(line, &head); err != nil {
		return err.Error()
	}
	ref := func(experiment string) {
		if _, ok := refs[experiment]; !ok {
			refs[experiment] = k
		}
	}
	switch head.Type {
	case "experiment":
		var l struct {
			Type string `json:"type"`
			core.ABArchiveExperiment
		}
		if msg := abArchiveDecode(line, &l); msg != "" {
			return msg
		}
		e := l.ABArchiveExperiment
		if msg := abArchiveExperiment(e); msg != "" {
			return msg
		}
		if n, ok := names[e.Name]; ok {
			return fmt.Sprintf("experiment %s is on line %d too", e.Name, n)
		}
		if n, ok := ids[e.ExternalID]; ok {
			return fmt.Sprintf("external_id %q is on line %d too", e.ExternalID, n)
		}
		names[e.Name], ids[e.ExternalID], e.Line = k, k, k
		in.Experiments = append(in.Experiments, e)
	case "readout":
		var l struct {
			Type string `json:"type"`
			core.ABArchiveReadout
		}
		if msg := abArchiveDecode(line, &l); msg != "" {
			return msg
		}
		ro := l.ABArchiveReadout
		switch {
		case !core.ValidPromptName(ro.Experiment):
			return abArchiveNameRule("experiment", ro.Experiment)
		case ro.At.IsZero():
			return "at is required"
		case !abArchiveObject(ro.Payload, false):
			return "payload must be a JSON object"
		case ro.ExternalID == "" || !plainText(ro.ExternalID, maxCallField):
			return abArchiveIDRule
		}
		ref(ro.Experiment)
		in.Readouts = append(in.Readouts, ro)
	case "assignment":
		var l struct {
			Type string `json:"type"`
			core.ABArchiveAssignment
		}
		if msg := abArchiveDecode(line, &l); msg != "" {
			return msg
		}
		as := l.ABArchiveAssignment
		switch {
		case !core.ValidPromptName(as.Experiment):
			return abArchiveNameRule("experiment", as.Experiment)
		case as.UnitKey == "" || !plainText(as.UnitKey, maxCallField), as.Arm == "" || !plainText(as.Arm, maxCallField):
			return "unit_key and arm are required: each 1 to 256 bytes of plain text"
		case as.At.IsZero():
			return "at is required"
		case !abArchiveObject(as.Meta, true):
			return "meta must be a JSON object"
		case as.ExternalID == "" || !plainText(as.ExternalID, maxCallField):
			return abArchiveIDRule
		}
		ref(as.Experiment)
		in.Assignments = append(in.Assignments, as)
	default:
		return fmt.Sprintf("type must be experiment, readout or assignment, not %q", head.Type)
	}
	return ""
}

// abArchiveExperiment answers the problem of an experiment line's fields, or "".
func abArchiveExperiment(e core.ABArchiveExperiment) string {
	switch {
	case !core.ValidPromptName(e.Name):
		return abArchiveNameRule("name", e.Name)
	case !core.ValidTenant(e.Tenant):
		return "tenant must be at most 256 bytes of plain text, with no space at either end"
	case e.ExternalID == "" || !plainText(e.ExternalID, maxCallField):
		return abArchiveIDRule
	case e.OriginAt.IsZero():
		return "origin_at is required"
	case len(e.Arms) == 0 || len(e.Arms) > 100:
		return "arms must hold 1 to 100 arms"
	case !abArchiveObject(e.Decision, true):
		return "decision must be a JSON object"
	case !abArchiveObject(e.Meta, true):
		return "meta must be a JSON object"
	}
	for _, f := range []string{e.Kind, e.PrimaryMetric, e.Status, e.OriginBy} {
		if !plainText(f, maxCallField) {
			return "kind, primary_metric, status and origin_by must each be at most 256 bytes of plain text"
		}
	}
	if !plainText(e.Title, abArchiveTextMax) || !plainText(e.Hypothesis, abArchiveTextMax) {
		return fmt.Sprintf("title and hypothesis must each be at most %d bytes of plain text", abArchiveTextMax)
	}
	arms := map[string]bool{}
	for i, arm := range e.Arms {
		if arm.Name == "" || !plainText(arm.Name, maxCallField) || arms[arm.Name] {
			return fmt.Sprintf("arms[%d]: name must be 1 to 256 bytes of plain text, once per experiment", i)
		}
		arms[arm.Name] = true
		if !abArchiveObject(arm.Config, true) {
			return fmt.Sprintf("arms[%d]: config must be a JSON object", i)
		}
	}
	return ""
}

func abArchiveNameRule(field, name string) string {
	return fmt.Sprintf("%s %q must be 1 to 256 bytes: segments of a-z, 0-9, '.', '_' and '-', each starting with a "+
		"letter or digit, joined by '/', with no '..'", field, name)
}

// abArchiveDecode decodes one line into v, refusing unknown fields and a second value, and answers the problem or "".
func abArchiveDecode(line []byte, v any) string {
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err.Error()
	}
	if _, err := dec.Token(); err != io.EOF {
		return "more than one JSON value"
	}
	return ""
}

// abArchiveObject reports whether raw is a JSON object, or, when optional, absent or null.
func abArchiveObject(raw json.RawMessage, optional bool) bool {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || string(t) == "null" {
		return optional
	}
	return t[0] == '{'
}

// GET /admin/v1/ab/archive/{name} answers at most abArchiveMaxReadouts readouts and at most pageBytes of their JSON
// beyond the first: the count alone does not bound it, since an import allows a payload of up to 1 MiB and writeJSON
// writes each '<', '>' or '&' in it as six bytes, so one readout can answer about 6 MB. The store stops reading at
// abArchiveMaxStored bytes of stored payloads, which bounds what a read holds in memory; Postgres writes a jsonb
// payload with a space after each ',' and ':', at most half again its JSON, so that cap never cuts a page short.
const (
	abArchiveMaxReadouts = 5000
	abArchiveMaxStored   = 2 * pageBytes
)

// listABArchive is GET /admin/v1/ab/archive: one page of archived experiments, newest origin_at first, at most limit
// of them and at most pageBytes of JSON beyond the first. An experiment imported before title had a limit can carry a
// title of about 1 MiB, which the answer writes as up to 6 MB. The MCP tool ab_archive_list runs this route
// in-process, so the same caps bound its answer.
func (a *API) listABArchive(w http.ResponseWriter, r *http.Request) {
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	q := r.URL.Query()
	if msg := textFilters(q, "tenant", "kind"); msg != "" {
		bad(msg)
		return
	}
	limit, ok := queryLimit(q.Get("limit"), 500)
	if !ok {
		bad("limit must be a whole number from 1 to 500")
		return
	}
	page, err := a.p.Store.ListABArchive(r.Context(), principal(r).Project,
		core.ABArchiveFilter{Tenant: q.Get("tenant"), Kind: q.Get("kind"), Limit: limit, Cursor: q.Get("cursor")})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	// The experiments cut are still there: the next page starts after the last one kept.
	if n := fitPage(page.Experiments, pageBytes); n < len(page.Experiments) {
		page.Experiments = page.Experiments[:n]
		page.NextCursor = store.ABArchiveCursor(page.Experiments[n-1])
	}
	writeJSON(w, http.StatusOK, page)
}

// getABArchive is GET /admin/v1/ab/archive/{name}: one archived experiment, a page of its readouts, oldest first, and
// its assignments per arm. after, the next_after of the page before, starts the page past that page's last readout.
// The MCP tool ab_archive_show runs this route in-process, so the same caps bound its answer.
func (a *API) getABArchive(w http.ResponseWriter, r *http.Request) {
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	name := r.PathValue("name")
	if !core.ValidPromptName(name) {
		bad(abArchiveNameRule("name", name))
		return
	}
	var after *core.ABArchiveReadoutKey
	if c := r.URL.Query().Get("after"); c != "" {
		key, ok := abArchiveReadAfter(c)
		if !ok {
			bad("after is not a next_after this route gave")
			return
		}
		after = &key
	}
	d, err := a.p.Store.GetABArchive(r.Context(), principal(r).Project, name, after, abArchiveMaxReadouts, abArchiveMaxStored)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	// The readouts stop at pageBytes of JSON as writeJSON writes them; the ones cut are still stored, so the answer
	// says more are, and the next page starts after the last one kept.
	if n := fitPage(d.Readouts, pageBytes); n < len(d.Readouts) {
		d.Readouts, d.ReadoutsTruncated = d.Readouts[:n], true
	}
	if d.ReadoutsTruncated && len(d.Readouts) > 0 {
		d.NextAfter = abArchiveAfter(d.Readouts[len(d.Readouts)-1])
	}
	writeJSON(w, http.StatusOK, d)
}

// abArchiveAfter is the next_after past readout r: base64url of the JSON array [at, external_id], at in RFC 3339 with
// nanoseconds.
func abArchiveAfter(r core.ABArchiveReadout) string {
	b, _ := json.Marshal([2]string{r.At.UTC().Format(time.RFC3339Nano), r.ExternalID})
	return base64.RawURLEncoding.EncodeToString(b)
}

// abArchiveReadAfter reads a next_after abArchiveAfter wrote; an external_id no import could store is refused.
func abArchiveReadAfter(c string) (core.ABArchiveReadoutKey, bool) {
	var k [2]string
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil || json.Unmarshal(b, &k) != nil || k[1] == "" || !plainText(k[1], maxCallField) {
		return core.ABArchiveReadoutKey{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, k[0])
	if err != nil {
		return core.ABArchiveReadoutKey{}, false
	}
	return core.ABArchiveReadoutKey{At: at, ExternalID: k[1]}, true
}
