// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// admitter holds money for hard budgets before an attempt is sent. Until the budgets workstream
// builds it, it admits every attempt.
type admitter struct{ s *Service }

func newAdmitter(s *Service) *admitter { return &admitter{s: s} }

// Admit answers the zero Admission: the attempt goes ahead, with no mark and nothing to settle.
func (a *admitter) Admit(ctx context.Context, in core.AdmitInput) core.Admission {
	return core.Admission{}
}

// Admitter is the service's admitter, for the admitter chain in wire.go.
func (s *Service) Admitter() core.Admitter { return s.adm }
