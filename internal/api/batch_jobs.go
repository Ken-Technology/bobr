// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The native job routes. The batch jobs task fills them.

func (a *API) createBatchJob(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) listBatchJobs(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) getBatchJob(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) addBatchRows(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) startBatchJob(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) closeBatchJob(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) cancelBatchJob(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) batchJobResults(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// listBatchJobsAdmin is the job list the web app reads with its session, which only admin routes take.
func (a *API) listBatchJobsAdmin(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
