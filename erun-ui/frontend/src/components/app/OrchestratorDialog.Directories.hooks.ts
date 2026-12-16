import * as React from 'react';

import type {
  OrchestratorDirectoryRef,
  OrchestratorDirectoryRole,
  OrchestratorInfo,
} from '@/app/slices/orchestratorsSlice';

// orchestratorDirectoryRefs reads an older report's bare paths as undeclared.
function orchestratorDirectoryRefs(editing: OrchestratorInfo): OrchestratorDirectoryRef[] {
  if (editing.directoryRefs) {
    return editing.directoryRefs.map((ref) => ({
      directory: ref.directory,
      roles: [...ref.roles],
    }));
  }
  return editing.directories.map((directory) => ({ directory, roles: [] }));
}

export interface OrchestratorDirectoriesForm {
  directories: OrchestratorDirectoryRef[];
  addDirectory: (directory: string) => void;
  removeDirectory: (directory: string) => void;
  setDirectoryRoles: (directory: string, roles: OrchestratorDirectoryRole[]) => void;
}

// useOrchestratorDirectories holds the dialog's own directories, reseeded each time it opens.
export function useOrchestratorDirectories(
  open: boolean,
  editing: OrchestratorInfo | null,
): OrchestratorDirectoriesForm {
  const [directories, setDirectories] = React.useState<OrchestratorDirectoryRef[]>([]);
  React.useEffect(() => {
    if (open) {
      setDirectories(editing ? orchestratorDirectoryRefs(editing) : []);
    }
  }, [open, editing]);
  return {
    directories,
    // Deduped, like the backend; a new directory starts with no declared role.
    addDirectory: (directory) => {
      setDirectories((current) =>
        current.some((entry) => entry.directory === directory)
          ? current
          : [...current, { directory, roles: [] }],
      );
    },
    removeDirectory: (directory) => {
      setDirectories((current) => current.filter((entry) => entry.directory !== directory));
    },
    setDirectoryRoles: (directory, roles) => {
      setDirectories((current) =>
        current.map((entry) => (entry.directory === directory ? { ...entry, roles } : entry)),
      );
    },
  };
}
