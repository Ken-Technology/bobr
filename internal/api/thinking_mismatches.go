// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/thinking"
)

// thinkingSent is one route entry's level in a thinkingMismatch.
type thinkingSent struct {
	Vendor      string             `json:"vendor"`
	VendorModel string             `json:"vendor_model"`
	Tier        int                `json:"tier"`
	Level       core.ThinkingLevel `json:"level"`
}

// thinkingMismatch is one row of GET /admin/v1/thinking/mismatches.
type thinkingMismatch struct {
	Kind      core.Kind            `json:"kind"`
	Name      string               `json:"name"`
	Variant   string               `json:"variant"`
	Level     core.ThinkingLevel   `json:"level"`
	LevelFrom string               `json:"level_from"`
	Model     string               `json:"model"`
	Family    string               `json:"family"`
	ModelFrom string               `json:"model_from"`
	OwnLevel  bool                 `json:"own_level"`
	OwnModel  bool                 `json:"own_model"`
	Levels    []core.ThinkingLevel `json:"levels"`
	Nearest   core.ThinkingLevel   `json:"nearest"`
	Sent      []thinkingSent       `json:"sent"`
	Message   string               `json:"message"`
}

// mismatchKinds are the kinds the thinking level rules read (thinking.FromObjects).
var mismatchKinds = []core.Kind{core.KindSettings, core.KindGroup, core.KindOperation, core.KindOverride, core.KindModel, core.KindFamily}

// listThinkingMismatches is GET /admin/v1/thinking/mismatches: each operation, variant and override of the project
// that asks for a thinking level its model lacks, with what each vendor is sent (thinking.Mismatches). It reads the
// live objects, not the snapshot, because only objects name the overrides.
func (a *API) listThinkingMismatches(w http.ResponseWriter, r *http.Request) {
	project := principal(r).Project
	var objs []core.Object
	for _, kind := range mismatchKinds {
		list, err := a.p.Store.ListObjects(r.Context(), project, kind)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		objs = append(objs, list...)
	}
	rows := []thinkingMismatch{}
	for _, m := range thinking.Mismatches(thinking.FromObjects(objs)) {
		row := thinkingMismatch{Kind: m.Kind, Name: m.Name, Variant: m.Variant, Level: m.Level, LevelFrom: m.LevelFrom,
			Model: m.Resolved, Family: m.Family, ModelFrom: m.ModelFrom, OwnLevel: m.OwnLevel, OwnModel: m.OwnModel,
			Levels: m.Levels, Nearest: m.Nearest, Sent: []thinkingSent{}, Message: m.Warning()}
		if row.Levels == nil {
			row.Levels = []core.ThinkingLevel{}
		}
		for _, s := range m.Sent {
			row.Sent = append(row.Sent, thinkingSent{Vendor: s.Vendor, VendorModel: s.VendorModel, Tier: s.Tier, Level: s.Level})
		}
		rows = append(rows, row)
	}
	writeJSON(w, http.StatusOK, struct {
		Mismatches []thinkingMismatch `json:"mismatches"`
	}{rows})
}
