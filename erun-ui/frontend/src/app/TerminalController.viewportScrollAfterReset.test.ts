// A viewport scroll event that lands between a switch's reset and xterm's
// re-measure must not park the viewport at NaN, which renders every row blank.
// jsdom never lays out, so xterm's row height stays 0; the event is dispatched
// as soon as the switch's writes have parsed, inside that window.
//
// @vitest-environment jsdom
import assert from 'node:assert/strict';

import type { Terminal } from '@xterm/xterm';
import { noop } from 'erun-kit';
import { test, vi } from 'vitest';

import type { TerminalOutputPayload } from '@/types';

import { setSessionId } from './slices/terminalSlice';
import { store } from './store';
import { TerminalController } from './TerminalController';

const FIRST = 900;
const SECOND = 901;
const WAIT_TIMEOUT_MS = 10_000;

type OutputHandler = (payload: TerminalOutputPayload) => void;

interface SwitchView {
  switchQueue: { paneSessionId: number | null; pendingSessionId: number | null };
  performSwitch: (from: number | null, to: number, appendedAtRequest: number) => void;
}

function installBrowserGlobals(): Map<string, OutputHandler[]> {
  Object.defineProperty(window, 'matchMedia', {
    configurable: true,
    writable: true,
    value: (query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: noop,
      removeListener: noop,
      addEventListener: noop,
      removeEventListener: noop,
      dispatchEvent: () => false,
    }),
  });
  const handlers = new Map<string, OutputHandler[]>();
  (window as unknown as Record<string, unknown>).runtime = {
    EventsOnMultiple: (name: string, callback: OutputHandler) => {
      handlers.set(name, [...(handlers.get(name) ?? []), callback]);
      return noop;
    },
    EventsOff: noop,
    EventsOffAll: noop,
    EventsEmit: noop,
    LogPrint: noop,
  };
  (window as unknown as Record<string, unknown>).go = {
    main: { App: new Proxy({}, { get: () => () => Promise.resolve(undefined) }) },
  };
  (globalThis as unknown as Record<string, unknown>).ResizeObserver = class {
    observe = noop;
    unobserve = noop;
    disconnect = noop;
  };
  return handlers;
}

test('a viewport scroll right after a switch leaves the viewport on the buffer', async () => {
  const handlers = installBrowserGlobals();
  const controller = new TerminalController();
  const el = (tag: string, className = ''): HTMLElement => {
    const node = document.createElement(tag);
    node.className = className;
    document.body.appendChild(node);
    return node;
  };
  const root = el('div', 'terminal') as HTMLDivElement;
  const unmount = controller.mount({
    terminalRoot: root,
    terminalPane: el('main'),
    reviewView: el('section'),
    reviewMain: el('div') as HTMLDivElement,
    diffList: el('div') as HTMLDivElement,
  });
  const terminal = (controller as unknown as { terminal: Terminal }).terminal;
  const view = controller as unknown as SwitchView;
  const viewport = root.querySelector<HTMLElement>('.xterm-viewport');
  assert.ok(viewport, 'xterm renders a viewport');
  // xterm ignores scroll events on an element it thinks is hidden.
  Object.defineProperty(viewport, 'offsetParent', { get: () => document.body });

  const emit = (sessionId: number, text: string): void => {
    const data = Buffer.from(text, 'utf8').toString('base64');
    for (const handler of handlers.get('terminal-output') ?? []) {
      handler({ sessionId, data });
    }
  };
  const settled = (): Promise<void> =>
    new Promise((resolve) => {
      terminal.write('', resolve);
    });
  const landedOn = async (sessionId: number): Promise<void> => {
    const deadline = performance.now() + WAIT_TIMEOUT_MS;
    while (
      view.switchQueue.pendingSessionId !== null ||
      view.switchQueue.paneSessionId !== sessionId
    ) {
      if (performance.now() >= deadline)
        throw new Error(`switch to ${String(sessionId)} never landed`);
      await new Promise((resolve) => setTimeout(resolve, 0));
      await settled();
    }
    await settled();
  };

  try {
    store.dispatch(setSessionId(FIRST));
    await landedOn(FIRST);
    emit(FIRST, Array.from({ length: 200 }, (_, i) => `line ${String(i)}`).join('\r\n'));
    await settled();

    // A loaded machine splits the restored screen's parse across tasks (xterm
    // yields once a chunk passes its Date.now() budget), and real frames running
    // in those gaps would close the guard's window before the scroll arrives —
    // a late scroll a browser makes harmless by re-measuring, which jsdom never
    // does. So every chunk is made to yield, and frames requested from the
    // switch onward are held until its scroll has landed, then released in
    // order: the scroll always falls inside the window, and xterm's frames still
    // run after it, which is where an unguarded scroll turns into NaN.
    let skew = 0;
    const realNow = Date.now.bind(Date);
    vi.spyOn(Date, 'now').mockImplementation(() => {
      skew += 20;
      return realNow() + skew;
    });
    const realFrame = window.requestAnimationFrame.bind(window);
    let heldFrames: FrameRequestCallback[] | null = null;
    vi.spyOn(window, 'requestAnimationFrame').mockImplementation((callback) => {
      if (heldFrames === null) {
        return realFrame(callback);
      }
      heldFrames.push(callback);
      return 0;
    });
    const releaseFrames = (): void => {
      const released = heldFrames ?? [];
      heldFrames = null;
      for (const callback of released) {
        realFrame(callback);
      }
    };

    // The scroll event a browser delivers on the frame after the pane's
    // scrollTop moved: after the restored screen has parsed, before xterm has
    // re-measured.
    const perform = view.performSwitch.bind(controller);
    view.performSwitch = (from, to, appendedAtRequest) => {
      heldFrames = [];
      perform(from, to, appendedAtRequest);
      terminal.write('', () => {
        viewport.scrollTop = 0;
        viewport.dispatchEvent(new Event('scroll'));
        releaseFrames();
      });
    };
    store.dispatch(setSessionId(SECOND));
    await landedOn(SECOND);
    store.dispatch(setSessionId(FIRST));
    await landedOn(FIRST);

    const active = terminal.buffer.active;
    assert.ok(
      Number.isFinite(active.viewportY),
      `viewport parked at ${String(active.viewportY)} instead of a buffer line`,
    );
    assert.equal(active.viewportY, active.baseY);
  } finally {
    vi.restoreAllMocks();
    await new Promise<void>((resolve) => {
      requestAnimationFrame(() => {
        resolve();
      });
    });
    unmount();
  }
});
