// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package conformance holds the wire protocol's conformance cases, one JSON file each, embedded in the binary.
// bobr wire check runs them against a server that speaks api/wire.yaml. A file holds the request, its headers and
// the status and answer kind it expects; the per-type answer checks live in the code that runs the cases.
package conformance

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/adapter/wire"
	"github.com/Ken-Technology/bobr/internal/core"
)

//go:embed *.json
var files embed.FS

// Case is one conformance case, one JSON file of this folder.
type Case struct {
	Name        string             `json:"name"`             // [a-z0-9_]+, unique
	Description string             `json:"description"`      // one sentence
	Type        core.OperationType `json:"type,omitempty"`   // the type it belongs to; "" runs for every server
	Method      string             `json:"method,omitempty"` // GET or POST; "" for usage_form, which sends nothing
	Path        string             `json:"path,omitempty"`   // under the base URL; "{type}" is the path of the first type run
	Headers     map[string]string  `json:"headers,omitempty"`
	Body        json.RawMessage    `json:"body,omitempty"`     // a JSON body
	RawBody     string             `json:"raw_body,omitempty"` // a body sent as it is, for a malformed one
	Expect      Expect             `json:"expect"`
}

// Expect is what a case's answer must be.
type Expect struct {
	Status     int    `json:"status,omitempty"`      // the HTTP status; 0 for usage_form
	Answer     string `json:"answer"`                // types, chat, chat_stream, embedding, rerank, transcription, speech, ocr, image, evaluation, error or usage_form
	ErrorKind  string `json:"error_kind,omitempty"`  // with answer error: the envelope's kind
	RetryAfter bool   `json:"retry_after,omitempty"` // a Retry-After header of whole seconds
	MinMS      int    `json:"min_ms,omitempty"`      // the answer takes at least this many milliseconds
}

// answers are the answer kinds a case may expect.
var answers = []string{"types", "chat", "chat_stream", "embedding", "rerank", "transcription", "speech", "ocr", "image",
	"evaluation", "error", "usage_form"}

var caseName = regexp.MustCompile(`^[a-z0-9_]+$`)

// Load reads every case, in file name order, strictly: an unknown field, a repeated or invalid name,
// or an unknown answer is an error.
func Load() ([]Case, error) { return load(files) }

func load(fsys fs.FS) ([]Case, error) {
	names, err := fs.Glob(fsys, "*.json")
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, errors.New("conformance: no case file")
	}
	slices.Sort(names)
	var cases []Case
	seen := map[string]bool{}
	for _, file := range names {
		data, err := fs.ReadFile(fsys, file)
		if err != nil {
			return nil, err
		}
		var c Case
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err = dec.Decode(&c); err == nil && dec.Decode(&struct{}{}) != io.EOF {
			err = errors.New("data after the JSON value")
		}
		if err == nil {
			err = check(c, seen)
		}
		if err != nil {
			return nil, fmt.Errorf("conformance: %s: %w", file, err)
		}
		seen[c.Name] = true
		cases = append(cases, c)
	}
	return cases, nil
}

// check is the problem with one case, or nil. seen holds the names of the cases before it.
func check(c Case, seen map[string]bool) error {
	_, known := wire.Paths[c.Type]
	sends := c.Expect.Answer != "usage_form"
	switch {
	case !caseName.MatchString(c.Name):
		return fmt.Errorf("name %q is not [a-z0-9_]+", c.Name)
	case seen[c.Name]:
		return fmt.Errorf("name %q is repeated", c.Name)
	case !slices.Contains(answers, c.Expect.Answer):
		return fmt.Errorf("answer %q is not one of %s", c.Expect.Answer, strings.Join(answers, ", "))
	case c.Type != "" && !known:
		return fmt.Errorf("type %q is not a wire type", c.Type)
	case c.Body != nil && c.RawBody != "":
		return errors.New("body and raw_body are both set")
	case !sends && (c.Method != "" || c.Path != "" || c.Body != nil || c.RawBody != "" || c.Expect.Status != 0):
		return errors.New("usage_form sends no request: no method, path, body or status")
	case sends && c.Method != "GET" && c.Method != "POST":
		return fmt.Errorf("method %q is not GET or POST", c.Method)
	case sends && !strings.HasPrefix(c.Path, "/") && !strings.HasPrefix(c.Path, "{type}"):
		return fmt.Errorf("path %q does not start with / or {type}", c.Path)
	case sends && (c.Expect.Status < 100 || c.Expect.Status > 599):
		return fmt.Errorf("status %d is not an HTTP status", c.Expect.Status)
	}
	return nil
}
