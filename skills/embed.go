// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package skills carries the agent skills inside the bobr binary. Each skill is a folder bobr-<name>/
// (or bobr/) in the Agent Skills format: SKILL.md plus the reference files it links to.
// skills/trials/ is not embedded: the pattern matches only the bobr* folders.
package skills

import "embed"

// FS holds every embedded skill folder, bobr/ and each bobr-<name>/.
//
//go:embed bobr*
var FS embed.FS
