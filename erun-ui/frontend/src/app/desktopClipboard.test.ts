import { afterEach, expect, it, vi } from 'vitest';

import * as runtime from '../../wailsjs/runtime/runtime';
import { ClipboardGetText, ClipboardSetText } from './desktopClipboard';

vi.mock('../../wailsjs/runtime/runtime', () => ({
  ClipboardGetText: vi.fn(),
  ClipboardSetText: vi.fn(),
}));

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

it('uses native clipboard bindings without invoking Wails utilities', async () => {
  const WriteText = vi.fn().mockResolvedValue(true);
  const ReadText = vi.fn().mockResolvedValue('Rīga');
  vi.stubGlobal('window', { go: { main: { DesktopClipboard: { ReadText, WriteText } } } });
  await ClipboardSetText('Rīga');
  expect(WriteText).toHaveBeenCalledWith('Rīga');
  expect(await ClipboardGetText()).toBe('Rīga');
  expect(runtime.ClipboardGetText).not.toHaveBeenCalled();
  expect(runtime.ClipboardSetText).not.toHaveBeenCalled();
});

it('preserves the headless clipboard shim', () => {
  vi.stubGlobal('window', {});
  ClipboardSetText('text');
  expect(runtime.ClipboardSetText).toHaveBeenCalledWith('text');
});
