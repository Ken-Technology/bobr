// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The project settings sheet with every section has no page that opens it: Settings > General is the same
// sections as a form on the page, and Members and roles opens two of them. The tests of the sections that need
// the whole sheet open it on a screen of their own, #/project-sheet, whose Edit opens it as a page's Edit does and
// reads the settings again after a save. Importing this file adds the screen.
import { useState } from 'react';
import { ProjectEditor } from '../screens/registry/ProjectForm';
import { useRegistry } from '../screens/registry/registry';
import { addScreens } from '../shell/screens';
import { Button } from '../ui/kit';

export const PROJECT_SHEET = '#/project-sheet';

function ProjectSheet() {
  const r = useRegistry();
  const [open, setOpen] = useState(false);
  if (r.loading || r.error) return null;
  return (
    <>
      <Button onClick={() => setOpen(true)}>Edit</Button>
      {open && <ProjectEditor object={r.settings} onClose={() => setOpen(false)} onSaved={() => r.reload()} />}
    </>
  );
}

addScreens([{ path: 'project-sheet', render: () => <ProjectSheet /> }]);
