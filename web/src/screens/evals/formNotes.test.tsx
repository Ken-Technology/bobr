// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A form that opens with a note (what the sheet does, what Review and create waits for) has no rule between the note
// and its first section, or the note's last line would sit on it. jsdom lays nothing out, so the rule is read from
// the stylesheet and its selector is matched against the form as it is drawn.
import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, screen, within } from '@testing-library/react';
import { renderWithApp } from '../../test/render';
import { fixtures as experimentFixtures } from '../experiments/fixtures';
import { fixtures as judgeFixtures } from '../judges/fixtures';
import { fixtures as labelFixtures } from '../labels/fixtures';
import { fixtures } from './fixtures';

const FORMS: { hash: string; open: (string | RegExp)[]; css: string; first: string }[] = [
  { hash: '#/evals', open: ['Start a run'], css: 'start-run.css', first: '.ev-run .srun-sheet > .srun-lede + .fsec' },
  { hash: '#/suites', open: ['New suite', /^Empty suite/], css: 'suite-editor.css', first: '.se-form > .se-waits + .fsec' },
  { hash: '#/judges', open: ['New judge'], css: '../judges/judge-form.css', first: '.jf-form > [role="status"]:first-child + .fsec' },
  { hash: '#/labels', open: ['New rubric'], css: '../judges/rubric-form.css', first: '.rb-form > [role="status"]:first-child + .fsec' },
  { hash: '#/experiments', open: ['New experiment'], css: '../experiments/form.css', first: '.exf > [role="status"]:first-child + .fsec' },
];

async function cssOf(file: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${file}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

afterEach(cleanup);

describe('a note over a form', () => {
  it.each(FORMS)('has no rule under it: $hash', async ({ hash, open, css, first }) => {
    const { user } = renderWithApp({ hash, routes: [...fixtures, ...judgeFixtures, ...labelFixtures, ...experimentFixtures] });
    for (const name of open) await user.click(await screen.findByRole('button', { name }));
    const drawer = await screen.findByRole('dialog');
    await within(drawer).findAllByRole('heading', { level: 3 });
    expect(drawer.querySelector(first)).toBeTruthy();
    expect(await cssOf(css)).toContain(`${first}{border-top:0}`);
  });
});
