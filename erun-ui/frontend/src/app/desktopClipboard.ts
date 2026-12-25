import * as runtime from '../../wailsjs/runtime/runtime';

interface NativeClipboard {
  ReadText(): Promise<string>;
  WriteText(value: string): Promise<boolean>;
}

// Only a native Mac window binds DesktopClipboard. Keep the headless shim
// and other platforms on their own runtime implementations.
function nativeClipboard() {
  return (window as unknown as { go?: { main?: { DesktopClipboard?: NativeClipboard } } }).go?.main
    ?.DesktopClipboard;
}

export function ClipboardGetText() {
  return nativeClipboard()?.ReadText() ?? runtime.ClipboardGetText();
}

export function ClipboardSetText(value: string) {
  return nativeClipboard()?.WriteText(value) ?? runtime.ClipboardSetText(value);
}
