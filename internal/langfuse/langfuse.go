// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package langfuse holds Langfuse's v2 public prompt API shapes and its prompt dependency tags. No network code.
package langfuse

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// Prompt is one prompt version as GET /api/public/v2/prompts/{name} answers it.
type Prompt struct {
	Name          string          `json:"name"`
	Version       int64           `json:"version"`
	Type          string          `json:"type"`   // "text" | "chat"
	Prompt        json.RawMessage `json:"prompt"` // a JSON string for text; a list of ChatMessage for chat
	Config        json.RawMessage `json:"config"` // {} when none
	Labels        []string        `json:"labels"`
	Tags          []string        `json:"tags"`
	CommitMessage *string         `json:"commitMessage"`
	CreatedAt     *time.Time      `json:"createdAt,omitempty"` // when this version was made; nil from a server that answers none
	CreatedBy     string          `json:"createdBy,omitempty"` // who made it, as the server names them, like "API"
}

// ChatMessage is one message of a chat prompt; a placeholder has Type "placeholder" and Name.
type ChatMessage struct {
	Type    string `json:"type,omitempty"`
	Role    string `json:"role,omitempty"`
	Content string `json:"content,omitempty"`
	Name    string `json:"name,omitempty"`
}

// PromptMeta is one entry of GET /api/public/v2/prompts.
type PromptMeta struct {
	Name          string          `json:"name"`
	Type          string          `json:"type"`
	Versions      []int64         `json:"versions"`
	Labels        []string        `json:"labels"`
	Tags          []string        `json:"tags"`
	LastUpdatedAt time.Time       `json:"lastUpdatedAt"`
	LastConfig    json.RawMessage `json:"lastConfig"`
}

// PromptList is the answer of GET /api/public/v2/prompts.
type PromptList struct {
	Data []PromptMeta `json:"data"`
	Meta PageMeta     `json:"meta"`
}

// PageMeta is the page a list answer holds.
type PageMeta struct {
	Page       int `json:"page"`
	Limit      int `json:"limit"`
	TotalItems int `json:"totalItems"`
	TotalPages int `json:"totalPages"`
}

// Error is Langfuse's error body.
type Error struct {
	Message string `json:"message"`
	Error   string `json:"error"`
}

// Dependency is one prompt dependency tag: @@@langfusePrompt:name=NAME|label=LABEL@@@ or |version=N.
type Dependency struct {
	Name    string
	Label   string // "" when Version is set
	Version int64
}

// DependencyMatch is one tag found in a text, at s[Start:End].
type DependencyMatch struct {
	Start, End int
	Dependency
}

const (
	tagOpen  = "@@@langfusePrompt:"
	tagClose = "@@@"
)

// FormatDependency writes d as a tag: name first, then label or version.
func FormatDependency(d Dependency) string {
	ref := "label=" + d.Label
	if d.Version > 0 {
		ref = "version=" + strconv.FormatInt(d.Version, 10)
	}
	return tagOpen + "name=" + d.Name + "|" + ref + tagClose
}

// ParseDependencies finds every well-formed tag in s, in order. A tag is "@@@langfusePrompt:" then
// "|"-separated key=value pairs, then "@@@"; it needs name and exactly one of label or version (a whole
// number, 1 or more). A malformed tag is left as text and not returned.
//
// As Langfuse's own pattern (@@@langfusePrompt:(.*?)@@@) does, a tag ends at the first "@@@" after its
// start and holds no line break, and the search goes on after a tag whether it is well formed or not.
func ParseDependencies(s string) []DependencyMatch {
	var out []DependencyMatch
	for i := 0; i < len(s); {
		at := strings.Index(s[i:], tagOpen)
		if at < 0 {
			break
		}
		start := i + at
		bodyStart := start + len(tagOpen)
		n := strings.Index(s[bodyStart:], tagClose)
		if n < 0 {
			break
		}
		body := s[bodyStart : bodyStart+n]
		if strings.ContainsAny(body, "\r\n") {
			i = start + 1
			continue
		}
		end := bodyStart + n + len(tagClose)
		if d, ok := parseDependency(body); ok {
			out = append(out, DependencyMatch{Start: start, End: end, Dependency: d})
		}
		i = end
	}
	return out
}

// parseDependency reads the key=value pairs of one tag. Keys other than name, label and version are ignored.
func parseDependency(body string) (Dependency, bool) {
	var d Dependency
	var version string
	var hasLabel, hasVersion bool
	for pair := range strings.SplitSeq(body, "|") {
		key, value, ok := strings.Cut(pair, "=")
		if !ok || value == "" {
			continue
		}
		switch key {
		case "name":
			d.Name = value
		case "label":
			d.Label, hasLabel = value, true
		case "version":
			version, hasVersion = value, true
		}
	}
	if d.Name == "" || hasLabel == hasVersion {
		return Dependency{}, false
	}
	if hasVersion {
		v, err := strconv.ParseInt(version, 10, 64)
		if err != nil || v < 1 || strings.TrimLeft(version, "0123456789") != "" {
			return Dependency{}, false
		}
		d.Version = v
	}
	return d, true
}
