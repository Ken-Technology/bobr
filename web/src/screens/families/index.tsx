// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The families screens: the list at #/families and one family at #/families/<name>. They are not
// a sidebar entry: while open, they highlight Catalog.
import './families.css';
import type { ScreenDef } from '../../shell/screens';
import { FamilyList } from './Families';
import { FamilyPage } from './Family';

// FamiliesScreen shows the list, or the family rest[0], keyed by its name so another family
// starts with its panels closed.
function FamiliesScreen({ rest }: { rest: string[] }) {
  return rest.length ? <FamilyPage key={rest[0]} name={rest[0]} /> : <FamilyList />;
}

export const screens: ScreenDef[] = [
  { path: 'families', nav: 'catalog', render: (rest) => <div className="fm"><FamiliesScreen rest={rest} /></div> },
];
