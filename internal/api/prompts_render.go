// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/prompts"
)

// renderBody is the body of POST /admin/v1/prompts/render (RenderPromptRequest).
type renderBody struct {
	Name      string          `json:"name"`
	Version   int64           `json:"version,omitempty"`
	Label     string          `json:"label,omitempty"`
	Spec      json.RawMessage `json:"spec,omitempty"`      // an unsaved draft
	Variables json.RawMessage `json:"variables,omitempty"` // read with core.ParseVariables
	Messages  []core.Message  `json:"messages,omitempty"`
}

// renderAnswer is the answer of POST /admin/v1/prompts/render (RenderPromptResult).
type renderAnswer struct {
	Name            string                  `json:"name"`
	Version         int64                   `json:"version"`
	Label           string                  `json:"label,omitempty"`
	Type            string                  `json:"type"`
	Text            string                  `json:"text,omitempty"`     // a text prompt's render
	System          []core.ContentPart      `json:"system,omitempty"`   // a chat prompt's system parts
	Messages        []core.Message          `json:"messages,omitempty"` // the request's messages after the fill
	Missing         []string                `json:"missing"`
	CacheablePrefix int                     `json:"cacheable_prefix"`
	Variables       []core.PromptVariable   `json:"variables"`
	Includes        []core.PromptVersionRef `json:"includes,omitempty"`
	Hash            string                  `json:"hash"`
}

// fetchedPromptList is the answer of GET /v1/prompts (FetchedPromptList).
type fetchedPromptList struct {
	Label   string                 `json:"label"`
	Prompts []*core.ResolvedPrompt `json:"prompts"`
}

// renderPrompt serves POST /admin/v1/prompts/render: a saved version, a label's version or an unsaved draft, filled
// with the given variables and messages by the same filler a call uses, so the answer is what a vendor would
// receive. A missing required variable does not fail the render: it is listed in missing and left in the output
// as {{name}}. No model is called, nothing is written, and no value is logged.
func (a *API) renderPrompt(w http.ResponseWriter, r *http.Request) {
	var body renderBody
	if err := readJSON(w, r, 1<<20, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if string(bytes.TrimSpace(body.Spec)) == "null" {
		body.Spec = nil
	}
	set := 0
	for _, isSet := range []bool{body.Version != 0, body.Label != "", body.Spec != nil} {
		if isSet {
			set++
		}
	}
	var problem string
	switch {
	case !core.ValidObjectName(core.KindPrompt, body.Name):
		problem = fmt.Sprintf("name %q is not a prompt name: segments of a-z, 0-9, '.', '_' and '-' joined by /", body.Name)
	case set > 1:
		problem = "set one of version, label and spec, not more"
	case body.Version < 0:
		problem = "version must be 1 or more"
	}
	if problem != "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", problem)
		return
	}

	// The variables are read before the prompt, so a bad value costs no read and is 400 whatever the name.
	values, err := core.ParseVariables(body.Variables)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}

	ctx, project := r.Context(), principal(r).Project
	var rp *core.ResolvedPrompt
	if body.Spec != nil {
		var spec core.PromptSpec
		dec := json.NewDecoder(bytes.NewReader(body.Spec))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&spec); err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "spec is not a prompt spec: "+err.Error())
			return
		}
		rp, err = prompts.LoadDraft(ctx, a.p.Store, project, body.Name, spec)
	} else {
		// An empty label and no version is production; Load reads latest as the newest version.
		rp, err = prompts.Load(ctx, a.p.Store, project, core.PromptRef{Name: body.Name, Label: body.Label, Version: body.Version})
	}
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}

	// Fill refuses a missing required variable, so each takes its own placeholder as the value. Values are never
	// scanned again, so the placeholder shows where the value would go.
	missing := prompts.Missing(rp, values)
	if len(missing) > 0 {
		values = maps.Clone(values)
		if values == nil {
			values = map[string]string{}
		}
		for _, name := range missing {
			values[name] = "{{" + name + "}}"
		}
	}

	req := &core.Request{Messages: body.Messages, Variables: values}
	if _, err := a.p.Prompts.Fill(prompts.WithDraft(ctx, rp), &core.Resolved{Prompt: rp}, req, ""); err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}

	ans := renderAnswer{
		Name: rp.Name, Version: rp.Version, Label: rp.Label, Type: rp.Type, Messages: req.Messages,
		Missing: missing, CacheablePrefix: cacheablePrefix(rp), Variables: rp.Variables, Includes: rp.Includes, Hash: rp.Hash,
	}
	if ans.Missing == nil {
		ans.Missing = []string{}
	}
	switch rp.Type {
	case "text":
		if len(req.System) > 0 {
			ans.Text = req.System[0].Text // the fill puts a text prompt first
		}
	default:
		ans.System = req.System
	}
	writeJSON(w, http.StatusOK, ans)
}

// cacheablePrefix is how many UTF-8 bytes of p's expanded template come before its first variable (the
// RenderPromptResult contract counts bytes): in a text prompt's text, or in a chat prompt's message contents taken
// in order and joined with "\n", up to the first variable or placeholder message. The whole length when there is
// neither.
func cacheablePrefix(p *core.ResolvedPrompt) int {
	if p.Type != "chat" {
		n, _ := plainPrefix(p.Text)
		return n
	}
	n := 0
	for i, m := range p.Messages {
		if m.Placeholder != "" {
			return n
		}
		if i > 0 {
			n++ // the "\n" that joins it to the message before
		}
		k, stopped := plainPrefix(m.Content)
		n += k
		if stopped {
			return n
		}
	}
	return n
}

// plainPrefix is the length in bytes of the tokens of template s before its first variable, and whether s holds
// a variable.
func plainPrefix(s string) (int, bool) {
	n := 0
	for _, tok := range core.ScanTemplate(s) {
		if tok.Kind == core.TokenVariable {
			return n, true
		}
		n += len(tok.Text)
	}
	return n, false
}

// fetchPrompt serves GET /v1/prompts/{name}: one prompt, expanded, at label (default production, latest the
// newest version) or version, from the snapshot. Only a version the snapshot does not hold is read from the store.
// A former name of a renamed prompt answers the prompt it was renamed to, with X-Bobr-Renamed.
// The ETag is promptTag of the prompt; If-None-Match holding it answers 304.
func (a *API) fetchPrompt(w http.ResponseWriter, r *http.Request) {
	name, err := promptName(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	q := r.URL.Query()
	ref := core.PromptRef{Name: name, Label: q.Get("label")}
	if s := q.Get("version"); s != "" {
		v, err := strconv.ParseInt(s, 10, 64)
		switch {
		case ref.Label != "":
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "set label or version, not both")
			return
		case err != nil || v < 1:
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", fmt.Sprintf("version must be a whole number, 1 or more, not %q", s))
			return
		}
		ref.Version = v
	} else if ref.Label == "" {
		ref.Label = core.DefaultPromptLabel
	}

	project := principal(r).Project
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	// A former name of a renamed prompt answers the prompt under its current name, and says so.
	if cur, renamed := snap.CurrentName(core.KindPrompt, name); renamed {
		w.Header().Add(core.HeaderRenamed, core.RenamedNote(core.KindPrompt, name, cur))
		name, ref.Name = cur, cur
	}
	// A prompt or a label the snapshot does not know is not found; the store is not read for it.
	if _, ok := snap.PromptLatest[name]; !ok {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "prompt "+name+" does not exist")
		return
	}
	if _, ok := snap.PromptLabels[name][ref.Label]; ref.Label != "" && ref.Label != core.LatestLabel && !ok {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "prompt "+name+" has no label "+ref.Label)
		return
	}
	rp := snap.Prompt(ref) // latest is held under its own key, so its Label is latest
	if rp == nil {
		// An old version no label or binding holds, or one the snapshot left out: Load expands it as the snapshot
		// does, or says why it cannot.
		if rp, err = prompts.Load(r.Context(), a.p.Store, project, ref); err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
	}
	writeTagged(w, r, promptTag(rp), rp)
}

// promptTag is the ETag of one fetched prompt: the first 16 hex characters of the SHA-256 of "<version> <hash>".
// The hash covers only the template, so two versions with the same template share it; the version in the tag
// makes a label moved between them answer 200 with the new version, not 304. SDKs store a preloaded prompt
// under this tag (rule P3 of sdk/testcases/README.md).
func promptTag(rp *core.ResolvedPrompt) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d %s", rp.Version, rp.Hash)))
	return hex.EncodeToString(sum[:])[:16]
}

// fetchPrompts serves GET /v1/prompts: every prompt at label (default production; latest is each prompt's newest
// version) whose name starts with prefix, sorted by name, from the snapshot. A prompt the snapshot left out is
// left out here too. The ETag is the first 16 hex characters of the SHA-256 of the lines "<name> <version> <hash>\n".
func (a *API) fetchPrompts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	label, prefix := q.Get("label"), q.Get("prefix")
	if label == "" {
		label = core.DefaultPromptLabel
	}
	snap, err := a.p.Registry.Snapshot(principal(r).Project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	var names []string
	for name := range snap.PromptLatest {
		if _, ok := snap.PromptLabels[name][label]; (ok || label == core.LatestLabel) && strings.HasPrefix(name, prefix) {
			names = append(names, name)
		}
	}
	slices.Sort(names)

	list := fetchedPromptList{Label: label, Prompts: []*core.ResolvedPrompt{}}
	h := sha256.New()
	for _, name := range names {
		rp := snap.Prompt(core.PromptRef{Name: name, Label: label})
		if rp == nil {
			continue // the snapshot logged why it left this version out
		}
		list.Prompts = append(list.Prompts, rp)
		fmt.Fprintf(h, "%s %d %s\n", name, rp.Version, rp.Hash)
	}
	writeTagged(w, r, hex.EncodeToString(h.Sum(nil))[:16], list)
}

// writeTagged answers v as JSON with the ETag "<tag>", or 304 with no body when If-None-Match holds that ETag or
// *. Both carry Cache-Control: no-cache, so a client revalidates before it uses a stored copy.
func writeTagged(w http.ResponseWriter, r *http.Request, tag string, v any) {
	etag := `"` + tag + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	for _, header := range r.Header.Values("If-None-Match") {
		for _, have := range strings.Split(header, ",") {
			if have = strings.TrimSpace(have); have == "*" || strings.TrimPrefix(have, "W/") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, v)
}
