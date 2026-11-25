// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package bridge

import (
	"context"
	"errors"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Task 25 replaces this test when it builds OCR through chat.
func TestOCRBridgeStub(t *testing.T) {
	req := &core.OCRRequest{Document: core.OCRDocument{Type: core.OCRDocumentURL, DocumentURL: "https://example.com/a.pdf"}}
	resp, err := OCR(context.Background(), nil, core.Target{Vendor: "fake-a", Via: core.TypeChat}, req)
	var ve *core.VendorError
	if resp != nil || !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest || ve.Message != "bobr: ocr through chat is not built yet" {
		t.Fatalf("OCR = %v, %v; want bad_request %q", resp, err, "bobr: ocr through chat is not built yet")
	}
}
