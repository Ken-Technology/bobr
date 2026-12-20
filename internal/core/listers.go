// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"fmt"
	"slices"
	"strings"
	"sync"
)

// listerNames are the names of the registered model listers. internal/modelcat registers each lister's name from
// init, as adapters register theirs, so a vendor write can refuse a catalog.list that names none.
var listerNames = struct {
	mu    sync.RWMutex
	names []string
}{}

// RegisterLister records a lister's name, once: a repeat is a no-op.
func RegisterLister(name string) {
	listerNames.mu.Lock()
	defer listerNames.mu.Unlock()
	if !slices.Contains(listerNames.names, name) {
		listerNames.names = append(listerNames.names, name)
		slices.Sort(listerNames.names)
	}
}

// ListerNames is every registered lister's name, sorted.
func ListerNames() []string {
	listerNames.mu.RLock()
	defer listerNames.mu.RUnlock()
	return slices.Clone(listerNames.names)
}

// CatalogListProblem says what is wrong with a vendor's catalog.list: "" when it is empty, off or a registered
// lister's name.
func CatalogListProblem(list string) string {
	names := ListerNames()
	if list == "" || list == "off" || slices.Contains(names, list) {
		return ""
	}
	return fmt.Sprintf("catalog.list names %s, which is not a lister; the listers are %s, or off", list, strings.Join(names, ", "))
}
