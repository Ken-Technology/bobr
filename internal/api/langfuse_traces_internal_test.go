// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/langfuse"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// mediaGone holds no media and counts the reads.
type mediaGone struct {
	core.Store
	n *atomic.Int64
}

func (s mediaGone) GetMedia(context.Context, string, string) (core.TraceMedia, []byte, error) {
	s.n.Add(1)
	return core.TraceMedia{}, nil, core.Errorf(core.ErrNotFound, "media does not exist")
}

// TestLangfuseMediaUploadBodyBudget checks that an upload's bytes count against the budget call bodies share: with
// no room it answers 503 without reaching the store, and it gives its share back when it ends.
func TestLangfuseMediaUploadBodyBudget(t *testing.T) {
	box, err := secretbox.New(make([]byte, 32), "trace_media")
	if err != nil {
		t.Fatal(err)
	}
	var reads atomic.Int64
	key := []byte("upload key")
	a := New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, Store: mediaGone{n: &reads}, MediaUploadKey: key, TraceMedia: box})
	old := bodyWait
	t.Cleanup(func() { bodyWait = old })
	bodyWait = 50 * time.Millisecond

	id := langfuse.MediaID(sha256.Sum256([]byte("an image")))
	exp := strconv.FormatInt(fixedClock{}.Now().Add(time.Hour).Unix(), 10)
	q := url.Values{"project": {"demo"}, "expires": {exp}, "token": {hex.EncodeToString(mediaUploadMAC(key, "demo", id, exp))}}
	upload := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("PUT", "/api/public/media/"+id+"/upload?"+q.Encode(), strings.NewReader("an image"))
		r.SetPathValue("id", id)
		rec := httptest.NewRecorder()
		a.langfuseMediaUpload(rec, r)
		return rec
	}

	if !a.bodies.TryAcquire(bodyBudget) { // the test holds the whole budget
		t.Fatal("the budget is not free")
	}
	rec := upload()
	if want := `{"message":"the server is holding too many request bodies; try again","error":"ServiceUnavailableError"}`; rec.Code != http.StatusServiceUnavailable ||
		strings.TrimSpace(rec.Body.String()) != want {
		t.Fatalf("no room: %d %s, want 503 %s", rec.Code, rec.Body, want)
	}
	if reads.Load() != 0 {
		t.Fatal("an upload with no room reached the store")
	}
	a.bodies.Release(bodyBudget)

	if rec = upload(); rec.Code != http.StatusNotFound || reads.Load() != 1 {
		t.Fatalf("with room: %d %s, %d reads, want 404 and 1", rec.Code, rec.Body, reads.Load())
	}
	if !a.bodies.TryAcquire(bodyBudget) {
		t.Fatal("the upload did not give its share back")
	}
	a.bodies.Release(bodyBudget)
}
