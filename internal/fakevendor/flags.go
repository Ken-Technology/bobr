// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import "flag"

// flagDefs holds every feature file's command flags, in the order they were added.
var flagDefs []func(fs *flag.FlagSet) func(v *Vendor) error

// addFlags adds command flags for a feature: def defines them on fs and returns the func that applies their
// parsed values to a vendor (nil applies nothing). Call it in init().
func addFlags(def func(fs *flag.FlagSet) func(v *Vendor) error) {
	flagDefs = append(flagDefs, def)
}

// DefineFlags defines on fs the flags every feature file added, and returns the func that applies their parsed
// values to a vendor: call it after fs.Parse, once the vendor is made. It applies them in the order they were
// added and stops at the first error.
func DefineFlags(fs *flag.FlagSet) (apply func(v *Vendor) error) {
	applies := make([]func(v *Vendor) error, 0, len(flagDefs))
	for _, def := range flagDefs {
		if a := def(fs); a != nil {
			applies = append(applies, a)
		}
	}
	return func(v *Vendor) error {
		for _, a := range applies {
			if err := a(v); err != nil {
				return err
			}
		}
		return nil
	}
}
