// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/textdiff"
)

// promptVersion is one entry of GET /admin/v1/prompts/{name}/versions (PromptVersionEntry).
type promptVersion struct {
	Version    int64      `json:"version"`
	ChangeID   int64      `json:"change_id"`
	CreatedAt  time.Time  `json:"created_at"`
	Actor      string     `json:"actor"`
	ActorKind  string     `json:"actor_kind"`
	OnBehalfOf string     `json:"on_behalf_of,omitempty"`
	Reason     string     `json:"reason"`
	RevertOf   *int64     `json:"revert_of,omitempty"`
	OriginAt   *time.Time `json:"origin_at,omitempty"` // when the version was first made, elsewhere
	OriginBy   string     `json:"origin_by,omitempty"`
	Deleted    bool       `json:"deleted"`
	Type       string     `json:"type,omitempty"`
	Labels     []string   `json:"labels"` // the labels on this version now, sorted; [] when none
}

// promptChangePage is how many change rows listPromptVersions reads at a time.
const promptChangePage = 500

// listPromptVersions serves GET /admin/v1/prompts/{name}/versions: the prompt's change rows, newest first, one
// entry per version, each with the labels that name it now. Versions are numbered 1 to N with no gap (a delete is
// a version too), so the next page is before set to the last version of this one, while it is above 1.
func (a *API) listPromptVersions(w http.ResponseWriter, r *http.Request) {
	ctx, project, q := r.Context(), principal(r).Project, r.URL.Query()
	name, err := promptName(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	limit := 50
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "limit must be a number from 1 to 500")
			return
		}
		limit = n
	}
	var before int64
	if v := q.Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "before must be a version, a whole number above 0")
			return
		}
		before = n
	}

	// Read the change rows a page at a time, newest first, keeping those below before, until limit are kept or
	// the rows run out.
	kept := []core.Change{}
	for beforeID, first := int64(0), true; ; first = false {
		page, err := a.p.Store.ListChanges(ctx, project, core.KindPrompt, name, beforeID, promptChangePage)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		if first && len(page) == 0 {
			writeError(w, FormatAdmin, http.StatusNotFound, "not_found", fmt.Sprintf("prompt %s does not exist", name))
			return
		}
		for _, c := range page {
			if (before == 0 || c.Version < before) && len(kept) < limit {
				kept = append(kept, c)
			}
		}
		if len(kept) == limit || len(page) < promptChangePage {
			break
		}
		beforeID = page[len(page)-1].ID
	}

	labels, _, err := a.readLabels(ctx, project, name)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	out := make([]promptVersion, 0, len(kept))
	for _, c := range kept {
		e := promptVersion{Version: c.Version, ChangeID: c.ID, CreatedAt: c.CreatedAt, Actor: c.Actor, ActorKind: c.ActorKind,
			OnBehalfOf: c.OnBehalfOf, Reason: c.Reason, RevertOf: c.RevertOf, OriginAt: c.OriginAt, OriginBy: c.OriginBy, Deleted: isJSONNull(c.After), Labels: []string{}}
		if !e.Deleted {
			var spec core.PromptSpec
			if json.Unmarshal(c.After, &spec) == nil { // a row that does not decode keeps an empty type
				e.Type = spec.Type
			}
		}
		for _, l := range slices.Sorted(maps.Keys(labels)) {
			if labels[l] == c.Version {
				e.Labels = append(e.Labels, l)
			}
		}
		out = append(out, e)
	}
	writeJSON(w, http.StatusOK, struct {
		Name     string          `json:"name"`
		Versions []promptVersion `json:"versions"`
	}{name, out})
}

// diffPrompt serves GET /admin/v1/prompts/{name}/diff: a unified diff of versions from and to, and the variables to
// adds and removes. A text prompt is diffed as its text; a chat prompt as its messages in indented JSON with sorted
// keys, each message holding only its non-empty fields.
func (a *API) diffPrompt(w http.ResponseWriter, r *http.Request) {
	ctx, project, q := r.Context(), principal(r).Project, r.URL.Query()
	name, err := promptName(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	from, errFrom := strconv.ParseInt(q.Get("from"), 10, 64)
	to, errTo := strconv.ParseInt(q.Get("to"), 10, 64)
	if errFrom != nil || errTo != nil || from < 1 || to < 1 {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "from and to must be versions, whole numbers above 0")
		return
	}
	changes, err := a.p.Store.GetObjectVersions(ctx, project, core.KindPrompt,
		[]core.ObjectVersionRef{{Name: name, Version: from}, {Name: name, Version: to}})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	specs := map[int64]core.PromptSpec{}
	for _, c := range changes {
		var spec core.PromptSpec
		if err := json.Unmarshal(c.After, &spec); err != nil {
			a.writeStoreError(w, FormatAdmin, fmt.Errorf("prompt %s v%d does not decode: %w", name, c.Version, err))
			return
		}
		specs[c.Version] = spec
	}
	for _, v := range []int64{from, to} {
		if _, ok := specs[v]; !ok {
			writeError(w, FormatAdmin, http.StatusNotFound, "not_found", fmt.Sprintf("prompt %s has no version %d", name, v))
			return
		}
	}
	fromSpec, toSpec := specs[from], specs[to]
	fromDoc, err := promptDiffDoc(fromSpec)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	toDoc, err := promptDiffDoc(toSpec)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	fromVars, toVars := promptVariableNames(fromSpec), promptVariableNames(toSpec)
	writeJSON(w, http.StatusOK, struct {
		Name             string   `json:"name"`
		From             int64    `json:"from"`
		To               int64    `json:"to"`
		Diff             string   `json:"diff"`
		VariablesAdded   []string `json:"variables_added"`
		VariablesRemoved []string `json:"variables_removed"`
	}{name, from, to, textdiff.Unified("v"+strconv.FormatInt(from, 10), "v"+strconv.FormatInt(to, 10), fromDoc, toDoc),
		namesMissing(toVars, fromVars), namesMissing(fromVars, toVars)})
}

// promptDiffDoc is the text a diff compares for one version: the text of a text prompt; for a chat prompt its
// messages as indented JSON and a final newline. Each message is a map of its non-empty fields (role, content,
// placeholder), so its keys come out sorted, whatever order the struct declares them in.
func promptDiffDoc(spec core.PromptSpec) (string, error) {
	if spec.Type != "chat" {
		return spec.Text, nil
	}
	msgs := make([]map[string]string, 0, len(spec.Messages))
	for _, m := range spec.Messages {
		msg := map[string]string{}
		for k, v := range map[string]string{"role": string(m.Role), "content": m.Content, "placeholder": m.Placeholder} {
			if v != "" {
				msg[k] = v
			}
		}
		msgs = append(msgs, msg)
	}
	b, err := json.MarshalIndent(msgs, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b) + "\n", nil
}

// promptVariableNames is a version's own variables: the names it declares, or else the variables its template uses.
// The variables of its includes are not counted.
func promptVariableNames(spec core.PromptSpec) map[string]bool {
	out := map[string]bool{}
	if len(spec.Variables) > 0 {
		for _, v := range spec.Variables {
			out[v.Name] = true
		}
		return out
	}
	for _, n := range spec.UsedVariables() {
		out[n] = true
	}
	return out
}

// namesMissing is the names in a that are not in b, sorted; [] when none.
func namesMissing(a, b map[string]bool) []string {
	out := []string{}
	for n := range a {
		if !b[n] {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// promptStatsSinceMsg is the error of a since getPromptStats cannot read.
const promptStatsSinceMsg = "since must be an RFC 3339 time like 2026-10-01T15:04:05Z, or hours or days back like 24h or 7d"

// getPromptStats serves GET /admin/v1/prompts/{name}/stats: per version, what its calls did since since (an RFC
// 3339 time, or <n>h or <n>d back from now; default 7d). It reads the ledger only and makes no model call.
func (a *API) getPromptStats(w http.ResponseWriter, r *http.Request) {
	ctx, project := r.Context(), principal(r).Project
	name, err := promptName(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	since, ok := parsePromptSince(r.URL.Query().Get("since"), time.Now())
	if !ok {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", promptStatsSinceMsg)
		return
	}
	if _, err := a.p.Store.GetObject(ctx, project, core.KindPrompt, name); errors.Is(err, core.ErrNotFound) {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", fmt.Sprintf("prompt %s does not exist", name))
		return
	} else if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	rows, err := a.p.Store.PromptStats(ctx, project, name, since)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if rows == nil {
		rows = []core.PromptVersionStats{}
	}
	writeJSON(w, http.StatusOK, struct {
		Name     string                    `json:"name"`
		Since    string                    `json:"since"`
		Versions []core.PromptVersionStats `json:"versions"`
	}{name, since.UTC().Format(time.RFC3339), rows})
}

// maxPromptSinceBack is the most hours or days a since of <n>h or <n>d goes back, which keeps the duration far from
// overflowing.
const maxPromptSinceBack = 100000

// parsePromptSince reads a since: an RFC 3339 time, or a whole number and h or d, that many hours or days before
// now. "" is 7d. The time is cut to a whole second, so the time the stats route filters on is the one it echoes.
func parsePromptSince(v string, now time.Time) (time.Time, bool) {
	if v == "" {
		v = "7d"
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t.Truncate(time.Second), true
	}
	num, unit := v[:len(v)-1], v[len(v)-1]
	n, err := strconv.Atoi(num)
	if err != nil || n < 0 || n > maxPromptSinceBack || strings.TrimLeft(num, "0123456789") != "" {
		return time.Time{}, false
	}
	switch unit {
	case 'h':
		return now.Add(-time.Duration(n) * time.Hour).Truncate(time.Second), true
	case 'd':
		return now.Add(-time.Duration(n) * 24 * time.Hour).Truncate(time.Second), true
	}
	return time.Time{}, false
}
