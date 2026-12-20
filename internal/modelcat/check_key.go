// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"errors"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// CheckKey lists vendor's models with key in place of its stored key, to learn whether the vendor takes it.
// checked is false, with a nil error, when bobr cannot list the vendor: its catalog list is off, no lister has
// its lister name, its key is not a header key, or it is on a platform; such a vendor gets no request. A vendor
// that answers 401 or 403 refused the key: core.ErrInvalid "<vendor> refused the key: <reason>". Any other
// failure is core.ErrInvalid "could not check the key with <vendor>: <reason>; send \"check\": false to store
// it unchecked". No error text holds the key.
func (s *Service) CheckKey(ctx context.Context, project, vendor string, spec core.VendorSpec, key string) (checked bool, err error) {
	newLister, ok := listers[listerName(spec)]
	if !ok || (spec.Auth != "" && spec.Auth != core.AuthHeader) || spec.Platform != "" {
		return false, nil
	}
	t := vendorTarget(project, vendor, spec)
	t.APIKey = key
	lctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	if _, err := newLister(s).List(lctx, t); err != nil {
		err = scrubKey(err, key)
		var se *statusError
		if errors.As(err, &se) && (se.Code == http.StatusUnauthorized || se.Code == http.StatusForbidden) {
			return false, core.Errorf(core.ErrInvalid, "%s refused the key: %v", vendor, err)
		}
		return false, core.Errorf(core.ErrInvalid, "could not check the key with %s: %v; send \"check\": false to store it unchecked", vendor, err)
	}
	return true, nil
}
