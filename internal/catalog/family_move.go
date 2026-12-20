// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path: []string{"family", "move"},
		Summary: "Move a family to another model now. Ask a person before you move a family that serves production traffic, " +
			"unless this instance's own instructions say otherwise.",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "the family, such as swift"},
			{Name: "to", Kind: ArgString, Required: true, Help: "a model of the project, such as swift-3, or a catalog identity, such as acme/swift-3"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: "/admin/v1/families/" + url.PathEscape(v.String("name")) + "/move",
				Body: map[string]string{"to": v.String("to")}}, nil
		},
		Print: manualPrintMove,
	})
	register(Command{
		Path: []string{"family", "revert"},
		Summary: "Move a family back to the model it ran before its last move, and keep the catalog from moving it forward again by itself. " +
			"Ask a person before you revert a family that serves production traffic, unless this instance's own instructions say otherwise.",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "the family, such as swift"},
			{Name: "expected-move", Kind: ArgInt, Help: "the id of the move you mean to revert, as bobr family moves lists it; " +
				"when another move is the last one, nothing changes"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			req := Request{Method: "POST", Path: "/admin/v1/families/" + url.PathEscape(v.String("name")) + "/revert"}
			if v.Has("expected-move") {
				req.Body = map[string]int{"expected_move": v.Int("expected-move")}
			}
			return req, nil
		},
		Print: manualPrintRevert,
	})
}

// manualAnswer is the answer of both routes, a FamilyMoveResult, as the printers read it.
type manualAnswer struct {
	Move      core.Move    `json:"move"`
	Change    *core.Change `json:"change"`
	WouldHold []string     `json:"would_hold"`
}

// manualPrintMove prints the move, or what a dry run would do, then each reason the catalog would have held it for,
// then a warn: line for each setting it leaves asking for a thinking level the new model lacks.
func manualPrintMove(w io.Writer, body []byte) error {
	var ans manualAnswer
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	m := ans.Move
	if ans.Change == nil || ans.Change.ID == 0 {
		fmt.Fprintf(w, "Dry run: %s would move to %s.\n", m.Family, m.ToModel)
	} else {
		fmt.Fprintf(w, "%s moved from %s to %s (%s), move %d.\n", m.Family, m.FromModel, m.ToModel, m.ToCatalog, m.ID)
	}
	if len(ans.WouldHold) > 0 {
		fmt.Fprintln(w, "The catalog would have held it:")
		for _, reason := range ans.WouldHold {
			fmt.Fprintf(w, "  %s\n", reason)
		}
	}
	return printWarnings(w, body)
}

// manualPrintRevert prints the reverted move, or what a dry run would do, then a warn: line for each setting it
// leaves asking for a thinking level the new model lacks.
func manualPrintRevert(w io.Writer, body []byte) error {
	var ans manualAnswer
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	m := ans.Move
	var err error
	if ans.Change == nil || ans.Change.ID == 0 {
		_, err = fmt.Fprintf(w, "Dry run: %s would move back from %s to %s (move %d).\n", m.Family, m.ToModel, m.FromModel, m.ID)
	} else {
		_, err = fmt.Fprintf(w, "%s moved back from %s to %s (move %d reverted).\n", m.Family, m.ToModel, m.FromModel, m.ID)
	}
	if err != nil {
		return err
	}
	return printWarnings(w, body)
}
