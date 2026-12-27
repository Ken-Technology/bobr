// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The prompt editor: #/prompt-edit/<name> edits a draft of a prompt's newest version and
// #/prompt-edit starts a new prompt, in a sheet over the list of prompts. It lights Operations > Prompts
// and is not a tab of its own.
// The editor hosts and the save dialog take their look from the prompts folder's styles.
import '../prompts/prompts.css';
import './prompt-editor.css';
import type { ScreenDef } from '../../shell/screens';
import { Editor } from './Editor';

export const screens: ScreenDef[] = [
  { path: 'prompt-edit', nav: 'prompts', render: (rest) => (rest[0] ? <div className="pe"><Editor key={rest[0]} name={rest[0]} /></div> : <Editor />) },
];
