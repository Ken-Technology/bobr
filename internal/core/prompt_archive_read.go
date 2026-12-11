// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"time"
)

// Reading the prompt archive. Like its import, nothing here touches the registry or the call path.

// PromptArchiveFilter narrows a list or count of the prompt archive. Prefix is a name prefix of the prompt-name
// alphabet. After is the last prompt of the previous page and Limit the most to answer; a count ignores both.
type PromptArchiveFilter struct {
	Tenant   string
	ByTenant bool // only Tenant's prompts ("" is the prompts with no tenant); false is every tenant's
	Prefix   string
	After    *PromptArchiveKey
	Limit    int
}

// PromptArchiveKey names one archived prompt.
type PromptArchiveKey struct{ Tenant, Name string }

// ArchivedPromptSummary is one archived prompt in a list: its versions, the earliest and latest origin_at among
// them, and its newest version's source. ReadOnly is always true: an archived prompt is no registry prompt.
type ArchivedPromptSummary struct {
	Tenant   string    `json:"tenant"`
	Name     string    `json:"name"`
	Versions int64     `json:"versions"`
	OldestAt time.Time `json:"oldest_at"`
	NewestAt time.Time `json:"newest_at"`
	Source   string    `json:"source"`
	ReadOnly bool      `json:"read_only"`
}

// PromptArchiveCount is how many archived prompts, (tenant, name) pairs, and distinct tenants a filter matches;
// the prompts with no tenant count as one tenant.
type PromptArchiveCount struct {
	Prompts int64 `json:"prompts"`
	Tenants int64 `json:"tenants"`
}

// ArchivedPromptVersion is one stored version of an archived prompt, its spec and meta as imported.
type ArchivedPromptVersion struct {
	Version    int64           `json:"version"`
	Spec       json.RawMessage `json:"spec"`
	Source     string          `json:"source"`
	OriginAt   time.Time       `json:"origin_at"`
	OriginBy   string          `json:"origin_by"`
	Meta       json.RawMessage `json:"meta"`
	ExternalID string          `json:"external_id"`
	ImportedAt time.Time       `json:"imported_at"`
	ImportedBy string          `json:"imported_by"`
}
