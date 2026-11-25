// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

// SubmitPollEvery lets the tests shorten how often bobr batch submit --wait reads the job.
var SubmitPollEvery = &submitPollEvery

// SubmitPageBytes lets the tests shrink the most JSON one add of bobr batch submit sends.
var SubmitPageBytes = &submitPageBytes
