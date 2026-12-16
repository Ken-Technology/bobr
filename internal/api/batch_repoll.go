// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// POST /admin/v1/batch/chunks/{id}/repoll: an abandoned or canceling chunk of the caller's project with a vendor
// batch moves to canceling, due for a poll now, so its billed answers are taken. It takes X-Bobr-Reason
// (an optional note), X-Bobr-On-Behalf-Of and ?dry_run=true; a dry run makes the same checks and changes nothing.

// eventRepoll is the job event a repoll writes, with the actor, the reason and on whose behalf.
const eventRepoll = "repoll"

// repollAnswer is the chunk, with dry_run set on a dry run.
type repollAnswer struct {
	core.BatchChunk
	DryRun bool `json:"dry_run,omitempty"`
}

func (a *API) repollBatchChunk(w http.ResponseWriter, r *http.Request) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	p := principal(r)
	now := a.p.Clock.Now().UTC()
	c, err := a.p.Store.RepollChunk(r.Context(), p.Project, r.PathValue("id"), now, dryRun)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if !dryRun {
		detail, _ := json.Marshal(map[string]string{"actor": p.Name, "reason": reason, "on_behalf_of": onBehalfOf})
		// A route has no scheduler node: the event's node stays empty.
		if err := a.p.Store.AddBatchEvent(r.Context(), core.BatchEvent{JobID: c.JobID, At: now, Kind: eventRepoll, ChunkID: c.ID,
			Detail: detail}); err != nil {
			a.p.Log.Warn("batch: the repoll event was not written", "job", c.JobID, "chunk", c.ID, "err", err)
		}
	}
	writeJSON(w, http.StatusOK, repollAnswer{BatchChunk: c, DryRun: dryRun})
}
