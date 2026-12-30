// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Operations > Prompts > Variables: #/prompt-variables lists every template variable across prompts, and
// #/prompt-variables/<name> is the list with that variable's peek beside it. It is a part of the Prompts tab,
// which it lights.
import '../prompts/prompts.css';
import './variables.css';
import type { ScreenDef } from '../../shell/screens';
import { PromptVariables } from './Variables';

export const screens: ScreenDef[] = [
  { path: 'prompt-variables', nav: 'prompts', render: (rest) => <div className="pr pv"><PromptVariables open={rest[0]} /></div> },
];
