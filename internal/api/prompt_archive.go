// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The prompt archive: prompt versions from before bobr, or from another tool, imported to read. No route here
// writes the registry, and no snapshot, fetch, render or call reads the archive.

// importPromptArchive is POST /admin/v1/prompts/archive/import: NDJSON lines, each one archived prompt version.
func (a *API) importPromptArchive(w http.ResponseWriter, r *http.Request) {
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	p := principal(r)
	dryRun, err := queryBool(r, "dry_run")
	if err != nil {
		bad(err.Error())
		return
	}
	var lines []core.ArchivedPrompt
	sc := bufio.NewScanner(http.MaxBytesReader(w, r.Body, importMaxBody))
	// ScanLines drops the line end; the buffer holds the longest line allowed and its CRLF.
	sc.Buffer(make([]byte, 0, 64<<10), importMaxLine+2)
	k := 0 // the number of the line being read, blank lines counted
	for sc.Scan() {
		k++
		line := sc.Bytes()
		if len(line) > importMaxLine {
			bad(fmt.Sprintf("line %d: longer than 1 MiB", k))
			return
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		l, msg := promptArchiveLine(line)
		if msg != "" {
			bad(fmt.Sprintf("line %d: %s", k, msg))
			return
		}
		lines = append(lines, l)
	}
	if err := sc.Err(); err != nil {
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			bad("the body is over 64 MiB; bobr prompt archive import sends a file in batches")
		case errors.Is(err, bufio.ErrTooLong):
			bad(fmt.Sprintf("line %d: longer than 1 MiB", k+1))
		default:
			bad("the body could not be read")
		}
		return
	}
	if len(lines) == 0 {
		bad("the body has no lines")
		return
	}
	res, err := a.p.Store.ImportPromptArchive(r.Context(), p.Project, p.Name, lines, dryRun)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// promptArchiveLine decodes and checks one import line, and answers it or its problem.
func promptArchiveLine(line []byte) (core.ArchivedPrompt, string) {
	var l core.ArchivedPrompt
	// jsonbLine refuses what Postgres would not store before the decoder sees it. The decoder would turn each invalid
	// byte or lone surrogate into U+FFFD: two external_ids that differ only there would read as one, and the second
	// version would be skipped.
	if msg := jsonbLine(line); msg != "" {
		return l, msg
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		return l, err.Error()
	}
	if _, err := dec.Token(); err != io.EOF {
		return l, "more than one JSON value"
	}
	// Postgres keeps microseconds. The import compares a line's origin_at with the one before it, from the body or
	// read back, so a nanosecond would make out_of_order depend on where the batches split.
	l.OriginAt = l.OriginAt.Truncate(time.Microsecond)
	switch {
	case !core.ValidTenant(l.Tenant):
		return l, "tenant must be at most 256 bytes of plain text, with no space at either end"
	case !core.ValidPromptName(l.Name):
		return l, fmt.Sprintf("name %q must be 1 to 256 bytes: segments of a-z, 0-9, '.', '_' and '-', each starting with a "+
			"letter or digit, joined by '/', with no '..'", l.Name)
	case l.ExternalID == "" || !plainText(l.ExternalID, maxCallField):
		return l, "external_id is required: 1 to 256 bytes of plain text"
	case l.OriginAt.IsZero():
		return l, "origin_at is required"
	case !plainText(l.Source, maxCallField) || !plainText(l.OriginBy, maxCallField):
		return l, "source and origin_by must each be at most 256 bytes of plain text"
	case !abArchiveObject(l.Meta, true):
		return l, "meta must be a JSON object"
	}
	if err := core.ValidateArchivedPrompt(l.Spec); err != nil {
		return l, "spec: " + err.Error()
	}
	l.Spec.Config = nil // a null config, the only one ValidateArchivedPrompt lets through, is not stored
	return l, ""
}
