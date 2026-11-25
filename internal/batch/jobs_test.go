// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// testJobs is the Jobs part on a box made from a test master key, with no store.
func testJobs(t *testing.T) *jobs {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	box, err := secretbox.New(key, BoxPurpose)
	if err != nil {
		t.Fatal(err)
	}
	return &jobs{e: &Env{Box: box}}
}

// resultJSON is r as the results route writes it.
func resultJSON(t *testing.T, r core.BatchRowResult) string {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A stored row becomes a result: a succeeded row's answer opened, a failed row's error, a sensitive row whose
// text is gone marked text_deleted with no answer, attempts never null, and an answer that does not open an
// error that holds no text.
func TestResultOf(t *testing.T) {
	j := testJobs(t)
	jobID := core.NewID()
	const secret = "the confidential answer text"
	seal := func(rowID string, a RowAnswer) []byte {
		t.Helper()
		b, err := j.e.SealAnswer(jobID, rowID, a)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	chatID := core.NewID()
	chat := core.BatchRow{JobID: jobID, ID: chatID, CustomID: "chat-1", State: core.RowSucceeded, Lane: core.LaneBatch, CostUSD: 0.25,
		AttemptLog: []core.BatchAttempt{{Attempt: 1, Lane: core.LaneBatch, Vendor: "fake-a", Status: "ok"}},
		Result: seal(chatID, RowAnswer{Response: &core.Response{ID: "resp-1", FinishReason: "stop",
			Content: []core.ContentPart{{Type: core.PartText, Text: secret}}}})}
	res, err := j.resultOf(chat)
	if err != nil {
		t.Fatal(err)
	}
	if res.Response == nil || res.Response.ID != "resp-1" || res.Response.Content[0].Text != secret || res.Embedding != nil ||
		res.Error != nil || res.TextDeleted || res.CustomID != "chat-1" || res.Lane != core.LaneBatch || res.CostUSD != 0.25 ||
		len(res.Attempts) != 1 {
		t.Errorf("chat row: %s", resultJSON(t, res))
	}

	embedID := core.NewID()
	embed := core.BatchRow{JobID: jobID, ID: embedID, CustomID: "embed-1", State: core.RowSucceeded,
		Result: seal(embedID, RowAnswer{Embed: &core.EmbedResponse{Vectors: [][]float32{{0.5, 1}}}})}
	res, err = j.resultOf(embed)
	if err != nil {
		t.Fatal(err)
	}
	if res.Embedding == nil || len(res.Embedding.Vectors) != 1 || res.Embedding.Vectors[0][1] != 1 || res.Response != nil {
		t.Errorf("embedding row: %s", resultJSON(t, res))
	}

	failed := core.BatchRow{JobID: jobID, ID: core.NewID(), CustomID: "bad-1", State: core.RowFailed,
		ErrorKind: core.ErrBadRequest, ErrorMessage: "the vendor refused the request"}
	res, err = j.resultOf(failed)
	if err != nil {
		t.Fatal(err)
	}
	if got := resultJSON(t, res); res.Response != nil || res.Embedding != nil ||
		!strings.Contains(got, `"error":{"kind":"bad_request","message":"the vendor refused the request"}`) {
		t.Errorf("failed row: %s", got)
	}

	gone := core.BatchRow{JobID: jobID, ID: core.NewID(), CustomID: "private-1", State: core.RowSucceeded, Sensitive: true}
	res, err = j.resultOf(gone)
	if err != nil {
		t.Fatal(err)
	}
	got := resultJSON(t, res)
	if !res.TextDeleted || res.Response != nil || !strings.Contains(got, `"text_deleted":true`) || strings.Contains(got, `"response"`) {
		t.Errorf("sensitive row with no text: %s", got)
	}
	if !strings.Contains(got, `"attempts":[]`) {
		t.Errorf("a row with no attempts: %s, want \"attempts\":[]", got)
	}
	if got := resultJSON(t, mustResult(t, j, chat)); strings.Contains(got, "text_deleted") {
		t.Errorf("a row with its text says text_deleted: %s", got)
	}

	// A result sealed for another row does not open, and the error holds no answer text.
	moved := chat
	moved.ID = core.NewID()
	_, err = j.resultOf(moved)
	if err == nil {
		t.Fatal("a result sealed for another row opened")
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "resp-1") || !strings.Contains(err.Error(), jobID) ||
		!strings.Contains(err.Error(), "chat-1") {
		t.Errorf("the open error %q holds text or does not name the job and row", err)
	}
}

func mustResult(t *testing.T, j *jobs, r core.BatchRow) core.BatchRowResult {
	t.Helper()
	res, err := j.resultOf(r)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// KeepEnv adds a part builder that keeps the Env of each batch package built until the test ends, and
// answers a func that reads the last one kept: a test in package batch_test seals with the server's own
// box through it. A test that calls it must not run in parallel.
func KeepEnv(t testing.TB) func() *Env {
	t.Helper()
	var mu sync.Mutex
	var kept *Env
	old := partBuilders
	partBuilders = append(slices.Clone(old), func(e *Env, _ *api.BatchParts) error {
		mu.Lock()
		defer mu.Unlock()
		kept = e
		return nil
	})
	t.Cleanup(func() { partBuilders = old })
	return func() *Env {
		mu.Lock()
		defer mu.Unlock()
		return kept
	}
}
