import { Button, Checkbox, Label } from 'erun-kit';
import { FolderPlus, X } from 'lucide-react';
import * as React from 'react';

import type {
  OrchestratorDirectoryRef,
  OrchestratorDirectoryRole,
} from '@/app/slices/orchestratorsSlice';

import { ChooseLocalRepoPath } from '../../../wailsjs/go/main/App';

// A directory has no pod behind it, so runtime is never offered. Both roles may be
// declared at once: the orchestrator authors and gates in the same place.
const ORCHESTRATOR_DIRECTORY_ROLES: readonly {
  role: OrchestratorDirectoryRole;
  label: string;
}[] = [
  { role: 'code', label: 'Code' },
  { role: 'build', label: 'Build' },
];

// orchestratorDirectoryRolesHelper explains what the declared roles mean.
function orchestratorDirectoryRolesHelper(roles: OrchestratorDirectoryRole[]): string {
  const code = roles.includes('code');
  const build = roles.includes('build');
  if (code && build) {
    return 'Writes code here and runs the gates and releases here too.';
  }
  if (code) {
    return 'Writes code and iterates fast here; not where the full gates run.';
  }
  if (build) {
    return 'Runs the gates and cuts releases here.';
  }
  return 'No role is assumed until one is picked.';
}

// orchestratorDirectoryRolesToggled keeps the roles in their canonical order.
function orchestratorDirectoryRolesToggled(
  roles: OrchestratorDirectoryRole[],
  role: OrchestratorDirectoryRole,
  checked: boolean,
): OrchestratorDirectoryRole[] {
  const next = new Set(roles);
  if (checked) {
    next.add(role);
  } else {
    next.delete(role);
  }
  return ORCHESTRATOR_DIRECTORY_ROLES.map((entry) => entry.role).filter((entry) => next.has(entry));
}

function DirectoryRow({
  directoryRef,
  disabled,
  onRemove,
  onRolesChange,
}: {
  directoryRef: OrchestratorDirectoryRef;
  disabled: boolean;
  onRemove: (directory: string) => void;
  onRolesChange: (directory: string, roles: OrchestratorDirectoryRole[]) => void;
}): React.ReactElement {
  const { directory, roles } = directoryRef;
  return (
    <div className="rounded-[var(--radius)] border border-border px-3 py-2">
      <div className="flex items-center justify-between gap-2">
        <span className="min-w-0 truncate font-mono text-xs">{directory}</span>
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          disabled={disabled}
          aria-label={`Remove ${directory}`}
          onClick={() => {
            onRemove(directory);
          }}
        >
          <X aria-hidden="true" />
        </Button>
      </div>
      <div
        role="group"
        aria-label={`Roles for ${directory}`}
        className="mt-1.5 flex items-center gap-4 text-sm"
      >
        <span className="text-xs text-muted-foreground">Roles</span>
        {ORCHESTRATOR_DIRECTORY_ROLES.map(({ role, label }) => (
          <label key={role} className="flex items-center gap-1.5">
            <Checkbox
              checked={roles.includes(role)}
              disabled={disabled}
              aria-label={`${label} role for ${directory}`}
              onCheckedChange={(checked) => {
                onRolesChange(
                  directory,
                  orchestratorDirectoryRolesToggled(roles, role, checked === true),
                );
              }}
            />
            {label}
          </label>
        ))}
      </div>
      <p className="mt-1 text-xs text-muted-foreground">
        {orchestratorDirectoryRolesHelper(roles)}
      </p>
    </div>
  );
}

// DirectoriesField lists directories the orchestrator works in that belong to no environment.
export function DirectoriesField({
  directories,
  disabled,
  onAdd,
  onRemove,
  onRolesChange,
}: {
  directories: OrchestratorDirectoryRef[];
  disabled: boolean;
  onAdd: (directory: string) => void;
  onRemove: (directory: string) => void;
  onRolesChange: (directory: string, roles: OrchestratorDirectoryRole[]) => void;
}): React.ReactElement {
  const choose = (): void => {
    void ChooseLocalRepoPath('').then((picked) => {
      const directory = picked.trim();
      if (directory !== '') {
        onAdd(directory);
      }
    });
  };
  return (
    <div className="space-y-1.5">
      <Label>Directories</Label>
      <p className="text-[12px] leading-[1.4] text-muted-foreground">
        Paths this orchestrator works in directly. They belong to no environment and nothing else
        owns them, so nothing is registered for one and no deploy applies.
      </p>
      {directories.length > 0 ? (
        <div className="space-y-2">
          {directories.map((directoryRef) => (
            <DirectoryRow
              key={directoryRef.directory}
              directoryRef={directoryRef}
              disabled={disabled}
              onRemove={onRemove}
              onRolesChange={onRolesChange}
            />
          ))}
        </div>
      ) : null}
      <Button type="button" variant="outline" size="sm" disabled={disabled} onClick={choose}>
        <FolderPlus aria-hidden="true" />
        Add directory…
      </Button>
    </div>
  );
}
