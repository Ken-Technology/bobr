// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// The prompt archive: prompt versions from before bobr, or from another tool, imported to read. It is not the
// registry: no snapshot, fetch, render or call reads it, so an archived version never reaches a vendor.

// ArchivedPrompt is one line of a prompt archive import: a version of (Tenant, Name) as the old tool had it. The
// store gives it the next version number of its (Tenant, Name).
type ArchivedPrompt struct {
	Tenant     string          `json:"tenant,omitempty"`
	Name       string          `json:"name"`
	Spec       PromptSpec      `json:"spec"`
	Source     string          `json:"source,omitempty"`
	OriginAt   time.Time       `json:"origin_at"`
	OriginBy   string          `json:"origin_by,omitempty"`
	Meta       json.RawMessage `json:"meta,omitempty"`
	ExternalID string          `json:"external_id"`
}

// PromptArchiveResult is what an import did, or with DryRun would do. OutOfOrder counts the inserted versions whose
// origin_at is before that of the version they follow; they are appended all the same.
type PromptArchiveResult struct {
	Inserted   int64 `json:"inserted"`
	Skipped    int64 `json:"skipped"`
	OutOfOrder int64 `json:"out_of_order"`
	DryRun     bool  `json:"dry_run"`
}

// ValidateArchivedPrompt checks the spec of an archived version: type text with text and no messages, or chat with 1
// to MaxPromptMessages messages, each system, user or assistant; at most MaxPromptTemplateBytes of template; and
// besides those only a description. Variables, examples, tags and config are the registry's, and config would reach
// jsonb unchecked; a null config counts as none. It does not parse the template: an archive keeps whatever syntax the
// old tool used.
func ValidateArchivedPrompt(s PromptSpec) error {
	switch {
	case len(s.Variables) > 0:
		return errors.New("variables are not kept in the archive")
	case len(s.Examples) > 0:
		return errors.New("examples are not kept in the archive")
	case len(s.Tags) > 0:
		return errors.New("tags are not kept in the archive")
	case len(s.Config) > 0 && string(s.Config) != "null":
		return errors.New("config is not kept in the archive")
	}
	switch s.Type {
	case "text":
		if len(s.Messages) > 0 {
			return errors.New("a text prompt has text, not messages")
		}
		if len(s.Text) > MaxPromptTemplateBytes {
			return fmt.Errorf("text is over %d bytes", MaxPromptTemplateBytes)
		}
	case "chat":
		if s.Text != "" {
			return errors.New("a chat prompt has messages, not text")
		}
		if len(s.Messages) == 0 || len(s.Messages) > MaxPromptMessages {
			return fmt.Errorf("a chat prompt has 1 to %d messages", MaxPromptMessages)
		}
		n := 0
		for i, m := range s.Messages {
			if m.Placeholder != "" || (m.Role != RoleSystem && m.Role != RoleUser && m.Role != RoleAssistant) {
				return fmt.Errorf("messages[%d]: role must be system, user or assistant", i)
			}
			n += len(m.Content)
		}
		if n > MaxPromptTemplateBytes {
			return fmt.Errorf("the messages' content is over %d bytes", MaxPromptTemplateBytes)
		}
	default:
		return fmt.Errorf(`type must be "text" or "chat", not %q`, s.Type)
	}
	return nil
}
