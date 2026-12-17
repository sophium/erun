// A file dropped onto the desktop window arrives through Wails' native drop as
// host paths, not as a page drop: macOS's webview never hands the page the
// files. The terminal must copy those paths into the session it shows.
//
// @vitest-environment jsdom
import type { Terminal } from '@xterm/xterm';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';

import { setOrchestrators } from './slices/orchestratorsSlice';
import { setSessionId } from './slices/terminalSlice';
import { store } from './store';
import { TerminalClipboard } from './terminalClipboard';

type NativeDropCallback = (x: number, y: number, paths: string[]) => void;

const runtime = vi.hoisted(() => ({
  dropCallback: null as NativeDropCallback | null,
  OnFileDropOff: vi.fn(),
}));
vi.mock('../../wailsjs/runtime/runtime', async (importOriginal) => ({
  ...(await importOriginal<object>()),
  OnFileDrop: (callback: NativeDropCallback) => {
    runtime.dropCallback = callback;
  },
  OnFileDropOff: runtime.OnFileDropOff,
}));

const bindings = vi.hoisted(() => ({
  SaveDroppedFile: vi.fn((_sessionId: number, path: string) =>
    Promise.resolve({ path: `/home/erun/.codex/attachments/paste-${path.split('/').pop() ?? ''}` }),
  ),
  SavePastedFile: vi.fn(() => Promise.resolve({ path: '/home/erun/.codex/attachments/paste-x' })),
  SendSessionInput: vi.fn(() => Promise.resolve()),
}));
vi.mock('../../wailsjs/go/main/App', async (importOriginal) => ({
  ...(await importOriginal<object>()),
  ...bindings,
}));

const SESSION = 7;

function mountTerminal(): {
  root: HTMLDivElement;
  outside: HTMLElement;
  clipboard: TerminalClipboard;
  detach: () => void;
} {
  const root = document.createElement('div');
  const screen = document.createElement('div');
  root.appendChild(screen);
  const outside = document.createElement('aside');
  document.body.append(root, outside);
  // jsdom does no layout: the terminal sits left of x=500, the sidebar right.
  document.elementFromPoint = (x: number) => (x < 500 ? screen : outside);
  const clipboard = new TerminalClipboard({
    getTerminal: () => null,
    getTerminalRoot: () => root,
    focusTerminalSoon: vi.fn(),
  });
  return { root, outside, clipboard, detach: clipboard.attachDomHandlers(root) };
}

function dropNatively(x: number, paths: string[]): void {
  expect(runtime.dropCallback, 'the terminal subscribes to the native file drop').not.toBeNull();
  runtime.dropCallback?.(x, 100, paths);
}

beforeEach(() => {
  vi.clearAllMocks();
  runtime.dropCallback = null;
  (window as unknown as Record<string, unknown>).runtime = { OnFileDrop: vi.fn() };
  store.dispatch(setOrchestrators([]));
  store.dispatch(setSessionId(SESSION));
});

afterEach(() => {
  delete (window as unknown as Record<string, unknown>).runtime;
  delete (window as unknown as Record<string, unknown>).wails;
  document.body.replaceChildren();
});

test('a file dropped natively onto the terminal is copied and its path typed', async () => {
  const { detach } = mountTerminal();

  dropNatively(120, ['/Users/me/Downloads/shot.png', '/Users/me/Downloads/notes.pdf']);

  await vi.waitFor(() => {
    expect(bindings.SendSessionInput).toHaveBeenCalledWith(
      SESSION,
      '/home/erun/.codex/attachments/paste-shot.png /home/erun/.codex/attachments/paste-notes.pdf ',
    );
  });
  expect(bindings.SaveDroppedFile.mock.calls).toEqual([
    [SESSION, '/Users/me/Downloads/shot.png'],
    [SESSION, '/Users/me/Downloads/notes.pdf'],
  ]);
  detach();
  expect(runtime.OnFileDropOff).toHaveBeenCalledOnce();
});

test('a native drop that lands outside the terminal copies nothing', async () => {
  mountTerminal();

  dropNatively(800, ['/Users/me/Downloads/shot.png']);
  await Promise.resolve();

  expect(bindings.SaveDroppedFile).not.toHaveBeenCalled();
  expect(bindings.SendSessionInput).not.toHaveBeenCalled();
});

test('with the native drop on, the page drop stands down so a file is copied once', async () => {
  const { clipboard } = mountTerminal();
  (window as unknown as Record<string, unknown>).wails = {
    flags: { enableWailsDragAndDrop: true },
  };
  const file = new File(['png'], 'shot.png', { type: 'image/png' });
  const drop = new Event('drop', { bubbles: true, cancelable: true });
  Object.defineProperty(drop, 'dataTransfer', { value: { types: ['Files'], files: [file] } });

  // Awaiting the handler itself settles whatever upload it would have started.
  await clipboard.handleDrop(drop as DragEvent);

  expect(drop.defaultPrevented).toBe(true);
  expect(bindings.SavePastedFile).not.toHaveBeenCalled();
  expect(bindings.SendSessionInput).not.toHaveBeenCalled();
});

test('a file dropped onto a host-side tab types its own escaped host path', async () => {
  store.dispatch(
    setOrchestrators([{ sessionId: SESSION }] as unknown as Parameters<typeof setOrchestrators>[0]),
  );
  mountTerminal();

  dropNatively(120, ['/Users/me/Downloads/Screenshot 2026-12-09 (2).png']);

  await vi.waitFor(() => {
    expect(bindings.SendSessionInput).toHaveBeenCalledWith(
      SESSION,
      '/Users/me/Downloads/Screenshot\\ 2026-12-09\\ \\(2\\).png ',
    );
  });
  expect(bindings.SaveDroppedFile).not.toHaveBeenCalled();
});

// Codex and Claude Code attach an image only when its path arrives as a paste;
// typed in as keystrokes it stays plain text in the composer.
test('a pasted image reaches the shown session as one paste of its saved path', async () => {
  const root = document.createElement('div');
  const screen = document.createElement('div');
  root.appendChild(screen);
  document.body.append(root);
  const paste = vi.fn();
  bindings.SavePastedFile.mockResolvedValueOnce({ path: '/tmp/erun-pasted/paste-shot.png' });
  const clipboard = new TerminalClipboard({
    getTerminal: () => ({ paste }) as unknown as Terminal,
    getTerminalRoot: () => root,
    focusTerminalSoon: vi.fn(),
  });
  const file = new File(['png'], 'shot.png', { type: 'image/png' });
  const event = new Event('paste', { bubbles: true, cancelable: true });
  Object.defineProperty(event, 'target', { value: screen });
  Object.defineProperty(event, 'clipboardData', {
    value: { items: [{ kind: 'file', getAsFile: () => file }] },
  });

  await clipboard.handlePaste(event as ClipboardEvent);

  expect(paste).toHaveBeenCalledWith('/tmp/erun-pasted/paste-shot.png');
  expect(bindings.SendSessionInput).not.toHaveBeenCalled();
});
