// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The page a new alert starts on, the list's address with ?new: five templates and "Custom rule". The list
// says where a pick goes: the sheet's address with the template's key, or Spend, Budgets for the budget card,
// where a budget's alerts are set. The page has no filled button; Cancel goes back to the list.
import type { ReactElement } from 'react';
import { href } from '../../shell/route';
import { Button, PageHeader } from '../../ui/kit';
import { TemplateGrid } from '../../ui/TemplateGrid';
import { CUSTOM, TEMPLATES } from './templates';
import './alert-form.css';

export function AlertTemplates({ onPick, onCancel }: { onPick(key: string): void; onCancel(): void }): ReactElement {
  return (
    <>
      <PageHeader icon="bell" title="New alert" crumbs={[{ label: 'Alerts', href: href('alerts') }]} actions={<Button onClick={onCancel}>Cancel</Button>} />
      <div className="scroll">
        {/* The kit's page column: 1064px, 20px from the edges. */}
        <div className="content">
          <h2 className="al-tpl-t">What should the alert watch?</h2>
          <p className="al-tpl-s">A template fills the rule, which stays editable. Every alert shows in the Inbox, and in the channels you pick.</p>
          <TemplateGrid label="Start from a template" templates={TEMPLATES.map(({ key, title, hint, icon }) => ({ key, title, hint, icon }))}
            onPick={onPick} scratch={{ label: 'Custom rule', hint: 'Pick the metric, the rule and the scope yourself.', onPick: () => onPick(CUSTOM) }} />
        </div>
      </div>
    </>
  );
}
