// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// audioTranscriptions is POST /v1/audio/transcriptions. Task 04 builds it; until then it answers 404 not built yet.
func (a *API) audioTranscriptions(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// audioSpeech is POST /v1/audio/speech. Task 04 builds it; until then it answers 404 not built yet.
func (a *API) audioSpeech(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
