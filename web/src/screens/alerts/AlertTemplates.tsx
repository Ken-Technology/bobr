// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The page a new alert starts on, the list's address with ?new: five templates and "Custom rule". The list
// says where a pick goes: the sheet's address with the template's key, or Spend, Budgets for the budget card,
// where a budget's alerts are set. The page has no filled button; Cancel goes back to the list, and so does
// Escape, as it leaves the sheet a pick opens. An address that names a template the page does not have
// (?new=<key>, mistyped or from an older link) says so over the cards.
import { type ReactElement, useEffect, useRef } from 'react';
import { href } from '../../shell/route';
import { Button, Icon, PageHeader } from '../../ui/kit';
import { TemplateGrid } from '../../ui/TemplateGrid';
import { CUSTOM, TEMPLATES } from './templates';
import './alert-form.css';

// OVER is what opens over the page and has Escape first: a dialog, a menu, a list of choices.
const OVER = '[role="dialog"], [role="menu"], [role="listbox"], [aria-modal="true"]';

export function AlertTemplates({ onPick, onCancel, unknown }: {
  onPick(key: string): void;
  onCancel(): void;
  unknown?: string; // the key the address asked for, when no template has it
}): ReactElement {
  const cancel = useRef(onCancel);
  cancel.current = onCancel;
  // Escape is Cancel. The window hears it last: a key something else used (preventDefault), or pressed in a
  // layer over the page (the command palette, a menu), is that one's.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) return;
      if (document.querySelector('[aria-modal="true"]')) return;
      if (e.target instanceof Element && e.target.closest(OVER)) return;
      cancel.current();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);
  return (
    <>
      <PageHeader icon="bell" title="New alert" crumbs={[{ label: 'Alerts', href: href('alerts') }]} actions={<Button onClick={onCancel}>Cancel</Button>} />
      <div className="scroll">
        {/* The kit's page column: 1064px, 20px from the edges. */}
        <div className="content">
          <h2 className="al-tpl-t">What should the alert watch?</h2>
          <p className="al-tpl-s">A template fills the rule, which stays editable. Every alert shows in the Inbox, and in the channels you pick.</p>
          {unknown !== undefined && (
            <p className="note al-tpl-n" role="status">
              <Icon name="info" size={14} />
              <span>There is no template named <span className="mono">{unknown}</span>. Pick one of these, or start from a custom rule.</span>
            </p>
          )}
          {/* A box of the screen's own around the kit's grid: alert-form.css finds "Custom rule" under it. */}
          <div className="al-tpl-g">
            <TemplateGrid label="Start from a template" templates={TEMPLATES.map(({ key, title, hint, icon }) => ({ key, title, hint, icon }))}
              onPick={onPick} scratch={{ label: 'Custom rule', hint: 'Pick the metric, the rule and the scope yourself.', onPick: () => onPick(CUSTOM) }} />
          </div>
        </div>
      </div>
    </>
  );
}
