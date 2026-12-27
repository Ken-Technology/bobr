// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What a chart knows of the frame it sits in.
import { createContext } from 'react';

// ChartFrame is true inside a ChartCard. A chart there has the hidden table of its values without being
// asked; a chart on its own has it when its screen passes table, as a screen may draw that table itself.
export const ChartFrame = createContext(false);
