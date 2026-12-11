// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A change's origin: when and by whom the version it writes was first made, elsewhere. Only an admin key sets one.
// Its time follows the rule of the other dated writes (pastTime).

// maxOriginBy is the most bytes an original author may have.
const maxOriginBy = 256

// originNeedsAdmin is the 403 message of an origin sent with a key below admin.
const originNeedsAdmin = core.HeaderOriginAt + " needs an admin key"

// checkOrigin checks an original time and author; atName and byName name them in the message, which is safe to
// answer. at is after 2000-01-01T00:00:00Z and not after now; by is at most 256 bytes of plain text and needs at.
func checkOrigin(at *time.Time, by string, now time.Time, atName, byName string) error {
	switch {
	case at == nil && by != "":
		return fmt.Errorf("%s needs %s", byName, atName)
	case at != nil && !pastTime(*at, now):
		return fmt.Errorf("%s must be after 2000-01-01T00:00:00Z and not after now", atName)
	case !plainText(by, maxOriginBy):
		return fmt.Errorf("%s must be at most %d bytes of valid UTF-8, with no control characters", byName, maxOriginBy)
	}
	return nil
}

// originTime is t in UTC, cut to the microsecond the database keeps.
func originTime(t time.Time) *time.Time {
	t = t.UTC().Truncate(time.Microsecond)
	return &t
}

// headerOrigin reads X-Bobr-Origin-At and X-Bobr-Origin-By. When it answers false it has answered the request:
// 403 for a key below admin, 400 for a bad value.
func (a *API) headerOrigin(w http.ResponseWriter, r *http.Request) (*time.Time, string, bool) {
	rawAt := strings.TrimSpace(r.Header.Get(core.HeaderOriginAt))
	by := strings.TrimSpace(r.Header.Get(core.HeaderOriginBy))
	if rawAt == "" && by == "" {
		return nil, "", true
	}
	if !RoleAtLeast(principal(r).Role, core.RoleAdmin) {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", originNeedsAdmin)
		return nil, "", false
	}
	var at *time.Time
	if rawAt != "" {
		t, err := time.Parse(time.RFC3339Nano, rawAt)
		if err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", core.HeaderOriginAt+" must be an RFC 3339 time")
			return nil, "", false
		}
		at = originTime(t)
	}
	if err := checkOrigin(at, by, a.p.Clock.Now(), core.HeaderOriginAt, core.HeaderOriginBy); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return nil, "", false
	}
	return at, by, true
}

// setChangeOrigin sets the origin of a change written with none: PATCH /admin/v1/changes/{id}/origin, admin only.
// A change that has one answers 409 conflict; a change of a kind that lives only in the change log, such as an
// earlier stamp's origin change, answers 400 invalid. The stamp writes one change of kind origin, with the caller as
// its actor and the reason "set the origin of change <id>".
func (a *API) setChangeOrigin(w http.ResponseWriter, r *http.Request) {
	id, ok := positiveID(r.PathValue("id"))
	if !ok {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "change id must be a positive number")
		return
	}
	var body struct {
		OriginAt *time.Time `json:"origin_at"`
		OriginBy string     `json:"origin_by"`
	}
	if err := readJSON(w, r, 4<<10, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if body.OriginAt == nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "origin_at is required")
		return
	}
	at := originTime(*body.OriginAt)
	by := strings.TrimSpace(body.OriginBy)
	if err := checkOrigin(at, by, a.p.Clock.Now(), "origin_at", "origin_by"); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	p := principal(r)
	audit := core.Audit{Reason: fmt.Sprintf("set the origin of change %d", id), Actor: p.Name, ActorKind: p.Kind}
	ch, err := a.p.Store.SetChangeOrigin(r.Context(), p.Project, id, *at, by, audit)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, ch)
}
