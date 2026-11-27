// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package seed holds the catalog seed the binary embeds: a gzipped copy of models.dev's api.json
// (https://models.dev/api.json) and of LiteLLM's model_prices_and_context_window.json
// (https://github.com/BerriAI/litellm), both under the MIT License. `make seed` fetches them again, and a release
// runs it before it builds. NOTICE carries both licenses. Nothing here is fetched at run time.
package seed

import _ "embed"

// ModelsDev is models.dev's api.json, gzipped.
//
//go:embed modelsdev.json.gz
var ModelsDev []byte

// LiteLLM is LiteLLM's model_prices_and_context_window.json, gzipped.
//
//go:embed litellm.json.gz
var LiteLLM []byte

// Date is the UTC day `make seed` fetched the two files, YYYY-MM-DD and a line break: the day the seed's prices
// were read.
//
//go:embed date.txt
var Date string
