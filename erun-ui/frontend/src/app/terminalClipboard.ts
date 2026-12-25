import type { IDisposable, Terminal } from '@xterm/xterm';

import { SendSessionInput } from '../../wailsjs/go/main/App';
import { OnFileDrop, OnFileDropOff } from '../../wailsjs/runtime/runtime';
import { sessionApi } from './api/sessionApi';
import {
  classifyTerminalClipboardKey,
  droppedFiles,
  fileToBase64,
  isFileDrag,
  isNativeFileDropActive,
  isTerminalPasteTarget,
  nativeFileDropAvailable,
  OSC_CLIPBOARD_IDENT,
  parseOscClipboardWrite,
  pastedFiles,
  shellEscapeHostPath,
  terminalCopyOutcome,
} from './clipboard';
import { ClipboardGetText, ClipboardSetText } from './desktopClipboard';
import { readError } from './errors';
import { showTerminalError } from './notificationThunks';
import { store } from './store';
import { terminalOriginForSession } from './terminalOrigin';

export interface TerminalClipboardDeps {
  getTerminal: () => Terminal | null;
  getTerminalRoot: () => HTMLDivElement | null;
  focusTerminalSoon: () => void;
}

// Files without a MIME type still upload; the name carries the extension.
async function uploadPastedFiles(sessionId: number, files: File[]): Promise<string[]> {
  const paths: string[] = [];
  for (const file of files) {
    const result = await store
      .dispatch(
        sessionApi.endpoints.savePastedFile.initiate({
          sessionId,
          payload: {
            data: await fileToBase64(file),
            mimeType: file.type,
            name: file.name,
          },
        }),
      )
      .unwrap();
    if (result.path) {
      paths.push(result.path);
    }
  }
  return paths;
}

async function uploadDroppedPaths(sessionId: number, hostPaths: string[]): Promise<string[]> {
  const paths: string[] = [];
  for (const hostPath of hostPaths) {
    const result = await store
      .dispatch(sessionApi.endpoints.saveDroppedFile.initiate({ sessionId, path: hostPath }))
      .unwrap();
    if (result.path) {
      paths.push(result.path);
    }
  }
  return paths;
}

// WebView2 does not deliver paste events to xterm's textarea, so paste keys are
// intercepted and the clipboard is read through the Wails runtime.
export class TerminalClipboard {
  constructor(private readonly deps: TerminalClipboardDeps) {}

  // Paste, file drop and the context menu on the terminal root; returns the detach.
  attachDomHandlers(root: HTMLDivElement): () => void {
    const reportFailure = (work: Promise<void>): void => {
      void work.catch((error: unknown) => {
        this.reportError(error);
      });
    };
    const onPaste = (event: ClipboardEvent): void => {
      reportFailure(this.handlePaste(event));
    };
    const onDragOver = (event: DragEvent): void => {
      this.handleDragOver(event);
    };
    const onDrop = (event: DragEvent): void => {
      reportFailure(this.handleDrop(event));
    };
    const onContextMenu = (event: MouseEvent): void => {
      this.handleContextMenu(event);
    };
    root.addEventListener('paste', onPaste, true);
    root.addEventListener('dragover', onDragOver);
    root.addEventListener('drop', onDrop);
    root.addEventListener('contextmenu', onContextMenu);
    const nativeDrop = nativeFileDropAvailable();
    if (nativeDrop) {
      OnFileDrop((x: number, y: number, hostPaths: string[]) => {
        reportFailure(this.handleNativeFileDrop(root, x, y, hostPaths));
      }, false);
    }
    return () => {
      if (nativeDrop) {
        OnFileDropOff();
      }
      root.removeEventListener('paste', onPaste, true);
      root.removeEventListener('dragover', onDragOver);
      root.removeEventListener('drop', onDrop);
      root.removeEventListener('contextmenu', onContextMenu);
    };
  }

  handleKeyEvent(event: KeyboardEvent): boolean {
    const intent = classifyTerminalClipboardKey(event);
    if (intent === 'paste') {
      event.preventDefault();
      void this.pasteFromClipboard();
      return false;
    }
    if (intent === 'copy') {
      return this.handleCopyKey(event);
    }
    return true;
  }

  // OSC 52 writes go to the host clipboard. The sequence is always consumed so
  // pod-controlled bytes never render as junk.
  registerOscClipboardWrites(terminal: Terminal, isReplayParse: () => boolean): IDisposable {
    return terminal.parser.registerOscHandler(OSC_CLIPBOARD_IDENT, (data: string): boolean => {
      // A replay parse must not clobber the clipboard with stale text.
      if (isReplayParse()) {
        return true;
      }
      const text = parseOscClipboardWrite(data);
      if (text !== null) {
        void ClipboardSetText(text).catch((error: unknown) => {
          this.reportError(error);
        });
      }
      return true;
    });
  }

  handleContextMenu(event: MouseEvent): void {
    event.preventDefault();
    if (this.deps.getTerminal()?.hasSelection()) {
      this.copySelection();
    } else {
      void this.pasteFromClipboard();
    }
  }

  async handlePaste(event: ClipboardEvent): Promise<void> {
    const root = this.deps.getTerminalRoot();
    if (!root || !isTerminalPasteTarget(root, event.target)) {
      return;
    }
    const files = pastedFiles(event);
    if (files.length === 0) {
      this.pasteClipboardText(event);
      return;
    }
    event.preventDefault();
    await this.pasteFiles(files);
  }

  // The Wails runtime cancels every external file drop at the window, so the
  // terminal claims the drop itself and treats the files as pasted.
  handleDragOver(event: DragEvent): void {
    if (!isFileDrag(event)) {
      return;
    }
    event.preventDefault();
    if (event.dataTransfer) {
      event.dataTransfer.dropEffect = 'copy';
    }
  }

  async handleDrop(event: DragEvent): Promise<void> {
    if (!isFileDrag(event)) {
      return;
    }
    event.preventDefault();
    if (isNativeFileDropActive()) {
      return;
    }
    const files = droppedFiles(event);
    if (files.length > 0) {
      await this.pasteFiles(files);
    }
  }

  // The native drop reports window coordinates; only a drop that lands on the
  // terminal is taken as input for it. A host-side tab (orchestrator, Local,
  // Contribute) already sees the host file, so it gets the path itself; a
  // pod-side tab gets a copy inside the pod.
  async handleNativeFileDrop(
    root: HTMLDivElement,
    x: number,
    y: number,
    hostPaths: string[],
  ): Promise<void> {
    if (hostPaths.length === 0 || !isTerminalPasteTarget(root, document.elementFromPoint(x, y))) {
      return;
    }
    const sessionId = store.getState().terminal.sessionId;
    if (sessionId <= 0) {
      return;
    }
    const paths =
      terminalOriginForSession(store.getState(), sessionId).kind === 'host'
        ? hostPaths.map(shellEscapeHostPath)
        : await uploadDroppedPaths(sessionId, hostPaths);
    if (paths.length === 0) {
      return;
    }
    await this.typePaths(sessionId, paths);
    this.deps.focusTerminalSoon();
  }

  // Without a selection only the Shift chord is consumed, so Ctrl+C still interrupts.
  private handleCopyKey(event: KeyboardEvent): boolean {
    const outcome = terminalCopyOutcome(event, this.deps.getTerminal()?.hasSelection() === true);
    if (outcome === 'copy' && this.copySelection()) {
      event.preventDefault();
      return false;
    }
    return outcome === 'fallthrough';
  }

  // stopImmediatePropagation prevents xterm from double-pasting.
  private pasteClipboardText(event: ClipboardEvent): void {
    const text = event.clipboardData?.getData('text/plain') ?? '';
    if (!text) {
      return;
    }
    event.preventDefault();
    event.stopImmediatePropagation();
    this.deps.getTerminal()?.paste(text);
    this.deps.focusTerminalSoon();
  }

  private async pasteFiles(files: File[]): Promise<void> {
    const sessionId = store.getState().terminal.sessionId;
    if (sessionId <= 0) {
      return;
    }
    const paths = await uploadPastedFiles(sessionId, files);
    if (paths.length === 0) {
      return;
    }
    await this.typePaths(sessionId, paths);
    this.deps.focusTerminalSoon();
  }

  // The paths go through xterm's paste, which frames them as one bracketed paste
  // when the program asked for it, so a program that recognises a pasted image
  // path (Claude Code, Codex) attaches the image rather than taking it as text.
  private async typePaths(sessionId: number, paths: string[]): Promise<void> {
    const terminal = this.deps.getTerminal();
    if (terminal && store.getState().terminal.sessionId === sessionId) {
      terminal.paste(paths.join(' '));
      return;
    }
    await SendSessionInput(sessionId, `${paths.join(' ')} `);
  }

  private async pasteFromClipboard(): Promise<void> {
    try {
      const text = await ClipboardGetText();
      if (text) {
        this.deps.getTerminal()?.paste(text);
        this.deps.focusTerminalSoon();
      }
    } catch (error: unknown) {
      this.reportError(error);
    }
  }

  private copySelection(): boolean {
    const text = this.deps.getTerminal()?.getSelection() ?? '';
    if (!text) {
      return false;
    }
    void ClipboardSetText(text).catch((error: unknown) => {
      this.reportError(error);
    });
    this.deps.getTerminal()?.clearSelection();
    return true;
  }

  private reportError(error: unknown): void {
    store.dispatch(showTerminalError(readError(error)));
  }
}
