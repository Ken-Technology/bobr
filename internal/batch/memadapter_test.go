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
// records cancels, and answers Results with one succeeded result per item.
type memAdapter struct {
	mu          sync.Mutex
	submitErr   error       // set: Submit answers it
	script      []memStatus // what Status answers, one per read of a batch
	batches     []*memBatch
	statusReads int
	cancels     []string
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
	m.mu.Unlock()
	if b == nil {
		return &core.VendorError{Kind: core.ErrBadRequest, Message: "no such batch"}
	}
	for _, it := range b.Items {
		if err := each(core.BatchResult{CustomID: it.CustomID, Status: "succeeded",
			Response: &core.Response{Content: []core.ContentPart{{Type: "text", Text: "answer"}}}}); err != nil {
			return err
		}
	}
	return nil
}

func (m *memAdapter) Cancel(_ context.Context, _ core.Target, ref core.VendorBatchRef) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cancels = append(m.cancels, ref.ID)
	return nil
}

func (m *memAdapter) Find(context.Context, core.Target, string, time.Time, int) (*core.VendorBatchRef, error) {
	return nil, nil
}

func (m *memAdapter) Delete(context.Context, core.Target, core.VendorBatchRef) error { return nil }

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
