import type { IDisposable, Terminal } from '@xterm/xterm';

// SerializeAddon saves mouse tracking but omits its encoding. Without SGR,
// wheel events after a pane switch use onBinary instead of the PTY's onData.
export class TerminalMouseEncoding {
  private mode = 0;

  attach(terminal: Terminal): IDisposable[] {
    this.reset();
    return ['h', 'l'].map((final) =>
      terminal.parser.registerCsiHandler({ prefix: '?', final }, (params) => {
        for (const param of params) {
          if (param === 1006 || param === 1016) {
            this.mode = final === 'h' ? param : 0;
          }
        }
        // Let xterm apply the same sequence.
        return false;
      }),
    );
  }

  reset(): void {
    this.mode = 0;
  }

  serialize(): string {
    return this.mode === 0 ? '' : `\x1b[?${this.mode.toString()}h`;
  }
}
