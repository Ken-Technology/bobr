// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// memAdapter is an in-memory core.BatchAdapter. It keeps each submitted batch, answers Status from a script
// (ended at once by default; else one status per read, the last one again after the script ends; or an error),
// records cancels, and answers Results with one succeeded result per item (memUsage billed), or from a result
// script.
type memAdapter struct {
	mu          sync.Mutex
	submitErr   error       // set: Submit answers it
	lostAnswer  error       // set: Submit makes the batch, then answers it, as a create whose answer never came
	script      []memStatus // what Status answers, one per read of a batch
	batches     []*memBatch
	statusReads int
	cancels     []string

	// task 05: results, cancels and deletes.
	results     func(b memBatch) ([]core.BatchResult, error) // set: what Results answers; else memAnswers
	afterCancel []memStatus                                  // set: what Status answers once the batch was cancelled
	cancelErrs  []error                                      // what Cancel answers, one per call, before it succeeds
	cancelCalls int
	deletes     []string

	findRows bool // set: Find answers the one batch of that many items, as the anthropic adapter's count match does
}

// memUsage is what the vendor bills for each row memAdapter answers by default.
var memUsage = core.Usage{InputTokens: 1000, OutputTokens: 500}

// memAnswer is the default answer of one item.
func memAnswer(it core.BatchItem) core.BatchResult {
	return core.BatchResult{CustomID: it.CustomID, Status: "succeeded", Usage: memUsage,
		Response: &core.Response{Content: []core.ContentPart{{Type: "text", Text: "answer"}}, FinishReason: "stop"}}
}

// memAnswers answers every item of b.
func memAnswers(b memBatch) []core.BatchResult {
	out := make([]core.BatchResult, len(b.Items))
	for i, it := range b.Items {
		out[i] = memAnswer(it)
	}
	return out
}

// memStatus is one scripted status read: st, or err when set.
type memStatus struct {
	st  core.VendorBatchStatus
	err error
}

// memBatch is one submitted vendor batch.
type memBatch struct {
	ID      string
	Target  core.Target
	VB      core.VendorBatch
	ChunkID string
	Items   []core.BatchItem
	reads   int

	readsCanceled int
}

var _ core.BatchAdapter = (*memAdapter)(nil)

func (m *memAdapter) Name() string { return "openai" }

func (m *memAdapter) Defaults() core.VendorBatch {
	return core.VendorBatch{API: "openai", MaxRows: 50_000, MaxBytes: 200 << 20, WindowHours: 24}
}

func (m *memAdapter) Types() []core.OperationType {
	return []core.OperationType{core.TypeChat, core.TypeEmbedding}
}

func (m *memAdapter) Submit(_ context.Context, t core.Target, vb core.VendorBatch, chunkID string, items []core.BatchItem) (core.VendorBatchRef, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.submitErr != nil {
		return core.VendorBatchRef{}, m.submitErr
	}
	b := &memBatch{ID: fmt.Sprintf("mem_batch_%d", len(m.batches)+1), Target: t, VB: vb, ChunkID: chunkID, Items: slices.Clone(items)}
	m.batches = append(m.batches, b)
	if m.lostAnswer != nil {
		return core.VendorBatchRef{}, m.lostAnswer
	}
	return core.VendorBatchRef{ID: b.ID, Files: []string{b.ID + "_in"}}, nil
}

func (m *memAdapter) Status(_ context.Context, _ core.Target, ref core.VendorBatchRef) (core.VendorBatchStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.statusReads++
	b := m.find(ref.ID)
	if b == nil {
		return core.VendorBatchStatus{}, &core.VendorError{Kind: core.ErrBadRequest, Message: "no such batch"}
	}
	if slices.Contains(m.cancels, b.ID) && len(m.afterCancel) > 0 {
		s := m.afterCancel[min(b.readsCanceled, len(m.afterCancel)-1)]
		b.readsCanceled++
		return s.st, s.err
	}
	i := b.reads
	b.reads++
	if len(m.script) == 0 {
		return core.VendorBatchStatus{State: "ended", Total: len(b.Items), Done: len(b.Items)}, nil
	}
	s := m.script[min(i, len(m.script)-1)]
	return s.st, s.err
}

func (m *memAdapter) Results(_ context.Context, _ core.Target, ref core.VendorBatchRef, each func(core.BatchResult) error) error {
	m.mu.Lock()
	b := m.find(ref.ID)
	script := m.results
	m.mu.Unlock()
	if b == nil {
		return &core.VendorError{Kind: core.ErrBadRequest, Message: "no such batch"}
	}
	results := memAnswers(*b)
	if script != nil {
		var err error
		if results, err = script(*b); err != nil {
			return err
		}
	}
	for _, r := range results {
		if err := each(r); err != nil {
			return err
		}
	}
	return nil
}

func (m *memAdapter) Cancel(_ context.Context, _ core.Target, ref core.VendorBatchRef) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cancelCalls++
	if len(m.cancelErrs) > 0 {
		err := m.cancelErrs[0]
		m.cancelErrs = m.cancelErrs[1:]
		return err
	}
	m.cancels = append(m.cancels, ref.ID)
	return nil
}

// Find answers the batch made for the chunk, as a lookup by the bobr_chunk metadata does; nil when there is none.
// With findRows it answers the one batch of rows items instead, as the anthropic adapter's count match does.
func (m *memAdapter) Find(_ context.Context, _ core.Target, chunkID string, _ time.Time, rows int) (*core.VendorBatchRef, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.findRows {
		var found *core.VendorBatchRef
		for _, b := range m.batches {
			if len(b.Items) != rows {
				continue
			}
			if found != nil {
				return nil, nil
			}
			found = &core.VendorBatchRef{ID: b.ID}
		}
		return found, nil
	}
	for _, b := range m.batches {
		if b.ChunkID == chunkID {
			return &core.VendorBatchRef{ID: b.ID, Files: []string{b.ID + "_in"}}, nil
		}
	}
	return nil, nil
}

func (m *memAdapter) Delete(_ context.Context, _ core.Target, ref core.VendorBatchRef) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deletes = append(m.deletes, ref.ID)
	return nil
}

func (m *memAdapter) find(id string) *memBatch {
	for _, b := range m.batches {
		if b.ID == id {
			return b
		}
	}
	return nil
}

// submitted is a copy of the batches submitted so far.
func (m *memAdapter) submitted() []memBatch {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]memBatch, len(m.batches))
	for i, b := range m.batches {
		out[i] = *b
	}
	return out
}

// reads is how many status reads were made.
func (m *memAdapter) reads() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusReads
}

// setScript replaces the status script.
func (m *memAdapter) setScript(s ...memStatus) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.script = s
}

// counts is how many Cancel calls, cancels taken and Delete calls the adapter saw.
func (m *memAdapter) counts() (cancelCalls, cancels, deletes int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cancelCalls, len(m.cancels), len(m.deletes)
}

// setResults replaces the result script.
func (m *memAdapter) setResults(f func(b memBatch) ([]core.BatchResult, error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.results = f
}
