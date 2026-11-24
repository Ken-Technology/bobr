// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package store is bobr's Postgres database.
package store

import "embed"

// Migrations holds the SQL migrations, named NNNN_name.sql and applied in name
// order at start. A released migration is never edited; add a new one.
//
//go:embed migrations/*.sql
var Migrations embed.FS
