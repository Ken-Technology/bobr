// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

// evals import: eval import and label import post without being Write commands.
func init() {
	contractNotAudited["eval import"] = "imports eval results as runs of kind import: a run is not registry config and has no dry run"
	contractNotAudited["label import"] = "imports people's labels as scores and labelled examples: not registry config, no dry run"
}
