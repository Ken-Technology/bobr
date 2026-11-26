// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// mediaItem is a data URI item of trace traceT with the given SHA-256 letter, expiring at exp.
func mediaItem(project, sum string, exp time.Time) core.TraceMedia {
	return core.TraceMedia{Project: project, TraceID: traceT, SpanID: "b7ad6b7169203331", ContentType: "image/png", Size: 3,
		SHA256: strings.Repeat(sum, 64), Source: core.MediaSourceDataURI, ExpiresAt: exp}
}

func putMediaItem(t *testing.T, st *store.PG, m core.TraceMedia, sealed []byte) (string, bool) {
	t.Helper()
	id, existed, err := st.PutMedia(context.Background(), m, sealed)
	if err != nil {
		t.Fatal(err)
	}
	return id, existed
}

func getMedia(t *testing.T, st *store.PG, project, id string) (core.TraceMedia, []byte) {
	t.Helper()
	m, sealed, err := st.GetMedia(context.Background(), project, id)
	if err != nil {
		t.Fatal(err)
	}
	return m, sealed
}

// One copy per project by SHA-256: the second put answers the first id, keeps the later expiry and fills null bytes.
func TestPutMedia(t *testing.T) {
	st := testdb.Store(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	early, late := now.Add(24*time.Hour), now.Add(30*24*time.Hour)

	id, existed := putMediaItem(t, st, mediaItem("demo", "a", late), nil)
	if !core.ValidID(id) || existed {
		t.Fatalf("first put: %q, existed %v", id, existed)
	}
	m, sealed := getMedia(t, st, "demo", id)
	want := mediaItem("demo", "a", late)
	want.ID, want.CreatedAt = id, m.CreatedAt
	if !m.ExpiresAt.Equal(late) {
		t.Fatalf("expires %s, want %s", m.ExpiresAt, late)
	}
	want.ExpiresAt = m.ExpiresAt
	if m != want || sealed != nil || m.CreatedAt.IsZero() {
		t.Fatalf("stored %+v %v, want %+v and no bytes", m, sealed, want)
	}

	// The same item again, with bytes and an earlier expiry: the same id, the bytes filled, the later expiry kept.
	again := mediaItem("demo", "a", early)
	again.ID = core.NewID() // a caller's id does not replace the stored one
	if id2, existed := putMediaItem(t, st, again, []byte("one")); id2 != id || !existed {
		t.Fatalf("second put: %q existed %v, want %q existed", id2, existed, id)
	}
	if m, sealed = getMedia(t, st, "demo", id); !m.ExpiresAt.Equal(late) || string(sealed) != "one" {
		t.Fatalf("after the second put: expires %s, bytes %q", m.ExpiresAt, sealed)
	}
	// A later expiry moves it; bytes already stored stay.
	later := late.Add(48 * time.Hour)
	if id3, existed := putMediaItem(t, st, mediaItem("demo", "a", later), []byte("two")); id3 != id || !existed {
		t.Fatalf("third put: %q existed %v", id3, existed)
	}
	if m, sealed = getMedia(t, st, "demo", id); !m.ExpiresAt.Equal(later) || string(sealed) != "one" {
		t.Fatalf("after the third put: expires %s, bytes %q", m.ExpiresAt, sealed)
	}

	// Another project keeps its own copy.
	other, existed := putMediaItem(t, st, mediaItem("other", "a", late), []byte("x"))
	if other == id || existed {
		t.Fatalf("other project: %q existed %v", other, existed)
	}
	// Another SHA-256 in the same project is a new item.
	if id4, existed := putMediaItem(t, st, mediaItem("demo", "b", late), nil); id4 == id || existed {
		t.Fatalf("another sha256: %q existed %v", id4, existed)
	}
	var n int
	if err := st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM trace_media`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("%d rows, %v; want 3", n, err)
	}
}

// Another project's item, an expired item and an id that is not a UUID are not found.
func TestGetMedia(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	now := time.Now().UTC()
	id, _ := putMediaItem(t, st, mediaItem("demo", "a", now.Add(time.Hour)), []byte("sealed"))
	expired, _ := putMediaItem(t, st, mediaItem("demo", "b", now.Add(-time.Second)), []byte("sealed"))
	for _, c := range []struct{ project, id string }{{"other", id}, {"demo", expired}, {"demo", "m1"}, {"demo", core.NewID()}} {
		_, _, err := st.GetMedia(ctx, c.project, c.id)
		if !errors.Is(err, core.ErrNotFound) || err.Error() != "media "+c.id+" does not exist" {
			t.Errorf("%s %s: %v, want not found", c.project, c.id, err)
		}
	}
	if _, sealed := getMedia(t, st, "demo", id); !bytes.Equal(sealed, []byte("sealed")) {
		t.Fatalf("bytes %q", sealed)
	}
	upper, _ := getMedia(t, st, "demo", strings.ToUpper(id))
	if upper.ID != id {
		t.Fatalf("an upper-case id answers %q", upper.ID)
	}
}

// An upload fills the bytes and the time once; an unknown id is not found.
func TestMarkMediaUploaded(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	m := mediaItem("demo", "a", now.Add(time.Hour))
	m.Source = core.MediaSourceUpload
	id, _ := putMediaItem(t, st, m, nil)
	if err := st.MarkMediaUploaded(ctx, "demo", id, []byte("first"), now); err != nil {
		t.Fatal(err)
	}
	got, sealed := getMedia(t, st, "demo", id)
	if string(sealed) != "first" || got.UploadedAt == nil || !got.UploadedAt.Equal(now) || got.Source != core.MediaSourceUpload {
		t.Fatalf("after the upload: %+v %q", got, sealed)
	}
	if err := st.MarkMediaUploaded(ctx, "demo", id, []byte("second"), now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got, sealed = getMedia(t, st, "demo", id); string(sealed) != "first" || !got.UploadedAt.Equal(now) {
		t.Fatalf("after a second upload: %+v %q", got, sealed)
	}
	for _, c := range []struct{ project, id string }{{"demo", core.NewID()}, {"other", id}, {"demo", "m1"}} {
		if err := st.MarkMediaUploaded(ctx, c.project, c.id, []byte("x"), now); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s %s: %v, want not found", c.project, c.id, err)
		}
	}
}
