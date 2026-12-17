// @vitest-environment jsdom
import assert from 'node:assert/strict';

import { test } from 'vitest';

import { TerminalViewportScrollGuard } from './terminalViewportScrollGuard';

const nextFrame = (): Promise<void> =>
  new Promise((resolve) => {
    window.requestAnimationFrame(() => {
      resolve();
    });
  });

function mountViewport(): { root: HTMLElement; viewport: HTMLElement; seen: () => number } {
  const root = document.createElement('div');
  const viewport = document.createElement('div');
  viewport.className = 'xterm-viewport';
  root.appendChild(viewport);
  document.body.appendChild(root);
  let seen = 0;
  // Stands in for xterm's own bubble-phase listener.
  viewport.addEventListener('scroll', () => {
    seen += 1;
  });
  return { root, viewport, seen: () => seen };
}

test('scroll events reach the viewport outside a reset', () => {
  const { root, viewport, seen } = mountViewport();
  const guard = new TerminalViewportScrollGuard();
  guard.attach(root);
  viewport.dispatchEvent(new Event('scroll'));
  assert.equal(seen(), 1);
  guard.detach();
});

test('scroll events are swallowed until xterm re-measures after a reset', async () => {
  const { root, viewport, seen } = mountViewport();
  const guard = new TerminalViewportScrollGuard();
  guard.attach(root);
  guard.noteReset();
  viewport.dispatchEvent(new Event('scroll'));
  await nextFrame();
  viewport.dispatchEvent(new Event('scroll'));
  assert.equal(seen(), 0);
  await nextFrame();
  await nextFrame();
  viewport.dispatchEvent(new Event('scroll'));
  assert.equal(seen(), 1);
  guard.detach();
});

test('a detached guard swallows nothing, even mid-reset', () => {
  const { root, viewport, seen } = mountViewport();
  const guard = new TerminalViewportScrollGuard();
  guard.attach(root);
  guard.noteReset();
  guard.detach();
  viewport.dispatchEvent(new Event('scroll'));
  assert.equal(seen(), 1);
});
