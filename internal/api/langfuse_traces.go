// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/langfuse"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// The Langfuse-shaped trace routes under /api/public (observability task 53): what a Langfuse SDK built on
// OpenTelemetry sends besides prompt fetches. Its spans go to the OTLP ingest, its scores to the evals score
// store with source feedback, and its media to trace_media through a signed upload link.

const (
	langfuseMaxBody      = 4 << 20 // a scores, ingestion or media body
	langfuseMaxEvents    = 1000    // events in one ingestion batch
	mediaUploadLinkLife  = time.Hour
	msgIngestionOTLPOnly = "bobr takes traces over OTLP: use a Langfuse SDK built on OpenTelemetry"
)

// langfuseOTLP takes OTLP spans as POST /otlp/v1/traces does, on Langfuse's path.
func (a *API) langfuseOTLP(w http.ResponseWriter, r *http.Request) { a.otlpTraces(w, r) }

// langfuseProjects answers the key's project in Langfuse's shape, with the organization the Python SDK's auth check needs.
func (a *API) langfuseProjects(w http.ResponseWriter, r *http.Request) {
	type org struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	type project struct {
		ID           string         `json:"id"`
		Name         string         `json:"name"`
		Metadata     map[string]any `json:"metadata"`
		Organization org            `json:"organization"`
	}
	p := principal(r).Project
	writeJSON(w, http.StatusOK, struct {
		Data []project `json:"data"`
	}{[]project{{ID: p, Name: p, Metadata: map[string]any{}, Organization: org{ID: "bobr", Name: "bobr"}}}})
}

// langfuseBody decodes a body of at most 4 MiB, one JSON value, into v, ignoring fields it does not know (the SDKs
// add fields over time). It writes the error and answers false when the body does not decode.
func langfuseBody(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, langfuseMaxBody))
	err := dec.Decode(v)
	if err == nil {
		if _, err = dec.Token(); err == io.EOF {
			return true
		} else if err == nil {
			err = errors.New("data after the JSON value")
		}
	}
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeError(w, FormatLangfuse, http.StatusRequestEntityTooLarge, "too_large", "the body is larger than 4 MiB")
	case errors.Is(err, io.EOF):
		writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", "the body is empty; send JSON")
	default:
		writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", "the body is not the JSON this route takes: "+err.Error())
	}
	return false
}

// scoreFromLangfuse maps a Langfuse score to an evals score input and checks it as POST /v1/scores does. The error
// is the score's problem.
func scoreFromLangfuse(s langfuse.Score) (scoreInput, error) {
	bad := func(msg string) (scoreInput, error) { return scoreInput{}, core.Errorf(core.ErrInvalid, "%s", msg) }
	var num *float64
	var str *string
	if v := bytes.TrimSpace(s.Value); len(v) > 0 && string(v) != "null" {
		var f float64
		var x string
		switch {
		case json.Unmarshal(v, &f) == nil:
			num = &f
		case json.Unmarshal(v, &x) == nil:
			str = &x
		default:
			return bad("value must be a number or a string")
		}
	}
	in := scoreInput{TraceID: s.TraceID, SpanID: s.ObservationID, SessionID: s.SessionID, Name: s.Name, Comment: s.Comment}
	switch s.DataType {
	case "TEXT", "CORRECTION":
		return bad("dataType " + s.DataType + " is not supported: bobr scores are numbers or choices")
	case "NUMERIC":
		if num == nil {
			return bad("dataType NUMERIC needs a number value")
		}
		in.Value = num
	case "BOOLEAN":
		if num == nil || *num != 0 && *num != 1 {
			return bad("dataType BOOLEAN needs value 0 or 1")
		}
		in.Value = num
	case "CATEGORICAL":
		if in.Choice = str; str == nil {
			in.Choice = s.StringValue
		}
		if in.Choice == nil {
			return bad("dataType CATEGORICAL needs a string value or stringValue")
		}
	case "":
		in.Value, in.Choice = num, str
		if num == nil && str == nil {
			in.Choice = s.StringValue
		}
	default:
		return bad("dataType must be NUMERIC, CATEGORICAL or BOOLEAN")
	}
	if s.DatasetRunID != "" {
		return bad("scores on dataset runs are not supported")
	}
	// The target, in Langfuse's names: checkScore's messages name bobr's fields.
	switch {
	case s.ObservationID != "" && s.TraceID == "":
		return bad("observationId needs traceId")
	case s.TraceID == "" && s.SessionID == "":
		return bad("set traceId or sessionId")
	case s.TraceID != "" && s.SessionID != "":
		return bad("set traceId or sessionId, not both")
	case s.TraceID != "" && !traces.ValidTraceID(s.TraceID):
		return bad("traceId must be 32 lowercase hex characters, not all zeros")
	case s.ObservationID != "" && !traces.ValidSpanID(s.ObservationID):
		return bad("observationId must be 16 lowercase hex characters, not all zeros")
	case !plainText(s.SessionID, maxCallField):
		return bad("sessionId must be at most 256 bytes of valid UTF-8, with no control characters")
	}
	if s.ID != "" {
		in.ExternalID = "langfuse:" + s.ID
	}
	return in, checkScore(in)
}

// langfuseScores takes one score (200 {"id"}) or a list of them: 202 {"message":"Accepted"} when every one was
// stored, else 207 with the refused ones' problems, the valid ones stored.
func (a *API) langfuseScores(w http.ResponseWriter, r *http.Request) {
	var raw json.RawMessage
	if !langfuseBody(w, r, &raw) {
		return
	}
	project := principal(r).Project
	switch t := bytes.TrimSpace(raw); {
	case len(t) > 0 && t[0] == '{':
		var s langfuse.Score
		if err := json.Unmarshal(t, &s); err != nil {
			writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", "the body is not a Langfuse score: "+err.Error())
			return
		}
		in, err := scoreFromLangfuse(s)
		if err != nil {
			writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", err.Error())
			return
		}
		stored, err := a.storeScores(r.Context(), project, []scoreInput{in}, core.ScoreSourceFeedback)
		if err != nil {
			a.writeStoreError(w, FormatLangfuse, err)
			return
		}
		id := s.ID
		if id == "" {
			id = stored[0].ID
		}
		writeJSON(w, http.StatusOK, map[string]string{"id": id})
	case len(t) > 0 && t[0] == '[':
		var list []json.RawMessage // each on its own, so one bad score refuses only itself
		if err := json.Unmarshal(t, &list); err != nil {
			writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", "the body is not a list of scores: "+err.Error())
			return
		}
		if len(list) > scoresMaxRows {
			writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", fmt.Sprintf("send at most %d scores a request", scoresMaxRows))
			return
		}
		res := langfuse.ScoreBatchResult{Errors: []langfuse.Message{}}
		var valid []scoreInput
		for i, item := range list {
			var s langfuse.Score
			in, err := scoreInput{}, json.Unmarshal(item, &s)
			if err != nil {
				err = errors.New("the score is not a Langfuse score: " + err.Error())
			} else {
				in, err = scoreFromLangfuse(s)
			}
			if err != nil {
				res.Errors = append(res.Errors, langfuse.Message{Message: fmt.Sprintf("scores[%d]: %s", i, err)})
				continue
			}
			valid = append(valid, in)
		}
		if len(valid) > 0 {
			if _, err := a.storeScores(r.Context(), project, valid, core.ScoreSourceFeedback); err != nil {
				a.writeStoreError(w, FormatLangfuse, err)
				return
			}
		}
		if len(res.Errors) == 0 {
			writeJSON(w, http.StatusAccepted, langfuse.Message{Message: "Accepted"})
			return
		}
		res.Accepted, res.Rejected = len(valid), len(res.Errors)
		writeJSON(w, http.StatusMultiStatus, res)
	default:
		writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", "the body must be a score or an array of scores")
	}
}

// langfuseIngestion takes a Langfuse ingestion batch: score-create events become scores; every other event is
// refused on its own, since bobr takes traces over OTLP. The answer is always 207.
func (a *API) langfuseIngestion(w http.ResponseWriter, r *http.Request) {
	var batch langfuse.IngestionBatch
	if !langfuseBody(w, r, &batch) {
		return
	}
	if len(batch.Batch) > langfuseMaxEvents {
		writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", fmt.Sprintf("send at most %d events a request", langfuseMaxEvents))
		return
	}
	ans := langfuse.IngestionAnswer{Successes: []langfuse.IngestionSuccess{}, Errors: []langfuse.IngestionError{}}
	refuse := func(id string, status int, msg string) {
		ans.Errors = append(ans.Errors, langfuse.IngestionError{ID: id, Status: status, Message: msg, Error: langfuseErrorName(status)})
	}
	var ins []scoreInput
	var ids []string
	for _, ev := range batch.Batch {
		if ev.Type != "score-create" {
			refuse(ev.ID, http.StatusBadRequest, msgIngestionOTLPOnly)
			continue
		}
		var s langfuse.Score
		if err := json.Unmarshal(ev.Body, &s); err != nil {
			refuse(ev.ID, http.StatusBadRequest, "the body is not a Langfuse score: "+err.Error())
			continue
		}
		in, err := scoreFromLangfuse(s)
		if err != nil {
			refuse(ev.ID, http.StatusBadRequest, err.Error())
			continue
		}
		ins, ids = append(ins, in), append(ids, ev.ID)
	}
	if len(ins) > 0 {
		if _, err := a.storeScores(r.Context(), principal(r).Project, ins, core.ScoreSourceFeedback); err != nil {
			// The store's text, as writeStoreError shows it: a refusal's own words, else no internals.
			a.p.Log.Error("langfuse ingestion: scores not stored", "err", err)
			msg := "internal error; the server log has the details"
			if errors.Is(err, core.ErrInvalid) || errors.Is(err, core.ErrForbidden) || errors.Is(err, core.ErrConflict) {
				msg = err.Error()
			}
			for _, id := range ids {
				refuse(id, http.StatusInternalServerError, msg)
			}
		} else {
			for _, id := range ids {
				ans.Successes = append(ans.Successes, langfuse.IngestionSuccess{ID: id, Status: http.StatusCreated})
			}
		}
	}
	writeJSON(w, http.StatusMultiStatus, ans)
}

// checkMediaStart answers the SHA-256 a media start names, or the problem of the start.
func checkMediaStart(in langfuse.MediaStart) (sum [32]byte, problem string) {
	mt, _, err := mime.ParseMediaType(in.ContentType)
	typ, sub, _ := strings.Cut(mt, "/")
	digest, sumErr := base64.StdEncoding.DecodeString(in.SHA256Hash)
	switch {
	case in.DatasetID != "" || in.DatasetItemID != "":
		return sum, "bobr does not store dataset media"
	case !traces.ValidTraceID(in.TraceID):
		return sum, "traceId must be 32 lowercase hex characters, not all zeros"
	case in.ObservationID != "" && !traces.ValidSpanID(in.ObservationID):
		return sum, "observationId must be 16 lowercase hex characters, not all zeros"
	case err != nil || len(in.ContentType) > 255 || typ == "" || sub == "":
		return sum, "contentType must be a media type"
	case in.ContentLength < 1 || in.ContentLength > traces.MediaMaxBytes:
		return sum, fmt.Sprintf("contentLength must be 1 to %d bytes", traces.MediaMaxBytes)
	case sumErr != nil || len(digest) != sha256.Size:
		return sum, "sha256Hash must be the base64 of a SHA-256 digest"
	case in.Field != "input" && in.Field != "output" && in.Field != "metadata":
		return sum, "field must be input, output or metadata"
	}
	return [32]byte(digest), ""
}

// langfuseMediaStart answers the SDK's own media id and, when the project has no bytes for that SHA-256 yet, a
// signed upload link good for an hour.
func (a *API) langfuseMediaStart(w http.ResponseWriter, r *http.Request) {
	if a.p.MediaUploadKey == nil || a.p.TraceMedia == nil {
		a.notBuilt(w, r)
		return
	}
	var in langfuse.MediaStart
	if !langfuseBody(w, r, &in) {
		return
	}
	sum, problem := checkMediaStart(in)
	if problem != "" {
		writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", problem)
		return
	}
	ctx, project := r.Context(), principal(r).Project
	if in.ObservationID != "" {
		key := [2]string{in.TraceID, in.ObservationID}
		sensitive, err := a.p.Store.SensitiveSpans(ctx, project, [][2]string{key})
		if err != nil {
			a.writeStoreError(w, FormatLangfuse, err)
			return
		}
		if sensitive[key] {
			writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", "media is not kept on a sensitive span")
			return
		}
	}
	now := a.p.Clock.Now()
	mt, _, _ := mime.ParseMediaType(in.ContentType)
	id, existed, err := a.p.Store.PutMedia(ctx, core.TraceMedia{Project: project, TraceID: in.TraceID, SpanID: in.ObservationID,
		ContentType: mt, Size: in.ContentLength, SHA256: hex.EncodeToString(sum[:]), Source: core.MediaSourceUpload,
		ExpiresAt: traces.MediaExpiry(a.ingestSnapshot(project).Settings.CaptureDays, now)}, nil)
	if err != nil {
		a.writeStoreError(w, FormatLangfuse, err)
		return
	}
	ans := langfuse.MediaStartAnswer{MediaID: langfuse.MediaID(sum)}
	if existed {
		_, sealed, err := a.p.Store.GetMedia(ctx, project, id)
		if err != nil {
			a.writeStoreError(w, FormatLangfuse, err)
			return
		}
		if sealed != nil {
			writeJSON(w, http.StatusOK, ans)
			return
		}
	}
	link := mediaUploadURL(r, a.p.PublicURL, a.p.MediaUploadKey, project, ans.MediaID, now.Add(mediaUploadLinkLife))
	ans.UploadURL = &link
	writeJSON(w, http.StatusOK, ans)
}

// mediaUploadURL is the signed upload link of a media item, on BOBR_PUBLIC_URL when it is set (a proxy may rewrite
// Host), else on the host the request came to.
func mediaUploadURL(r *http.Request, publicURL string, key []byte, project, mediaID string, expires time.Time) string {
	base := strings.TrimRight(publicURL, "/")
	if base == "" {
		scheme := "http"
		if proto, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ","); r.TLS != nil || strings.EqualFold(strings.TrimSpace(proto), "https") {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}
	exp := strconv.FormatInt(expires.Unix(), 10)
	q := url.Values{"project": {project}, "expires": {exp}, "token": {hex.EncodeToString(mediaUploadMAC(key, project, mediaID, exp))}}
	return base + "/api/public/media/" + url.PathEscape(mediaID) + "/upload?" + q.Encode()
}

// mediaUploadMAC is the HMAC-SHA256 an upload link carries as its token: project, media id and expiry.
func mediaUploadMAC(key []byte, project, mediaID, expires string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(project + "\n" + mediaID + "\n" + expires))
	return m.Sum(nil)
}

// langfuseMediaUpload takes a media item's bytes; the signed token in the query stands for the key. The bytes must
// match the start's SHA-256; they are sealed as span media is. While it reads them, the upload holds their size
// of the budget call bodies share (Parts.BodyBudget), so parallel uploads cannot run the process out of memory:
// it waits up to 5 seconds for room, else answers 503.
func (a *API) langfuseMediaUpload(w http.ResponseWriter, r *http.Request) {
	if a.p.MediaUploadKey == nil || a.p.TraceMedia == nil {
		a.notBuilt(w, r)
		return
	}
	id, q := r.PathValue("id"), r.URL.Query()
	project, expires := q.Get("project"), q.Get("expires")
	token, err := hex.DecodeString(q.Get("token"))
	if err != nil || !hmac.Equal(token, mediaUploadMAC(a.p.MediaUploadKey, project, id, expires)) {
		writeError(w, FormatLangfuse, http.StatusForbidden, "forbidden", "the upload link is not valid")
		return
	}
	now := a.p.Clock.Now()
	if exp, err := strconv.ParseInt(expires, 10, 64); err != nil || exp < now.Unix() {
		writeError(w, FormatLangfuse, http.StatusForbidden, "forbidden", "the upload link has expired")
		return
	}
	budget := a.p.BodyBudget
	if budget <= 0 {
		budget = bodyBudget
	}
	hold := min(int64(traces.MediaMaxBytes), budget)
	if r.ContentLength >= 0 {
		hold = min(hold, r.ContentLength) // net/http ends the body there
	}
	wait, cancel := context.WithTimeout(r.Context(), bodyWait)
	err = a.bodies.Acquire(wait, hold)
	cancel()
	if err != nil {
		writeError(w, FormatLangfuse, http.StatusServiceUnavailable, "limited", "the server is holding too many request bodies; try again")
		return
	}
	defer a.bodies.Release(hold)
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, traces.MediaMaxBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, FormatLangfuse, http.StatusRequestEntityTooLarge, "too_large", "media is larger than 10 MiB")
		} else {
			writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", "the body could not be read")
		}
		return
	}
	ctx := r.Context()
	m, held, err := a.p.Store.GetMedia(ctx, project, id)
	switch {
	case err != nil:
		a.writeStoreError(w, FormatLangfuse, err)
		return
	case held != nil:
		w.WriteHeader(http.StatusOK)
		return
	}
	// The SHA-256 names the bytes, so a first start that named the wrong length cannot block the right bytes.
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != m.SHA256 {
		msg := "the upload's SHA-256 does not match its start"
		if int64(len(data)) != m.Size {
			msg = fmt.Sprintf("the upload has %d bytes; its start named %d", len(data), m.Size)
		}
		writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", msg)
		return
	}
	sealed, err := a.p.TraceMedia.Seal(data, traces.MediaAAD(project, m.SHA256))
	if err == nil {
		err = a.p.Store.MarkMediaUploaded(ctx, project, m.ID, sealed, now)
	}
	if err != nil {
		a.writeStoreError(w, FormatLangfuse, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// langfuseMediaPatch records how a media upload went: a failed one is logged by its status alone; 204.
func (a *API) langfuseMediaPatch(w http.ResponseWriter, r *http.Request) {
	if a.p.MediaUploadKey == nil || a.p.TraceMedia == nil {
		a.notBuilt(w, r)
		return
	}
	id := r.PathValue("id")
	if !langfuse.IsMediaID(id) && !core.ValidID(id) {
		writeError(w, FormatLangfuse, http.StatusBadRequest, "invalid", "the media id must be a Langfuse media id or a UUID")
		return
	}
	var in langfuse.MediaPatch
	if !langfuseBody(w, r, &in) {
		return
	}
	project := principal(r).Project
	if _, _, err := a.p.Store.GetMedia(r.Context(), project, id); err != nil {
		a.writeStoreError(w, FormatLangfuse, err)
		return
	}
	if in.UploadHTTPStatus < 200 || in.UploadHTTPStatus > 299 { // never uploadHttpError: it may hold anything
		a.p.Log.Warn("langfuse media upload failed", "project", project, "media", id, "status", in.UploadHTTPStatus)
	}
	w.WriteHeader(http.StatusNoContent)
}
