// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Judge calibration: the eval handlers evals task 15 builds. Each answers a.notBuilt until then.

func (a *API) getCalibration(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) calibrateJudge(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
