// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "context"

// MediaInput is one media file of a call: a URL a vendor may fetch itself, or the bytes.
//
// A URL goes to a vendor as a URL when the vendor takes URLs. An adapter that needs the bytes calls Bytes. Media
// bytes are never stored.
type MediaInput struct {
	URL  string `json:"url,omitempty"`
	Data []byte `json:"data,omitempty"`
	MIME string `json:"mime,omitempty"`
	Name string `json:"name,omitempty"`
	// Fetch reads URL. The route sets it; nil means fetching is off.
	Fetch func(ctx context.Context, url string) (data []byte, mime string, err error) `json:"-"`
}

// Bytes returns Data, fetching URL first when Data is empty. A fetched body is kept in Data,
// so a fallback attempt does not fetch again. The attempts of one call run one at a time.
//
// With no URL and no data, with a URL while fetching is off, and with a fetch that answers no bytes, the error is
// a bad_request *VendorError. A fetch error comes back as it is.
func (m *MediaInput) Bytes(ctx context.Context) ([]byte, error) {
	if len(m.Data) > 0 {
		return m.Data, nil
	}
	if m.URL == "" {
		return nil, &VendorError{Kind: ErrBadRequest, Message: "bobr: the media has no url and no data"}
	}
	if m.Fetch == nil {
		return nil, &VendorError{Kind: ErrBadRequest, Message: "bobr: the media is a URL and fetching media is off (BOBR_MEDIA_FETCH=off); send the bytes"}
	}
	data, mime, err := m.Fetch(ctx, m.URL)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, &VendorError{Kind: ErrBadRequest, Message: "bobr: the media URL answered an empty body"}
	}
	m.Data = data
	if m.MIME == "" {
		m.MIME = mime
	}
	return data, nil
}
