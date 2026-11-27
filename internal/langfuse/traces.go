// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package langfuse

import (
	"encoding/base64"
	"encoding/json"
	"errors"
)

// The shapes a Langfuse SDK built on OpenTelemetry sends besides its spans: scores, media uploads and the older
// ingestion batch, and the media id the SDKs compute themselves.

// Score is one Langfuse score body. Value is a number or a string, so it stays raw.
type Score struct {
	ID            string          `json:"id,omitempty"`
	TraceID       string          `json:"traceId,omitempty"`
	ObservationID string          `json:"observationId,omitempty"`
	SessionID     string          `json:"sessionId,omitempty"`
	DatasetRunID  string          `json:"datasetRunId,omitempty"`
	Name          string          `json:"name"`
	Value         json.RawMessage `json:"value,omitempty"`
	StringValue   *string         `json:"stringValue,omitempty"`
	DataType      string          `json:"dataType,omitempty"`
	Comment       string          `json:"comment,omitempty"`
}

// ScoreBatchResult is the 207 answer to a list of scores when some were refused.
type ScoreBatchResult struct {
	Accepted int       `json:"accepted"`
	Rejected int       `json:"rejected"`
	Errors   []Message `json:"errors"`
}

// Message is one {"message"} entry.
type Message struct {
	Message string `json:"message"`
}

// MediaStart is the body of POST /api/public/media.
type MediaStart struct {
	TraceID       string `json:"traceId"`
	ObservationID string `json:"observationId,omitempty"`
	ContentType   string `json:"contentType"`
	ContentLength int64  `json:"contentLength"`
	SHA256Hash    string `json:"sha256Hash"` // the standard base64 of the SHA-256 digest
	Field         string `json:"field"`      // input, output or metadata
	DatasetID     string `json:"datasetId,omitempty"`
	DatasetItemID string `json:"datasetItemId,omitempty"`
}

// MediaStartAnswer is the answer of POST /api/public/media; UploadURL is null when the bytes are held already.
type MediaStartAnswer struct {
	MediaID   string  `json:"mediaId"`
	UploadURL *string `json:"uploadUrl"`
}

// MediaPatch is the body of PATCH /api/public/media/{mediaId}: how the upload went. bobr never reads UploadedAt,
// so it stays raw: a time in any form is taken.
type MediaPatch struct {
	UploadedAt       json.RawMessage `json:"uploadedAt,omitempty"`
	UploadHTTPStatus int             `json:"uploadHttpStatus"`
	UploadHTTPError  *string         `json:"uploadHttpError,omitempty"`
	UploadTimeMS     *int64          `json:"uploadTimeMs,omitempty"`
}

// IngestionBatch is the body of POST /api/public/ingestion.
type IngestionBatch struct {
	Batch []IngestionEvent `json:"batch"`
}

// IngestionEvent is one event of a batch; Body's shape depends on Type.
type IngestionEvent struct {
	ID   string          `json:"id"`
	Type string          `json:"type"`
	Body json.RawMessage `json:"body"`
}

// IngestionAnswer is the 207 answer of POST /api/public/ingestion.
type IngestionAnswer struct {
	Successes []IngestionSuccess `json:"successes"`
	Errors    []IngestionError   `json:"errors"`
}

// IngestionSuccess is one stored event.
type IngestionSuccess struct {
	ID     string `json:"id"`
	Status int    `json:"status"`
}

// IngestionError is one refused event.
type IngestionError struct {
	ID      string `json:"id"`
	Status  int    `json:"status"`
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
}

// mediaIDLen is the length of a Langfuse media id.
const mediaIDLen = 22

// MediaID is the id a Langfuse SDK gives media: the URL-safe base64 of its SHA-256, first 22 characters.
func MediaID(sum [32]byte) string {
	return base64.RawURLEncoding.EncodeToString(sum[:])[:mediaIDLen]
}

// IsMediaID reports whether s has that form: 22 characters of A-Z, a-z, 0-9, - and _.
func IsMediaID(s string) bool {
	if len(s) != mediaIDLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// MediaIDPrefix answers the first 16 bytes of the SHA-256 a media id names.
func MediaIDPrefix(id string) ([]byte, error) {
	if !IsMediaID(id) {
		return nil, errors.New("langfuse: not a media id")
	}
	b, err := base64.RawURLEncoding.DecodeString(id)
	if err != nil {
		return nil, err
	}
	return b[:16], nil
}
