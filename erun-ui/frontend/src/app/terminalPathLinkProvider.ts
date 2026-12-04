import type { IBufferLine, ILink, ILinkProvider, Terminal } from '@xterm/xterm';

import {
  OpenHostPath,
  ResolveEnvironmentHostPath,
  ResolveHostPath,
} from '../../wailsjs/go/main/App';
import { readError } from './errors';
import { showNotification } from './notificationThunks';
import { store } from './store';
import type { TerminalOrigin } from './terminalOrigin';
import { terminalOriginForSession } from './terminalOrigin';
import { findAbsolutePathMatches, type PathMatch } from './terminalPathLinks';

export interface PathLinkProviderDeps {
  activeSessionId: () => number;
}

type PathResolution =
  | { readonly activatable: true; readonly open: () => Promise<void> }
  | { readonly activatable: false; readonly reason: string };

// The backend expands ~ and checks the file exists, so a link is offered only
// for a path that can open.
async function hostResolution(text: string): Promise<PathResolution> {
  const result = await ResolveHostPath(text);
  if (result.kind === 'unresolved' || !result.hostPath) {
    return {
      activatable: false,
      reason: result.reason ?? 'this path does not exist on this machine',
    };
  }
  const hostPath = result.hostPath;
  return { activatable: true, open: () => OpenHostPath(hostPath) };
}

async function podResolution(
  tenant: string,
  environment: string,
  text: string,
): Promise<PathResolution> {
  const result = await ResolveEnvironmentHostPath({ tenant, environment }, text);
  if (result.kind === 'unresolved' || !result.hostPath) {
    return { activatable: false, reason: result.reason ?? 'this path has no host equivalent' };
  }
  const hostPath = result.hostPath;
  return { activatable: true, open: () => OpenHostPath(hostPath) };
}

function resolveMatch(origin: TerminalOrigin, match: PathMatch): Promise<PathResolution> {
  if (origin.kind === 'host') {
    return hostResolution(match.text);
  }
  if (origin.kind === 'pod') {
    return podResolution(origin.tenant, origin.environment, match.text);
  }
  return Promise.resolve({
    activatable: false,
    reason: "this tab's location could not be determined, so its paths cannot be opened",
  });
}

// bufferColumnForIndex mirrors addon-web-links' private LinkComputer helper;
// paths wrapping across rows are not matched.
function bufferColumnForIndex(terminal: Terminal, line: IBufferLine, index: number): number | null {
  const cell = terminal.buffer.active.getNullCell();
  let consumed = 0;
  for (let x = 0; x < line.length; x++) {
    if (consumed === index) {
      return x;
    }
    line.getCell(x, cell);
    const width = cell.getWidth();
    if (width) {
      consumed += cell.getChars().length || 1;
    }
  }
  return consumed === index ? line.length : null;
}

function reportOpenFailure(error: unknown): void {
  store.dispatch(showNotification('error', readError(error)));
}

function buildLink(
  y: number,
  startX: number,
  endX: number,
  match: PathMatch,
  resolution: PathResolution,
): ILink {
  return {
    range: { start: { x: startX + 1, y }, end: { x: endX, y } },
    text: match.text,
    decorations: { pointerCursor: resolution.activatable, underline: resolution.activatable },
    activate: () => {
      if (resolution.activatable) {
        resolution.open().catch(reportOpenFailure);
      } else {
        store.dispatch(showNotification('info', resolution.reason));
      }
    },
  };
}

// createPathLinkProvider maps pod-side paths onto the environment's host mirror,
// never onto a same-named host file.
export function createPathLinkProvider(
  terminal: Terminal,
  deps: PathLinkProviderDeps,
): ILinkProvider {
  return {
    provideLinks(y: number, callback: (links: ILink[] | undefined) => void): void {
      const line = terminal.buffer.active.getLine(y - 1);
      if (!line) {
        callback(undefined);
        return;
      }
      const text = line.translateToString(true);
      const matches = findAbsolutePathMatches(text);
      if (matches.length === 0) {
        callback(undefined);
        return;
      }
      const origin = terminalOriginForSession(store.getState(), deps.activeSessionId());
      void Promise.all(matches.map((match) => resolveMatch(origin, match))).then((resolutions) => {
        const links: ILink[] = [];
        for (let i = 0; i < matches.length; i++) {
          const match = matches[i];
          const resolution = resolutions[i];
          if (!match || !resolution) {
            continue;
          }
          const startX = bufferColumnForIndex(terminal, line, match.start);
          const endX = bufferColumnForIndex(terminal, line, match.end);
          if (startX === null || endX === null) {
            continue;
          }
          links.push(buildLink(y, startX, endX, match, resolution));
        }
        callback(links.length > 0 ? links : undefined);
      });
    },
  };
}
