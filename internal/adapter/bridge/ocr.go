// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package bridge

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// OCR serves an OCR request through the chat adapter ad, with the ocr/v1 template. Task 25 builds it.
// Until then it answers bad_request, which stops the call.
func OCR(ctx context.Context, ad core.Adapter, t core.Target, req *core.OCRRequest) (*core.OCRResponse, error) {
	return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: ocr through chat is not built yet"}
}
