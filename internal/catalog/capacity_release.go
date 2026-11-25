// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"capacity", "release"},
		Summary: "End a billing hold early, once the vendor's account is paid",
		Args: []Arg{
			{Name: "vendor", Kind: ArgString, Required: true, Help: "the vendor that is held"},
			{Name: "key-id", Kind: ArgString, Help: "the tenant key's id; leave it out for the operator's key"},
		},
		Write:       true,
		NeedsReason: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: "/admin/v1/capacity/release",
				Body: core.HoldRelease{Vendor: v.String("vendor"), KeyID: v.String("key-id")}}, nil
		},
		Print: printHoldRelease,
	})
}

// printHoldRelease prints "released the hold on vendor <v> [key <k>] (change N)", or the dry run's
// "dry run: would release the hold on vendor <v> [key <k>]; nothing was written".
func printHoldRelease(w io.Writer, body []byte) error {
	var ans struct {
		Change core.Change `json:"change"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	what := "the hold on vendor " + ans.Change.Name
	var hold core.VendorHold
	if json.Unmarshal(ans.Change.Before, &hold) == nil && hold.KeyID != "" {
		what += " key " + hold.KeyID
	}
	var err error
	if ans.Change.ID == 0 {
		_, err = fmt.Fprintf(w, "dry run: would release %s; nothing was written\n", what)
	} else {
		_, err = fmt.Fprintf(w, "released %s (change %d)\n", what, ans.Change.ID)
	}
	return err
}
