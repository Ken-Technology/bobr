// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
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
	"github.com/Ken-Technology/bobr/internal/langfuse"
	"github.com/Ken-Technology/bobr/internal/prompts"
)

// The Langfuse-compatible read API: GET /api/public/v2/prompts/{name} and GET /api/public/v2/prompts answer in
// the shape of Langfuse's v2 public prompt API, so an app that reads prompts with a Langfuse SDK switches to bobr
// by changing the host. Both routes use FormatLangfuse: the key check also takes the key from Basic auth, and
// errors are Langfuse's {"message", "error"}. A fetch only reads the registry: it makes no model call and writes
// no call row. config is served as stored and never routed on.

// langfuseGetPrompt serves GET /api/public/v2/prompts/{name}: one version at label (production when neither label
// nor version is given) or version, with its includes expanded unless resolve=false, and an ETag.
func (a *API) langfuseGetPrompt(w http.ResponseWriter, r *http.Request) {
	ctx, project, name, q := r.Context(), principal(r).Project, r.PathValue("name"), r.URL.Query()
	if !core.ValidObjectName(core.KindPrompt, name) {
		writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", name+" is not a valid prompt name")
		return
	}
	label := q.Get("label")
	if label != "" && q.Get("version") != "" {
		writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", "set label or version, not both")
		return
	}
	var version int64
	if v := q.Get("version"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 || v[0] < '0' || v[0] > '9' { // ParseInt takes a sign: refuse +1
			writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", "version must be a whole number from 1")
			return
		}
		version = n
	}
	resolve := true
	switch v := q.Get("resolve"); {
	case v == "" || strings.EqualFold(v, "true"):
	case strings.EqualFold(v, "false"):
		resolve = false
	default:
		writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", "resolve must be true or false")
		return
	}

	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		a.writeStoreError(w, FormatLangfuse, err)
		return
	}
	if cur, renamed := snap.CurrentName(core.KindPrompt, name); renamed { // a former name answers the current prompt
		w.Header().Add(core.HeaderRenamed, core.RenamedNote(core.KindPrompt, name, cur))
		name = cur
	}
	latest, live := snap.PromptLatest[name]
	if !live {
		writeError(w, FormatLangfuse, http.StatusNotFound, "not_found", fmt.Sprintf("prompt %s does not exist", name))
		return
	}
	if version == 0 {
		if label == "" {
			label = core.DefaultPromptLabel
		}
		if label == core.LatestLabel {
			version = latest
		} else if version = snap.PromptLabels[name][label]; version == 0 {
			writeError(w, FormatLangfuse, http.StatusNotFound, "not_found", fmt.Sprintf("prompt %s has no label %s", name, label))
			return
		}
	}

	changes, err := a.p.Store.GetObjectVersions(ctx, project, core.KindPrompt, []core.ObjectVersionRef{{Name: name, Version: version}})
	if err != nil {
		a.writeStoreError(w, FormatLangfuse, err)
		return
	}
	if len(changes) == 0 {
		writeError(w, FormatLangfuse, http.StatusNotFound, "not_found", fmt.Sprintf("prompt %s has no version %d", name, version))
		return
	}
	var spec core.PromptSpec
	if err := json.Unmarshal(changes[0].After, &spec); err != nil {
		a.writeStoreError(w, FormatLangfuse, fmt.Errorf("prompt %s v%d does not decode: %w", name, version, err))
		return
	}

	out := langfuse.Prompt{Name: name, Version: version, Type: spec.Type, Config: langfuseConfig(spec.Config),
		Labels: langfuseLabels(snap, name, version), Tags: spec.Tags}
	if out.Tags == nil {
		out.Tags = []string{}
	}
	if reason := changes[0].Reason; reason != "" {
		out.CommitMessage = &reason
	}
	if resolve {
		rp := snap.Prompt(core.PromptRef{Name: name, Version: version})
		if rp == nil { // a version the snapshot does not hold: an old one no label or binding names
			if rp, err = prompts.Load(ctx, a.p.Store, project, core.PromptRef{Name: name, Version: version}); err != nil {
				a.writeStoreError(w, FormatLangfuse, err)
				return
			}
		}
		out.Prompt = langfuseTemplate(rp.Type, rp.Text, rp.Messages, false)
	} else {
		out.Prompt = langfuseTemplate(spec.Type, spec.Text, spec.Messages, true)
	}

	// The ETag is a hash of the whole answer, so a new version, label, config, tag or commit message changes it
	// even when the text stays the same. The resolve=false form ends in -raw, so the two forms never share one.
	body, _ := json.Marshal(out) // strings, numbers and JSON values always marshal
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:8])
	if !resolve {
		etag += "-raw"
	}
	etag += `"`
	w.Header().Set("ETag", etag)
	if langfuseNotModified(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// langfuseListPrompts serves GET /api/public/v2/prompts: one page of the live prompts, sorted by name, filtered by
// name (equal), label (held by the prompt; latest matches every prompt) and tag (in the newest version's tags).
func (a *API) langfuseListPrompts(w http.ResponseWriter, r *http.Request) {
	ctx, project, q := r.Context(), principal(r).Project, r.URL.Query()
	page, ok := langfuseQueryInt(q.Get("page"), 1, 1<<31-1)
	if !ok {
		writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", "page must be a whole number from 1")
		return
	}
	limit, ok := langfuseQueryInt(q.Get("limit"), 50, 100)
	if !ok {
		writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", "limit must be a whole number from 1 to 100")
		return
	}
	name, label, tag := q.Get("name"), q.Get("label"), q.Get("tag")

	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		a.writeStoreError(w, FormatLangfuse, err)
		return
	}
	objs, err := a.p.Store.ListObjects(ctx, project, core.KindPrompt)
	if err != nil {
		a.writeStoreError(w, FormatLangfuse, err)
		return
	}
	type match struct {
		obj  core.Object
		spec core.PromptSpec
	}
	var matched []match
	for _, o := range objs {
		if o.Deleted || name != "" && o.Name != name {
			continue
		}
		if _, held := snap.PromptLabels[o.Name][label]; label != "" && label != core.LatestLabel && !held {
			continue
		}
		var spec core.PromptSpec
		if err := json.Unmarshal(o.Spec, &spec); err != nil {
			continue // not a prompt the snapshot serves either
		}
		if tag != "" && !slices.Contains(spec.Tags, tag) {
			continue
		}
		matched = append(matched, match{o, spec})
	}
	slices.SortFunc(matched, func(x, y match) int { return strings.Compare(x.obj.Name, y.obj.Name) })

	meta := langfuse.PageMeta{Page: page, Limit: limit, TotalItems: len(matched), TotalPages: (len(matched) + limit - 1) / limit}
	if page > meta.TotalPages {
		matched = nil
	} else {
		matched = matched[(page-1)*limit : min(page*limit, len(matched))]
	}

	// Every version number of the prompts on the page: a number the store returns no write for was a delete.
	var refs []core.ObjectVersionRef
	for _, m := range matched {
		for v := int64(1); v <= m.obj.Version; v++ {
			refs = append(refs, core.ObjectVersionRef{Name: m.obj.Name, Version: v})
		}
	}
	versions := map[string][]int64{}
	if len(refs) > 0 {
		changes, err := a.p.Store.GetObjectVersions(ctx, project, core.KindPrompt, refs)
		if err != nil {
			a.writeStoreError(w, FormatLangfuse, err)
			return
		}
		for _, c := range changes {
			versions[c.Name] = append(versions[c.Name], c.Version)
		}
	}

	data := make([]langfuse.PromptMeta, 0, len(matched))
	for _, m := range matched {
		vs := versions[m.obj.Name]
		slices.Sort(vs)
		if vs == nil {
			vs = []int64{}
		}
		labels := append(slices.Collect(maps.Keys(snap.PromptLabels[m.obj.Name])), core.LatestLabel)
		slices.Sort(labels)
		tags := m.spec.Tags
		if tags == nil {
			tags = []string{}
		}
		data = append(data, langfuse.PromptMeta{Name: m.obj.Name, Type: m.spec.Type, Versions: vs, Labels: labels, Tags: tags,
			LastUpdatedAt: m.obj.UpdatedAt, LastConfig: langfuseConfig(m.spec.Config)})
	}
	writeJSON(w, http.StatusOK, langfuse.PromptList{Data: data, Meta: meta})
}

// langfuseMessage is one message of a chat prompt in Langfuse's shape. Unlike langfuse.ChatMessage it always
// carries role and content, "" included, as Langfuse's SDKs need both.
type langfuseMessage struct {
	Type    string `json:"type"`
	Role    string `json:"role"`
	Content string `json:"content"`
}

// langfuseTemplate is Langfuse's "prompt": a text prompt's template as a JSON string, or a chat prompt's list of
// messages and placeholders. With asTags, each include is written as a dependency tag (asDependencyTags).
func langfuseTemplate(typ, text string, messages []core.PromptMessage, asTags bool) json.RawMessage {
	edit := func(s string) string {
		if asTags {
			return asDependencyTags(s)
		}
		return s
	}
	var v any = edit(text)
	if typ == "chat" {
		entries := make([]any, len(messages))
		for i, m := range messages {
			if m.Placeholder != "" {
				entries[i] = langfuse.ChatMessage{Type: "placeholder", Name: m.Placeholder}
			} else {
				entries[i] = langfuseMessage{Type: "chatmessage", Role: string(m.Role), Content: edit(m.Content)}
			}
		}
		v = entries
	}
	b, _ := json.Marshal(v) // strings and structs of strings always marshal
	return b
}

// asDependencyTags writes each include of template s as Langfuse's dependency tag: {{> name}} as label production,
// {{> name@label}} as that label, {{> name@vN}} as version N. Every other token stays as written.
func asDependencyTags(s string) string {
	var b strings.Builder
	for _, tok := range core.ScanTemplate(s) {
		if tok.Kind != core.TokenInclude {
			b.WriteString(tok.Text)
			continue
		}
		d := langfuse.Dependency{Name: tok.Name, Label: tok.Label, Version: tok.Version}
		switch {
		case d.Version > 0:
			d.Label = ""
		case d.Label == "":
			d.Label = core.DefaultPromptLabel
		}
		b.WriteString(langfuse.FormatDependency(d))
	}
	return b.String()
}

// langfuseLabels is every label of prompt name that names version, plus latest when it is the newest, sorted;
// never nil.
func langfuseLabels(snap *core.Snapshot, name string, version int64) []string {
	out := []string{}
	for label, v := range snap.PromptLabels[name] {
		if v == version {
			out = append(out, label)
		}
	}
	if snap.PromptLatest[name] == version {
		out = append(out, core.LatestLabel)
	}
	slices.Sort(out)
	return out
}

// langfuseConfig is a version's config as Langfuse serves it: {} when it has none.
func langfuseConfig(c json.RawMessage) json.RawMessage {
	if s := strings.TrimSpace(string(c)); s == "" || s == "null" {
		return json.RawMessage("{}")
	}
	return c
}

// langfuseQueryInt reads a whole-number query value from 1 to most; empty gives def.
func langfuseQueryInt(s string, def, most int) (int, bool) {
	if s == "" {
		return def, true
	}
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 1 && n <= most
}

// langfuseNotModified reports whether an If-None-Match header holds etag: "*", or etag in its list, a weak "W/"
// prefix ignored.
func langfuseNotModified(header, etag string) bool {
	for t := range strings.SplitSeq(header, ",") {
		if t = strings.TrimPrefix(strings.TrimSpace(t), "W/"); t == "*" || t == etag {
			return true
		}
	}
	return false
}
