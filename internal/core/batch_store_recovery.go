// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

// BatchRecoveryStore holds what recovery after a crash reads and moves: lapsed leases, vendor batches
// submitted but not marked running, abandoned chunks. Methods: task 18 (recovery).
type BatchRecoveryStore interface{}
