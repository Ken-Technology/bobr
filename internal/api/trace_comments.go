// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// Comments on traces, spans and sessions. A comment's text is sealed at rest with Parts.TraceComments, bound to
// its project and id, and never logged.

// maxCommentRunes is the longest comment, in characters after trimming.
const maxCommentRunes = 4000

// commentAAD binds a sealed comment body to its row, so a body copied to another row or project does not open.
func commentAAD(project, id string) []byte { return []byte(project + "\x00" + id) }

// commentTarget checks a comment's target: a trace (with an optional span of it) or a session, not both.
// Its message is safe to answer.
func commentTarget(traceID, spanID, sessionID string) string {
	switch {
	case traceID == "" && sessionID == "" && spanID == "":
		return "set trace_id or session_id"
	case traceID != "" && sessionID != "":
		return "set trace_id or session_id, not both"
	case spanID != "" && traceID == "":
		return "span_id needs trace_id"
	case traceID != "" && !traces.ValidTraceID(traceID):
		return "trace_id must be 32 lowercase hex characters, not all zeros"
	case spanID != "" && !traces.ValidSpanID(spanID):
		return "span_id must be 16 lowercase hex characters, not all zeros"
	case sessionID != "" && !plainText(sessionID, maxCallField):
		return "session_id must be at most 256 bytes of valid UTF-8, with no control characters"
	}
	return ""
}

// commentText reports whether text is 1 to 4000 characters of valid UTF-8 with no control character but
// newline and tab.
func commentText(text string) bool {
	n := utf8.RuneCountInString(text)
	return n >= 1 && n <= maxCommentRunes && utf8.ValidString(text) &&
		!strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' })
}

// maxCommentAuthor is the longest author a dated comment may name, in characters.
const maxCommentAuthor = 128

// commentAuthor reports whether s is 1 to 128 characters of valid UTF-8 with no control characters.
func commentAuthor(s string) bool {
	n := utf8.RuneCountInString(s)
	return n >= 1 && n <= maxCommentAuthor && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

// commentDeletable reports whether p may delete a comment the key named postedBy posted, as deleteComment decides:
// a change key deletes the comments it posted, an admin key any. A comment from before posted_by was kept has "".
func commentDeletable(p core.Principal, postedBy string) bool {
	return RoleAtLeast(p.Role, core.RoleAdmin) || RoleAtLeast(p.Role, core.RoleChange) && postedBy != "" && postedBy == p.Name
}

// listComments answers the comments on a trace, a span or a session, text opened, each saying whether the caller
// may delete it.
func (a *API) listComments(w http.ResponseWriter, r *http.Request) {
	box := a.p.TraceComments
	if box == nil {
		a.notBuilt(w, r)
		return
	}
	q := r.URL.Query()
	traceID, spanID, sessionID := q.Get("trace"), q.Get("span"), q.Get("session")
	if msg := commentTarget(traceID, spanID, sessionID); msg != "" {
		adminBadRequest(w, strings.NewReplacer("trace_id", "trace", "span_id", "span", "session_id", "session").Replace(msg))
		return
	}
	p := principal(r)
	project := p.Project
	list, err := a.p.Store.ListComments(r.Context(), project, traceID, spanID, sessionID)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	for i := range list {
		text, err := box.Open(list[i].Sealed, commentAAD(project, list[i].ID))
		if err != nil {
			a.writeStoreError(w, FormatAdmin, errors.New("comment "+list[i].ID+" does not open"))
			return
		}
		list[i].Text = string(text)
		list[i].CanDelete = commentDeletable(p, list[i].PostedBy)
	}
	writeJSON(w, http.StatusOK, struct {
		Comments []core.TraceComment `json:"comments"`
	}{list})
}

// postComment stores a comment, sealed.
func (a *API) postComment(w http.ResponseWriter, r *http.Request) {
	box := a.p.TraceComments
	if box == nil {
		a.notBuilt(w, r)
		return
	}
	var in struct {
		TraceID   string     `json:"trace_id"`
		SpanID    string     `json:"span_id"`
		SessionID string     `json:"session_id"`
		Text      string     `json:"text"`
		At        *time.Time `json:"at"`     // when the comment was first made, elsewhere; admin keys only
		Author    string     `json:"author"` // who made it; admin keys only
	}
	if err := readJSON(w, r, 64<<10, &in); err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	if msg := commentTarget(in.TraceID, in.SpanID, in.SessionID); msg != "" {
		adminBadRequest(w, msg)
		return
	}
	text := strings.TrimSpace(in.Text)
	if !commentText(text) {
		adminBadRequest(w, "text must be 1 to 4000 characters, with no control characters but newline and tab")
		return
	}
	p := principal(r)
	if (in.At != nil || in.Author != "") && !RoleAtLeast(p.Role, core.RoleAdmin) {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", "at and author need an admin key")
		return
	}
	author := p.Name
	if in.Author != "" {
		author = strings.TrimSpace(in.Author)
		if !commentAuthor(author) {
			adminBadRequest(w, "author must be 1 to 128 characters, with no control characters")
			return
		}
	}
	now := a.p.Clock.Now()
	createdAt := now.UTC().Truncate(time.Microsecond)
	if in.At != nil {
		if !pastTime(*in.At, now) {
			adminBadRequest(w, "at must be after 2000-01-01T00:00:00Z and not after now")
			return
		}
		createdAt = in.At.UTC().Truncate(time.Microsecond)
	}
	c := core.TraceComment{ID: core.NewID(), Project: p.Project, TraceID: in.TraceID, SpanID: in.SpanID,
		SessionID: in.SessionID, Author: author, Text: text, CreatedAt: createdAt, PostedBy: p.Name}
	sealed, err := box.Seal([]byte(text), commentAAD(p.Project, c.ID))
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if err := a.p.Store.PutComment(r.Context(), c, sealed); err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	c.CanDelete = commentDeletable(p, c.PostedBy)
	writeJSON(w, http.StatusCreated, c)
}

// deleteComment deletes a comment the caller's key posted, whatever author it names; admin deletes any.
func (a *API) deleteComment(w http.ResponseWriter, r *http.Request) {
	if a.p.TraceComments == nil {
		a.notBuilt(w, r)
		return
	}
	id := r.PathValue("id")
	if !core.ValidID(id) {
		adminBadRequest(w, "id must be a UUID")
		return
	}
	p := principal(r)
	err := a.p.Store.DeleteComment(r.Context(), p.Project, id, p.Name, RoleAtLeast(p.Role, core.RoleAdmin))
	switch {
	case errors.Is(err, core.ErrConflict):
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", err.Error())
	case err != nil:
		a.writeStoreError(w, FormatAdmin, err)
	default:
		writeJSON(w, http.StatusOK, struct {
			ID      string `json:"id"`
			Deleted bool   `json:"deleted"`
		}{id, true})
	}
}
