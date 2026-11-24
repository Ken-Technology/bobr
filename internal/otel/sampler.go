// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import "github.com/Ken-Technology/bobr/internal/core"

// keep reports whether the exporter sends this call: its group and operation filters, then sampling.
// Not built yet (task 06): every call is kept.
func keep(spec core.ExporterSpec, end core.CallEnd) bool { return true }
