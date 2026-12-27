// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The addresses Home links to that another screen owns, each written once.
import { href } from '../../shell/route';

// QUICKSTART is the sheet "Send your first call". The quickstart screen registers the address and draws the sheet
// over Calls; Home links to it and mounts no sheet of its own.
export const QUICKSTART = href('quickstart');
// CONNECT opens the Agents tab with the grid of clients to connect.
export const CONNECT = `${href('agents')}?connect=`;
